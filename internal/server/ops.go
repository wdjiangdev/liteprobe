package server

import (
	"encoding/json"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ---------- auto renew ----------

// AdvanceExpire moves an expired date forward by whole billing cycles until it
// is today or later. Returns the input unchanged when it has not passed or the
// cycle has no fixed length.
func AdvanceExpire(expire, cycle string, today time.Time) (string, bool) {
	m := CycleMonths(cycle)
	if m == 0 || expire == "" {
		return expire, false
	}
	t, err := time.ParseInLocation("2006-01-02", expire, today.Location())
	if err != nil {
		return expire, false
	}
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, today.Location())
	if !t.Before(day) {
		return expire, false
	}
	orig := t.Day()
	for i := 1; i <= 1200 && t.Before(day); i++ {
		// add months from the original date to keep month-end dates stable (31 → 30 → 31)
		t0, _ := time.ParseInLocation("2006-01-02", expire, today.Location())
		y, mo := t0.Year(), int(t0.Month())+m*i
		y += (mo - 1) / 12
		mo = (mo-1)%12 + 1
		last := time.Date(y, time.Month(mo)+1, 0, 0, 0, 0, 0, today.Location()).Day()
		d := orig
		if d > last {
			d = last
		}
		t = time.Date(y, time.Month(mo), d, 0, 0, 0, 0, today.Location())
	}
	return t.Format("2006-01-02"), true
}

func (s *Server) autoRenew(now time.Time) {
	today := now.In(s.tz())
	var logs []string
	s.store.mu.Lock()
	for _, n := range s.store.D.Nodes {
		if !n.AutoRenew || n.Pending {
			continue
		}
		if e, ok := AdvanceExpire(n.Expire, n.Cycle, today); ok {
			logs = append(logs, n.Name+"："+n.Expire+" → "+e)
			n.Expire = e
			s.alert.Forget("n:" + n.ID + ":renew")
		}
	}
	s.store.mu.Unlock()
	for _, l := range logs {
		log.Printf("auto renew %s", l)
		s.audit(nil, "auto_renew", l, true)
	}
	if len(logs) > 0 {
		s.saveLogged()
	}
}

// ---------- batch operations ----------

func (s *Server) handleNodeBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs     []string
		Op      string
		GroupID string `json:"group_id"`
	}
	if err := decode(r, &req); err != nil || len(req.IDs) == 0 {
		httpErr(w, 400, "请选择节点")
		return
	}
	sel := map[string]bool{}
	for _, id := range req.IDs {
		sel[id] = true
	}
	if req.Op == "export" {
		writeJSON(w, map[string]any{"ok": true, "nodes": s.exportNodes(sel)})
		return
	}
	s.store.mu.Lock()
	if req.Op == "move" && s.store.group(req.GroupID) == nil {
		s.store.mu.Unlock()
		httpErr(w, 400, "分组不存在")
		return
	}
	n := 0
	var deleted []string
	keep := s.store.D.Nodes[:0]
	for _, nd := range s.store.D.Nodes {
		if !sel[nd.ID] {
			keep = append(keep, nd)
			continue
		}
		n++
		switch req.Op {
		case "move":
			nd.GroupID = req.GroupID
		case "hide":
			nd.Hidden = true
		case "unhide":
			nd.Hidden = false
		case "mute":
			nd.Mute = true
		case "unmute":
			nd.Mute = false
		case "renew_on":
			nd.AutoRenew = true
		case "renew_off":
			nd.AutoRenew = false
		case "nonets_on":
			nd.NoNets = true
		case "nonets_off":
			nd.NoNets = false
		case "delete":
			deleted = append(deleted, nd.ID)
			continue
		default:
			s.store.mu.Unlock()
			httpErr(w, 400, "未知操作")
			return
		}
		keep = append(keep, nd)
	}
	s.store.D.Nodes = keep
	for _, id := range deleted {
		s.store.unlinkNodeLocked(id)
	}
	s.store.mu.Unlock()
	for _, id := range deleted {
		s.purgeNode(id)
	}
	if req.Op == "mute" {
		for id := range sel {
			s.alert.Forget("n:" + id + ":")
		}
	}
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, map[string]any{"ok": true, "count": n})
}

// ---------- manual ordering ----------

// applyOrder renumbers items listed in ids 0..n-1 in that order; items not
// listed keep their relative order after them. Unknown and repeated ids are ignored.
func applyOrder[T any](items []T, id func(T) string, set func(T, int), sortOf func(T) int, ids []string) int {
	pos := map[string]int{}
	for _, x := range ids {
		if _, dup := pos[x]; !dup {
			pos[x] = len(pos)
		}
	}
	listed := make([]T, len(ids))
	used := make([]bool, len(ids))
	var rest []T
	n := 0
	for _, it := range items {
		if p, ok := pos[id(it)]; ok && p < len(listed) && !used[p] {
			listed[p], used[p] = it, true
			n++
		} else {
			rest = append(rest, it)
		}
	}
	sort.SliceStable(rest, func(i, j int) bool { return sortOf(rest[i]) < sortOf(rest[j]) })
	i := 0
	for p, it := range listed {
		if used[p] {
			set(it, i)
			i++
		}
	}
	for _, it := range rest {
		set(it, i)
		i++
	}
	return n
}

// handleOrder saves the manual order: {"groups":[ids…],"nodes":[ids…],"pings":[ids…]}.
// Either list may be omitted. The homepage default order is groups by group
// sort, then nodes by node sort.
func (s *Server) handleOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Groups []string `json:"groups"`
		Nodes  []string `json:"nodes"`
		Pings  []string `json:"pings"` // latency tasks; their list order is their display order
	}
	if err := decode(r, &req); err != nil || (req.Groups == nil && req.Nodes == nil && req.Pings == nil) {
		httpErr(w, 400, "缺少排序数据")
		return
	}
	if len(req.Groups) > 10000 || len(req.Nodes) > 100000 || len(req.Pings) > 10000 {
		httpErr(w, 400, "数据过多")
		return
	}
	s.store.mu.Lock()
	ng, nn := 0, 0
	if req.Groups != nil {
		ng = applyOrder(s.store.D.Groups, func(g *Group) string { return g.ID }, func(g *Group, i int) { g.Sort = i }, func(g *Group) int { return g.Sort }, req.Groups)
	}
	if req.Nodes != nil {
		nn = applyOrder(s.store.D.Nodes, func(n *Node) string { return n.ID }, func(n *Node, i int) { n.Sort = i }, func(n *Node) int { return n.Sort }, req.Nodes)
	}
	np := 0
	if req.Pings != nil {
		s.store.D.PingTasks, np = reorderByID(s.store.D.PingTasks, func(p *PingTask) string { return p.ID }, req.Pings)
	}
	s.store.mu.Unlock()
	s.saveLogged()
	writeJSON(w, map[string]any{"ok": true, "groups": ng, "nodes": nn, "pings": np})
}

// reorderByID returns items with the listed ids first, in the given order,
// followed by the rest in their existing order, and how many were listed.
func reorderByID[T any](items []T, id func(T) string, ids []string) ([]T, int) {
	pos := map[string]int{}
	for _, x := range ids {
		if _, dup := pos[x]; !dup {
			pos[x] = len(pos)
		}
	}
	listed := make([]T, len(pos))
	used := make([]bool, len(pos))
	var rest []T
	for _, it := range items {
		if p, ok := pos[id(it)]; ok && !used[p] {
			listed[p], used[p] = it, true
		} else {
			rest = append(rest, it)
		}
	}
	out := make([]T, 0, len(items))
	for p, it := range listed {
		if used[p] {
			out = append(out, it)
		}
	}
	n := len(out)
	return append(out, rest...), n
}

// ExportNode is one row of a node export (no agent token, no claim IPs).
type ExportNode struct {
	Name         string  `json:"name"`
	Group        string  `json:"group"`
	Country      string  `json:"country"`
	Online       bool    `json:"online"`
	Pending      bool    `json:"pending"`
	Hidden       bool    `json:"hidden"`
	Mute         bool    `json:"mute"`
	OS           string  `json:"os"`
	Arch         string  `json:"arch"`
	IPv4         string  `json:"ipv4"`
	IPv6         string  `json:"ipv6"`
	Version      string  `json:"version"`
	Expire       string  `json:"expire"`
	AutoRenew    bool    `json:"auto_renew"`
	NoNets       bool    `json:"no_nets"`
	Price        float64 `json:"price"`
	Currency     string  `json:"currency"`
	Cycle        string  `json:"cycle"`
	QuotaGB      float64 `json:"quota_gb"`
	Labels       string  `json:"labels"`
	Tags         string  `json:"tags"`
	PublicRemark string  `json:"public_remark"`
	Remark       string  `json:"remark"`
}

func (s *Server) exportNodes(sel map[string]bool) []ExportNode {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	out := []ExportNode{}
	for _, n := range s.store.D.Nodes {
		if !sel[n.ID] {
			continue
		}
		g := ""
		if gr := s.store.group(n.GroupID); gr != nil {
			g = gr.Name
		}
		out = append(out, ExportNode{Name: n.Name, Group: g, Country: firstNonEmpty(n.Country, n.Info.Country), Online: s.nodeOnline(n.ID),
			Pending: n.Pending, Hidden: n.Hidden, Mute: n.Mute, OS: n.Info.OS, Arch: n.Info.Arch, IPv4: n.Info.IPv4, IPv6: n.Info.IPv6,
			Version: n.Info.Version, Expire: n.Expire, AutoRenew: n.AutoRenew, NoNets: n.NoNets, Price: n.Price, Currency: n.Currency, Cycle: n.Cycle,
			QuotaGB: n.QuotaGB, Labels: n.Labels, Tags: n.Tags, PublicRemark: n.PublicRemark, Remark: n.Remark})
	}
	return out
}

// ---------- data size & cleanup ----------

func fileSize(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}

func dirSize(p string) (int64, int) {
	var total int64
	n := 0
	filepath.Walk(p, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			total += fi.Size()
			n++
		}
		return nil
	})
	return total, n
}

func (s *Server) handleDataStats(w http.ResponseWriter, r *http.Request) {
	dir := s.opt.DataDir
	series, mem := s.hist.Stats()
	bk, bkN := dirSize(s.backupDir())
	var pre int64
	m, _ := filepath.Glob(filepath.Join(dir, "*.pre-import-*"))
	for _, p := range m {
		pre += fileSize(p)
	}
	writeJSON(w, map[string]any{"ok": true,
		"data_json": fileSize(filepath.Join(dir, "data.json")), "history_gob": fileSize(s.histPath()),
		"audit_log": fileSize(s.auditPath()), "backups": bk, "backups_count": bkN, "pre_import": pre, "pre_import_count": len(m),
		"series": series, "history_mem": mem, "orphans": len(s.orphanSeries())})
}

// orphanSeries lists history keys whose node, service or ping task no longer exists.
func (s *Server) orphanSeries() []string {
	s.store.mu.RLock()
	live := map[string]bool{}
	for _, n := range s.store.D.Nodes {
		live["n:"+n.ID] = true
	}
	for _, sv := range s.store.D.Services {
		live["s:"+sv.ID] = true
	}
	for _, p := range s.store.D.PingTasks {
		live["p:"+p.ID] = true
	}
	s.store.mu.RUnlock()
	var out []string
	for _, k := range s.hist.Keys("") {
		parts := strings.SplitN(k, ":", 3)
		if len(parts) < 2 || !live[parts[0]+":"+parts[1]] {
			out = append(out, k)
		}
	}
	return out
}

// handleDataCleanup: {"orphans":true,"pre_import":true,"history":false}
func (s *Server) handleDataCleanup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Orphans, PreImport, History bool
	}
	decode(r, &req)
	res := map[string]any{"ok": true}
	if req.History {
		res["series"] = s.hist.Retain(func(string) bool { return false })
	} else if req.Orphans {
		orph := map[string]bool{}
		for _, k := range s.orphanSeries() {
			orph[k] = true
		}
		res["series"] = s.hist.Retain(func(k string) bool { return !orph[k] })
	}
	if req.PreImport {
		m, _ := filepath.Glob(filepath.Join(s.opt.DataDir, "*.pre-import-*"))
		for _, p := range m {
			os.Remove(p)
		}
		res["files"] = len(m)
	}
	if err := s.hist.Save(s.histPath()); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, res)
}

// ---------- dashboard ----------

type dashNode struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Country string  `json:"country"`
	Value   float64 `json:"value"`
	Extra   string  `json:"extra,omitempty"`
}

type dashExpire struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Country   string  `json:"country"`
	Expire    string  `json:"expire"`
	Days      int     `json:"days"`
	Price     float64 `json:"price"`
	Currency  string  `json:"currency"`
	Cycle     string  `json:"cycle"`
	AutoRenew bool    `json:"auto_renew"`
}

type dashNet struct {
	ID, Name, Country string
	Key, Line         string
	Avg, Loss         float64
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	from := now.Add(-24 * time.Hour).Unix()
	type nodeSnap struct {
		n      Node
		online bool
		cpu    float64
		mem    float64
		nets   []NetView
	}
	st := s.publicState(true)
	online := map[string]NodeView{}
	for _, v := range st.Nodes {
		online[v.ID] = v
	}
	s.store.mu.RLock()
	var total, on, pend, hidden int
	var expiring []dashExpire
	var cpus, mems, traffic []dashNode
	var nets, cands []dashNet
	order := append([]NetTarget(nil), s.store.D.Settings.Nets...)
	maxLoss := s.store.D.Settings.BestLossThreshold()
	var in24, out24 float64
	for _, n := range s.store.D.Nodes {
		if n.Pending {
			pend++
			continue
		}
		total++
		if n.Hidden {
			hidden++
		}
		cc := firstNonEmpty(n.Country, n.Info.Country)
		if d := s.daysLeft(n.Expire, now); d != -9999 && d <= 30 {
			expiring = append(expiring, dashExpire{n.ID, n.Name, cc, n.Expire, d, n.Price, n.Currency, n.Cycle, n.AutoRenew})
		}
		var ti, to float64
		for _, p := range s.hist.Query("n:"+n.ID+":in", from, now.Unix()) {
			if !math.IsNaN(float64(p.V)) {
				ti += float64(p.V) * 60
			}
		}
		for _, p := range s.hist.Query("n:"+n.ID+":out", from, now.Unix()) {
			if !math.IsNaN(float64(p.V)) {
				to += float64(p.V) * 60
			}
		}
		in24 += ti
		out24 += to
		if ti+to > 0 {
			traffic = append(traffic, dashNode{ID: n.ID, Name: n.Name, Country: cc, Value: ti + to})
		}
		v, ok := online[n.ID]
		if !ok || !v.Online || v.Report == nil {
			continue
		}
		if n.NoNets {
			v.Nets = nil // not in the best / worst carrier line lists
		}
		on++
		cpus = append(cpus, dashNode{ID: n.ID, Name: n.Name, Country: cc, Value: v.Report.CPU})
		if v.Report.MemTotal > 0 {
			mems = append(mems, dashNode{ID: n.ID, Name: n.Name, Country: cc, Value: float64(v.Report.MemUsed) * 100 / float64(v.Report.MemTotal)})
		}
		for _, nv := range v.Nets {
			if nv.Avg >= 0 || nv.Loss > 0 {
				cands = append(cands, dashNet{n.ID, n.Name, cc, nv.Key, nv.Name, nv.Avg, nv.Loss})
			}
			if nv.Avg >= 0 || nv.Loss > 0 {
				nets = append(nets, dashNet{n.ID, n.Name, cc, nv.Key, nv.Name, nv.Avg, nv.Loss})
			}
		}
	}
	// latency tasks opted in to the dashboard: extra tabs after the carriers
	dashTasks := s.dashTaskCandsLocked(online, now)
	for _, dt := range dashTasks {
		order = append(order, NetTarget{Key: dt.key, Name: dt.name})
		cands = append(cands, dt.cands...)
	}
	s.store.mu.RUnlock()
	top := func(l []dashNode, k int) []dashNode {
		sort.Slice(l, func(i, j int) bool { return l[i].Value > l[j].Value })
		if len(l) > k {
			l = l[:k]
		}
		return l
	}
	sort.Slice(expiring, func(i, j int) bool { return expiring[i].Days < expiring[j].Days })
	// worst lines: highest loss, then highest latency (timeouts count as worst)
	sort.Slice(nets, func(i, j int) bool {
		if nets[i].Loss != nets[j].Loss {
			return nets[i].Loss > nets[j].Loss
		}
		ai, aj := nets[i].Avg, nets[j].Avg
		if ai < 0 {
			ai = math.MaxFloat64
		}
		if aj < 0 {
			aj = math.MaxFloat64
		}
		return ai > aj
	})
	if len(nets) > 8 {
		nets = nets[:8]
	}
	var netOut []map[string]any
	for _, x := range nets {
		netOut = append(netOut, map[string]any{"id": x.ID, "name": x.Name, "country": x.Country, "key": x.Key, "line": x.Line, "avg": x.Avg, "loss": x.Loss})
	}
	events := s.alert.Recent()
	if len(events) > 8 {
		events = events[len(events)-8:]
	}
	b, _ := json.Marshal(map[string]any{"ok": true, "total": total, "online": on, "offline": total - on, "pending": pend, "hidden": hidden,
		"expiring": expiring, "traffic_in": in24, "traffic_out": out24, "traffic_top": top(traffic, 5),
		"cpu_top": top(cpus, 5), "mem_top": top(mems, 5), "nets": netOut, "best": BestLines(cands, order, 5, maxLoss), "worst": WorstLines(cands, order, 5), "best_max_loss": maxLoss, "events": events})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(b)
}

// BestLine is one network's fastest nodes on the dashboard.
type BestLine struct {
	Key   string           `json:"key"`
	Line  string           `json:"line"`
	Nodes []map[string]any `json:"nodes"`
}

// BestLines returns, per network (global targets in their configured order and
// names, then keys only used by per-node overrides), up to k online nodes:
// first those whose loss is below maxLoss percent, by lowest recent average
// latency; when fewer than k qualify, the rest is filled from the remaining
// nodes by lowest loss, then latency (timeouts last), each marked "over".
// Candidates with neither a latency nor any loss (no data yet) are ignored.
func BestLines(cands []dashNet, order []NetTarget, k int, maxLoss float64) []BestLine {
	by := map[string][]dashNet{}
	var keys []string
	names := map[string]string{}
	configured := map[string]bool{}
	for _, t := range order {
		configured[t.Key] = true
		if _, ok := names[t.Key]; !ok {
			names[t.Key] = t.Name
			keys = append(keys, t.Key)
		}
	}
	for _, c := range cands {
		if c.Avg < 0 && c.Loss <= 0 {
			continue
		}
		if _, ok := names[c.Key]; !ok {
			names[c.Key] = c.Line
			keys = append(keys, c.Key)
		}
		by[c.Key] = append(by[c.Key], c)
	}
	lat := func(x dashNet) float64 {
		if x.Avg < 0 {
			return math.MaxFloat64
		}
		return x.Avg
	}
	out := []BestLine{}
	for _, key := range keys {
		l := by[key]
		if len(l) == 0 && !configured[key] {
			continue
		}
		var good, rest []dashNet
		for _, x := range l {
			if x.Avg >= 0 && x.Loss < maxLoss {
				good = append(good, x)
			} else {
				rest = append(rest, x)
			}
		}
		sort.SliceStable(good, func(i, j int) bool {
			if good[i].Avg != good[j].Avg {
				return good[i].Avg < good[j].Avg
			}
			return good[i].Loss < good[j].Loss
		})
		sort.SliceStable(rest, func(i, j int) bool {
			if rest[i].Loss != rest[j].Loss {
				return rest[i].Loss < rest[j].Loss
			}
			return lat(rest[i]) < lat(rest[j])
		})
		bl := BestLine{Key: key, Line: names[key], Nodes: []map[string]any{}}
		add := func(x dashNet, over bool) {
			m := map[string]any{"id": x.ID, "name": x.Name, "country": x.Country, "avg": x.Avg, "loss": x.Loss}
			if over {
				m["over"] = true
			}
			bl.Nodes = append(bl.Nodes, m)
		}
		for _, x := range good {
			if len(bl.Nodes) >= k {
				break
			}
			add(x, false)
		}
		for _, x := range rest {
			if len(bl.Nodes) >= k {
				break
			}
			add(x, true)
		}
		out = append(out, bl)
	}
	return out
}

type dashTask struct {
	key, name string
	cands     []dashNet
}

// dashTaskWindow is how far back a task's average latency is taken from
// history: about the 100 probes its loss figure covers, 10 to 60 minutes.
func dashTaskWindow(interval int) time.Duration {
	interval = clampRange(interval, 1, maxPingIntervalSec, 30)
	w := time.Duration(interval*100) * time.Second
	if w < 10*time.Minute {
		w = 10 * time.Minute
	}
	if w > time.Hour {
		w = time.Hour
	}
	return w
}

// pingStale reports whether a ping task result is too old to rank: no result
// for 3 intervals plus a minute.
func pingStale(pt *PingTask, r *taskRes, now time.Time) bool {
	iv := clampRange(pt.Interval, 5, maxPingIntervalSec, 30)
	at := r.RecvAt
	if at == 0 {
		at = r.At
	}
	return now.Unix()-at > int64(3*iv+60)
}

// dashTaskCandsLocked returns, for each latency task with Dash on (in task
// order), one candidate per source node that is online, not pending and has a
// fresh result: loss is the agent's window loss, latency the average of the
// task's successful probes over dashTaskWindow (the last probe when history
// has none yet, -1 when they all timed out). The carrier-only "no nets" node
// flag does not apply here. Caller holds the store read lock.
func (s *Server) dashTaskCandsLocked(online map[string]NodeView, now time.Time) []dashTask {
	nodes := map[string]*Node{}
	for _, n := range s.store.D.Nodes {
		nodes[n.ID] = n
	}
	var out []dashTask
	for _, pt := range s.store.D.PingTasks {
		if !pt.Dash {
			continue
		}
		dt := dashTask{key: "p:" + pt.ID, name: pt.Name}
		type pick struct {
			n *Node
			r taskRes
		}
		var picks []pick
		s.mu.Lock()
		for _, src := range pt.Sources {
			n := nodes[src]
			if n == nil || n.Pending {
				continue
			}
			if v, ok := online[src]; !ok || !v.Online {
				continue
			}
			r := s.pingRes[pt.ID][src]
			if r == nil || pingStale(pt, r, now) {
				continue
			}
			picks = append(picks, pick{n, *r})
		}
		s.mu.Unlock()
		from := now.Add(-dashTaskWindow(pt.Interval)).Unix()
		for _, p := range picks {
			var sum float64
			var cnt int
			for _, pt2 := range s.hist.Query("p:"+pt.ID+":"+p.n.ID+":ms", from, now.Unix()) {
				if v := float64(pt2.V); !math.IsNaN(v) && v >= 0 {
					sum += v
					cnt++
				}
			}
			avg := -1.0
			if cnt > 0 {
				avg = math.Round(sum/float64(cnt)*10) / 10
			} else if p.r.OK && p.r.Ms >= 0 {
				avg = p.r.Ms
			}
			cc := firstNonEmpty(p.n.Country, p.n.Info.Country)
			dt.cands = append(dt.cands, dashNet{p.n.ID, p.n.Name, cc, dt.key, pt.Name, avg, p.r.Loss})
		}
		out = append(out, dt)
	}
	return out
}

// WorstLines returns, per line in the same order as BestLines, up to k nodes
// with the highest loss, then the highest latency (timeouts count as worst).
func WorstLines(cands []dashNet, order []NetTarget, k int) []BestLine {
	by := map[string][]dashNet{}
	var keys []string
	names := map[string]string{}
	configured := map[string]bool{}
	for _, t := range order {
		configured[t.Key] = true
		if _, ok := names[t.Key]; !ok {
			names[t.Key] = t.Name
			keys = append(keys, t.Key)
		}
	}
	for _, c := range cands {
		if c.Avg < 0 && c.Loss <= 0 {
			continue
		}
		if _, ok := names[c.Key]; !ok {
			names[c.Key] = c.Line
			keys = append(keys, c.Key)
		}
		by[c.Key] = append(by[c.Key], c)
	}
	lat := func(x dashNet) float64 {
		if x.Avg < 0 {
			return math.MaxFloat64
		}
		return x.Avg
	}
	out := []BestLine{}
	for _, key := range keys {
		l := by[key]
		if len(l) == 0 && !configured[key] {
			continue
		}
		sort.SliceStable(l, func(i, j int) bool {
			if l[i].Loss != l[j].Loss {
				return l[i].Loss > l[j].Loss
			}
			return lat(l[i]) > lat(l[j])
		})
		bl := BestLine{Key: key, Line: names[key], Nodes: []map[string]any{}}
		for _, x := range l {
			if len(bl.Nodes) >= k {
				break
			}
			bl.Nodes = append(bl.Nodes, map[string]any{"id": x.ID, "name": x.Name, "country": x.Country, "avg": x.Avg, "loss": x.Loss})
		}
		out = append(out, bl)
	}
	return out
}
