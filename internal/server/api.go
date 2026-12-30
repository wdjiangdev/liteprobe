package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/history"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func (s *Server) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /ws/agent", s.handleAgentWS)
	m.HandleFunc("GET /install.sh", s.handleInstallScript)
	m.HandleFunc("GET /download/{file}", s.handleDownload)
	m.HandleFunc("GET /flags/{file}", s.handleFlag)

	m.HandleFunc("GET /api/state", s.viewGuard(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.publicState(s.isAdmin(r))) }))
	m.HandleFunc("GET /api/history", s.viewGuard(s.handleNodeHistory))
	m.HandleFunc("GET /api/svc_history", s.viewGuard(s.handleSvcHistory))
	m.HandleFunc("GET /api/ping_history", s.viewGuard(s.handlePingHistory))
	m.HandleFunc("POST /api/login", s.handleLogin)
	m.HandleFunc("POST /api/logout", s.handleLogout)

	// public JSON API v1 (optionally token protected)
	m.HandleFunc("GET /api/v1/nodes", s.v1(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.publicState(false).Nodes) }))
	m.HandleFunc("GET /api/v1/nodes/{id}", s.v1(func(w http.ResponseWriter, r *http.Request) {
		for _, n := range s.publicState(false).Nodes {
			if n.ID == r.PathValue("id") {
				writeJSON(w, n)
				return
			}
		}
		httpErr(w, 404, "节点不存在")
	}))
	m.HandleFunc("GET /api/v1/nodes/{id}/history", s.v1(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		q.Set("node", r.PathValue("id"))
		r.URL.RawQuery = q.Encode()
		s.handleNodeHistory(w, r)
	}))
	m.HandleFunc("GET /api/v1/services", s.v1(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.publicState(false).Services) }))

	// admin
	a := func(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, s.admin(h)) }
	a("GET /api/admin/data", s.handleAdminData)
	a("POST /api/admin/settings", s.handleSettings)
	a("POST /api/admin/password", s.handlePassword)
	a("POST /api/admin/node", s.handleNodeSave)
	a("POST /api/admin/node/delete", s.handleNodeDelete)
	a("POST /api/admin/group", s.handleGroupSave)
	a("POST /api/admin/group/delete", s.handleGroupDelete)
	a("POST /api/admin/service", s.handleServiceSave)
	a("POST /api/admin/service/delete", s.handleServiceDelete)
	a("POST /api/admin/pingtask", s.handlePingSave)
	a("POST /api/admin/pingtask/delete", s.handlePingDelete)
	a("POST /api/admin/alert/test", s.handleAlertTest)
	a("POST /api/admin/trace", s.handleTraceStart)
	a("GET /api/admin/trace", s.handleTraceGet)
	a("GET /api/admin/backup", s.handleBackupExport)
	a("POST /api/admin/restore", s.handleBackupImport)
	a("GET /api/admin/backups", s.handleLocalBackups)
	a("POST /api/admin/backups", s.handleLocalBackupNow)
	a("GET /api/admin/backups/{name}", s.handleLocalBackupGet)
	a("GET /api/admin/sessions", s.handleSessions)
	a("POST /api/admin/sessions/revoke", s.handleSessionRevoke)
	a("POST /api/admin/totp/setup", s.handleTOTPSetup)
	a("GET /api/admin/totp/qr.png", s.handleTOTPQR)
	a("POST /api/admin/totp/enable", s.handleTOTPEnable)
	a("POST /api/admin/totp/disable", s.handleTOTPDisable)
	a("GET /api/admin/audit", s.handleAudit)
	a("POST /api/admin/audit/clear", s.handleAuditClear)
	a("POST /api/admin/share", s.handleShareCreate)
	a("POST /api/admin/share/delete", s.handleShareDelete)
	a("GET /api/admin/dashboard", s.handleDashboard)
	a("GET /api/admin/data/stats", s.handleDataStats)
	a("POST /api/admin/data/cleanup", s.handleDataCleanup)
	a("POST /api/admin/nodes/batch", s.handleNodeBatch)
	a("POST /api/admin/order", s.handleOrder)

	sub, _ := fs.Sub(s.opt.Web, "web")
	files := http.FileServer(http.FS(sub))
	ver := s.opt.Version
	s.assets = assetHashes(sub)
	m.HandleFunc("GET /{$}", s.servePublic(sub, "index.html"))
	m.HandleFunc("GET /index.html", s.servePublic(sub, "index.html"))
	m.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) { s.serveAdminPage(w, r, sub, ver) })
	m.HandleFunc("GET /manifest.json", s.handleManifest)
	m.HandleFunc("GET /node", s.servePublic(sub, "node.html"))
	m.Handle("GET /", s.staticCache(files))
	return secHeaders(m)
}

var assetRef = regexp.MustCompile(`((?:src|href)="(/[A-Za-z0-9_\-]+\.(?:css|js)))"`)

// assetHashes maps each embedded /x.css and /x.js to a short hash of its
// content, used as its ?v= so a page always loads exactly the CSS/JS it was
// built with — even between builds that share a version string.
func assetHashes(f fs.FS) map[string]string {
	out := map[string]string{}
	fs.WalkDir(f, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(p, ".css") && !strings.HasSuffix(p, ".js")) || strings.Contains(p, "/") {
			return nil
		}
		if b, err := fs.ReadFile(f, p); err == nil {
			h := sha256.Sum256(b)
			out["/"+p] = hex.EncodeToString(h[:5])
		}
		return nil
	})
	return out
}

// versionAssets rewrites the page's CSS/JS references to content-hashed URLs
// (/app.css?v=<hash>); a file without a known hash gets the release version.
func (s *Server) versionAssets(b []byte) []byte {
	return assetRef.ReplaceAllFunc(b, func(m []byte) []byte {
		sm := assetRef.FindSubmatch(m)
		v := s.assets[string(sm[2])]
		if v == "" {
			v = s.opt.Version
		}
		return []byte(string(sm[1]) + "?v=" + url.QueryEscape(v) + `"`)
	})
}

// staticCache: an asset requested with its current content hash may be cached
// for good; anything else (unversioned, or an old/unknown ?v=) must revalidate,
// so a CDN never stores new bytes under an old hash.
func (s *Server) staticCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query().Get("v")
		switch {
		case v != "" && (v == s.assets[r.URL.Path] || (s.assets[r.URL.Path] == "" && v == s.opt.Version)):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case strings.HasPrefix(r.URL.Path, "/download/") || r.URL.Path == "/install.sh":
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		h.ServeHTTP(w, r)
	})
}

// Content-Security-Policy. The pages load only their own scripts (no inline
// script, no eval); inline style attributes are used, images may be a custom
// favicon on another host or a data: URL. A public page that carries the
// admin's custom header/footer HTML gets cspCustom instead, which also allows
// inline and https scripts, styles and frames, so analytics snippets or badges
// pasted there keep working.
const (
	cspStrict = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https: http:; " +
		"font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'; " +
		"manifest-src 'self'; worker-src 'self'"
	cspCustom = "default-src 'self'; script-src 'self' 'unsafe-inline' https:; style-src 'self' 'unsafe-inline' https:; img-src 'self' data: https: http:; " +
		"font-src 'self' data: https:; connect-src 'self' https:; frame-src https:; object-src 'none'; base-uri 'self'; form-action 'self'; " +
		"frame-ancestors 'self'; manifest-src 'self'; worker-src 'self'"
)

func secHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			w.Header().Set("Content-Security-Policy", cspStrict)
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	out := map[string]any{"ok": false, "error": msg}
	if c, d := errCode(msg); c != "" {
		out["code"] = c
		if d != "" {
			out["detail"] = d
		}
	}
	json.NewEncoder(w).Encode(out)
}

func ok() map[string]any { return map[string]any{"ok": true} }

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) {
			httpErr(w, 401, "未登录")
			return
		}
		if r.Method != "GET" && r.Header.Get("X-LP") != "1" { // CSRF guard
			httpErr(w, 403, "bad request")
			return
		}
		s.auditWrite(h)(w, r)
	}
}

func (s *Server) v1(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.store.mu.RLock()
		tok, private := s.store.D.Settings.APIToken, s.store.D.Settings.Private
		s.store.mu.RUnlock()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if private && tok == "" && !s.isAdmin(r) {
			httpErr(w, 401, "私有站点：设置公开 API Token 后才能访问 /api/v1")
			return
		}
		if tok != "" {
			got := r.URL.Query().Get("token")
			if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
				got = strings.TrimPrefix(a, "Bearer ")
			}
			if got != tok {
				httpErr(w, 401, "token required")
				return
			}
		}
		h(w, r)
	}
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}

// ---------- public state ----------

type NetView struct {
	Key   string    `json:"key"`
	Name  string    `json:"name"`
	Ms    float64   `json:"ms"`
	Avg   float64   `json:"avg"`
	Loss  float64   `json:"loss"`
	Err   string    `json:"err,omitempty"` // last probe's failure reason, e.g. "dns"
	Spark []float64 `json:"spark"`
}

type NodeView struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Group        string        `json:"group"`
	Hidden       bool          `json:"hidden,omitempty"`
	Country      string        `json:"country"`
	OS           string        `json:"os"`
	Arch         string        `json:"arch"`
	Kernel       string        `json:"kernel,omitempty"`
	Virt         string        `json:"virt"`
	CPUModel     string        `json:"cpu_model"`
	CPUCores     int           `json:"cpu_cores"`
	IPv4         bool          `json:"has_ipv4"`
	IPv6         bool          `json:"has_ipv6"`
	Version      string        `json:"version"`
	Online       bool          `json:"online"`
	LastSeen     int64         `json:"last_seen"`
	Report       *proto.Report `json:"report,omitempty"`
	Nets         []NetView     `json:"nets"`
	TrafficUsed  uint64        `json:"traffic_used"`
	TrafficIn    uint64        `json:"traffic_in"`
	TrafficOut   uint64        `json:"traffic_out"`
	PeriodUp     uint64        `json:"period_up"`   // current billing period, outbound (= traffic_out)
	PeriodDown   uint64        `json:"period_down"` // current billing period, inbound (= traffic_in)
	TrafficQuota uint64        `json:"traffic_quota"`
	TrafficMode  string        `json:"traffic_mode"`
	TrafficReset int64         `json:"traffic_reset"`
	Expire       string        `json:"expire,omitempty"`
	DaysLeft     *int          `json:"days_left,omitempty"`
	Price        float64       `json:"price,omitempty"`
	Currency     string        `json:"currency,omitempty"`
	Cycle        string        `json:"cycle,omitempty"`
	RemainValue  *float64      `json:"remain_value,omitempty"`
	Labels       string        `json:"labels,omitempty"`
	Tags         []TagView     `json:"tags,omitempty"`
	PublicRemark string        `json:"public_remark,omitempty"`
	NoNets       bool          `json:"no_nets,omitempty"` // three-network latency not measured (不测三网)
}

// TagView is one public homepage tag; Color is a palette name (see tagColors).
type TagView struct {
	Text  string `json:"text"`
	Color string `json:"color,omitempty"`
}

type SvcRunnerView struct {
	Runner string  `json:"runner"`
	OK     bool    `json:"ok"`
	Ms     float64 `json:"ms"`
	Code   int     `json:"code,omitempty"`
	Err    string  `json:"err,omitempty"`
	At     int64   `json:"at"`
	Stale  bool    `json:"stale,omitempty"` // no result for 3 intervals: status unknown
}

type SvcView struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Type     string          `json:"type"`
	Target   string          `json:"target,omitempty"`
	Status   string          `json:"status"` // up | down | unknown
	CertDays *int            `json:"cert_days,omitempty"`
	Runners  []SvcRunnerView `json:"runners"`
}

type PingView struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Target  string           `json:"target"`
	Results []map[string]any `json:"results"`
}

type State struct {
	Title    string      `json:"title"`
	Version  string      `json:"version"`
	Admin    bool        `json:"admin"`
	Now      int64       `json:"now"`
	Groups   []GroupView `json:"groups"`
	Nodes    []NodeView  `json:"nodes"`
	Services []SvcView   `json:"services"`
	Pings    []PingView  `json:"pings"`
}

type GroupView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) publicState(admin bool) State { return s.publicStateAt(admin, time.Now()) }

func (s *Server) publicStateAt(admin bool, now time.Time) State {
	stale := s.staleAfter()
	// Snapshot everything needed under the locks, then build the views
	// lock-free: sorting, tag parsing, sparkline copies and time math must
	// not stall agent reports (s.mu) or admin writes (store.mu).
	type rtSnap struct {
		live   bool
		rep    *proto.Report
		sparks map[string][]float64
	}
	s.store.mu.RLock()
	title := s.store.D.Settings.SiteTitle
	groups := make([]Group, 0, len(s.store.D.Groups))
	for _, g := range s.store.D.Groups {
		groups = append(groups, *g)
	}
	nodes := make([]Node, 0, len(s.store.D.Nodes))
	netsOf := make(map[string][]NetTarget, len(s.store.D.Nodes))
	for _, n := range s.store.D.Nodes {
		nodes = append(nodes, *n)
		netsOf[n.ID] = append([]NetTarget(nil), s.store.netsFor(n)...)
	}
	services := make([]Service, 0, len(s.store.D.Services))
	for _, sv := range s.store.D.Services {
		services = append(services, *sv)
	}
	pings := make([]PingTask, 0, len(s.store.D.PingTasks))
	for _, pt := range s.store.D.PingTasks {
		pings = append(pings, *pt)
	}
	s.store.mu.RUnlock()

	s.mu.Lock()
	rts := make(map[string]*rtSnap, len(nodes))
	for i := range nodes {
		rt := s.rt[nodes[i].ID]
		if !liveRT(rt, now, stale) {
			continue
		}
		snap := &rtSnap{live: true, rep: rt.rep, sparks: map[string][]float64{}}
		for k, rr := range rt.recent {
			if rr != nil {
				snap.sparks[k] = rr.list()
			}
		}
		rts[nodes[i].ID] = snap
	}
	svcRes := make(map[string]map[string]taskRes, len(s.svcRes))
	for id, m := range s.svcRes {
		cp := make(map[string]taskRes, len(m))
		for runner, r := range m {
			if r != nil {
				cp[runner] = *r
			}
		}
		svcRes[id] = cp
	}
	pingRes := make(map[string]map[string]taskRes, len(s.pingRes))
	for id, m := range s.pingRes {
		cp := make(map[string]taskRes, len(m))
		for src, r := range m {
			if r != nil {
				cp[src] = *r
			}
		}
		pingRes[id] = cp
	}
	s.mu.Unlock()

	st := State{Title: title, Version: s.opt.Version, Admin: admin, Now: now.Unix()}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Sort < groups[j].Sort })
	for _, g := range groups {
		st.Groups = append(st.Groups, GroupView{g.ID, g.Name})
	}
	// default order: groups by their manual order, then nodes by theirs
	grank := map[string]int{}
	for i, g := range groups {
		grank[g.ID] = i
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		gi, gj := grank[nodes[i].GroupID], grank[nodes[j].GroupID]
		if gi != gj {
			return gi < gj
		}
		return nodes[i].Sort < nodes[j].Sort
	})
	names := map[string]string{}
	for i := range nodes {
		n := &nodes[i]
		names[n.ID] = n.Name
		if n.Pending || (n.Hidden && !admin) { // pending nodes live in the admin list only
			continue
		}
		v := NodeView{ID: n.ID, Name: n.Name, Group: n.GroupID, Hidden: n.Hidden, Country: firstNonEmpty(n.Country, n.Info.Country),
			OS: n.Info.OS, Arch: n.Info.Arch, Kernel: n.Info.Kernel, Virt: n.Info.Virt, CPUModel: n.Info.CPUModel, CPUCores: n.Info.CPUCores,
			IPv4: n.Info.IPv4 != "", IPv6: n.Info.IPv6 != "", Version: n.Info.Version, LastSeen: n.Info.LastSeen,
			TrafficUsed: n.Traffic.Used(n.Mode), TrafficIn: n.Traffic.In, TrafficOut: n.Traffic.Out, PeriodUp: n.Traffic.Out, PeriodDown: n.Traffic.In,
			TrafficQuota: uint64(n.QuotaGB * (1 << 30)), TrafficMode: firstNonEmpty(n.Mode, "sum"),
			TrafficReset: NextReset(now.In(s.tz()), n.ResetDay).Unix(),
			Expire:       n.Expire, Price: n.Price, Currency: n.Currency, Cycle: n.Cycle, Labels: n.Labels,
			Tags: ParseTags(n.Tags), PublicRemark: n.PublicRemark, NoNets: n.NoNets}
		if d := s.daysLeft(n.Expire, now); d != -9999 {
			v.DaysLeft = &d
			if rv, ok := RemainValue(n.Price, n.Cycle, d); ok {
				v.RemainValue = &rv
			}
		}
		rt := rts[n.ID]
		live := rt != nil && rt.live
		for _, t := range netsOf[n.ID] {
			nv := NetView{Key: t.Key, Name: t.Name, Ms: -1, Avg: -1}
			if live {
				for _, ns := range rt.rep.Nets {
					if ns.Key == t.Key {
						nv.Ms, nv.Avg, nv.Loss, nv.Err = ns.Ms, ns.Avg, ns.Loss, ns.Err
					}
				}
				nv.Spark = rt.sparks[t.Key]
			}
			v.Nets = append(v.Nets, nv)
		}
		if live {
			v.Online = true
			v.Report = rt.rep
		}
		st.Nodes = append(st.Nodes, v)
	}
	for i := range services {
		sv := &services[i]
		if !sv.Public && !admin {
			continue
		}
		vw := SvcView{ID: sv.ID, Name: sv.Name, Type: sv.Type, Status: "unknown"}
		if admin {
			vw.Target = sv.Target
		}
		up, down := 0, 0
		var cert int64
		for runner, r := range svcRes[sv.ID] {
			if !contains(sv.Runners, runner) {
				continue
			}
			rn := "服务端"
			if runner != "server" {
				rn = names[runner]
			}
			r := r
			stale := svcStale(sv, &r, now)
			vw.Runners = append(vw.Runners, SvcRunnerView{Runner: rn, OK: r.OK, Ms: r.Ms, Code: r.Code, Err: r.Err, At: r.At, Stale: stale})
			if stale {
				// counts neither as up nor down: the runner stopped reporting
			} else if r.OK {
				up++
			} else {
				down++
			}
			if r.CertExpiry > 0 && (cert == 0 || r.CertExpiry < cert) {
				cert = r.CertExpiry
			}
		}
		if down > 0 {
			vw.Status = "down"
		} else if up > 0 {
			vw.Status = "up"
		}
		if cert > 0 {
			d := int(time.Until(time.Unix(cert, 0)).Hours() / 24)
			vw.CertDays = &d
		}
		st.Services = append(st.Services, vw)
	}
	for i := range pings {
		pt := &pings[i]
		if !pt.Public && !admin {
			continue
		}
		pv := PingView{ID: pt.ID, Name: pt.Name}
		if pt.TargetNode != "" {
			pv.Target = "节点 " + names[pt.TargetNode]
		} else if admin {
			pv.Target = pt.Host
		}
		for _, src := range pt.Sources {
			res := map[string]any{"node_id": src, "node": names[src]}
			if r, ok := pingRes[pt.ID][src]; ok {
				res["ms"], res["loss"], res["ok"], res["at"] = r.Ms, r.Loss, r.OK, r.At
				if !r.OK && r.Err != "" {
					res["err"] = r.Err // failure reason code (dns/timeout/...); absent from older agents
				}
			}
			pv.Results = append(pv.Results, res)
		}
		st.Pings = append(st.Pings, pv)
	}
	return st
}

// ---------- history ----------

func rangeSec(r string) int64 {
	switch r {
	case "1h":
		return 3600
	case "4h":
		return 4 * 3600
	case "6h":
		return 6 * 3600
	case "7d":
		return 7 * 86400
	case "30d":
		return 30 * 86400
	default:
		return 86400
	}
}

type HistoryResp struct {
	From   int64                 `json:"from"`
	Step   int64                 `json:"step"`
	Times  []int64               `json:"times"`
	Series map[string][]*float64 `json:"series"`
}

func (s *Server) seriesResp(prefix string, keys []string, rng string) HistoryResp {
	to := time.Now().Unix()
	from := to - rangeSec(rng)
	step := int64(history.FineStep)
	if to-from > history.FineSpan() {
		step = history.CoarseStep
	}
	from = from / step * step
	resp := HistoryResp{From: from, Step: step, Series: map[string][]*float64{}}
	for t := from; t <= to; t += step {
		resp.Times = append(resp.Times, t)
	}
	for _, k := range keys {
		vals := make([]*float64, len(resp.Times))
		for _, p := range s.hist.Query(prefix+k, from, to) {
			i := (p.T - from) / step
			if i >= 0 && int(i) < len(vals) && !math.IsNaN(float64(p.V)) {
				f := math.Round(float64(p.V)*100) / 100
				vals[i] = &f
			}
		}
		resp.Series[k] = vals
	}
	return resp
}

func (s *Server) canSeeNode(id string, admin bool) bool {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	n := s.store.node(id)
	return n != nil && ((!n.Hidden && !n.Pending) || admin)
}

func (s *Server) handleNodeHistory(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("node")
	if !s.canSeeNode(id, s.isAdmin(r)) {
		httpErr(w, 404, "节点不存在")
		return
	}
	keys := []string{"cpu", "mem", "swap", "disk", "load", "in", "out", "tcp", "udp", "procs"}
	for _, nk := range []string{"ct", "cu", "cm"} {
		keys = append(keys, "lat_"+nk, "loss_"+nk)
	}
	writeJSON(w, s.seriesResp("n:"+id+":", keys, r.URL.Query().Get("range")))
}

func (s *Server) handleSvcHistory(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	admin := s.isAdmin(r)
	s.store.mu.RLock()
	var sv *Service
	for _, x := range s.store.D.Services {
		if x.ID == id && (x.Public || admin) {
			sv = x
		}
	}
	var keys []string
	if sv != nil {
		for _, rn := range sv.Runners {
			keys = append(keys, rn+":ms", rn+":up")
		}
	}
	s.store.mu.RUnlock()
	if sv == nil {
		httpErr(w, 404, "不存在")
		return
	}
	writeJSON(w, s.seriesResp("s:"+id+":", keys, r.URL.Query().Get("range")))
}

func (s *Server) handlePingHistory(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("task")
	admin := s.isAdmin(r)
	s.store.mu.RLock()
	var keys []string
	found := false
	for _, pt := range s.store.D.PingTasks {
		if pt.ID == id && (pt.Public || admin) {
			found = true
			for _, src := range pt.Sources {
				keys = append(keys, src+":ms", src+":loss")
			}
		}
	}
	s.store.mu.RUnlock()
	if !found {
		httpErr(w, 404, "不存在")
		return
	}
	writeJSON(w, s.seriesResp("p:"+id+":", keys, r.URL.Query().Get("range")))
}

// ---------- auth handlers ----------

// ---------- admin data ----------

func (s *Server) baseURL(r *http.Request, configured string) string {
	if configured != "" {
		return strings.TrimRight(configured, "/")
	}
	scheme := "http"
	if s.requestHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) handleAdminData(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	d := s.store.D
	b, _ := json.Marshal(d)
	base := s.baseURL(r, d.Settings.BaseURL)
	s.store.mu.RUnlock()
	var out map[string]any
	json.Unmarshal(b, &out)
	if st, ok := out["settings"].(map[string]any); ok {
		delete(st, "admin_hash")
		delete(st, "session_secret")
		delete(st, "totp_secret")
		delete(st, "totp_backup")
		delete(st, "totp_last_use")
		st["totp_enabled"] = d.Settings.TOTPSecret != ""
		st["totp_backup_left"] = len(d.Settings.TOTPBackup)
		st["geo_lookup"] = !d.Settings.NoGeo
		st["best_max_loss"] = d.Settings.BestLossThreshold()
	}
	online := map[string]bool{}
	s.mu.Lock()
	stale, now := s.staleAfter(), time.Now()
	for id, rt := range s.rt {
		online[id] = liveRT(rt, now, stale)
	}
	s.mu.Unlock()
	delete(out, "sessions")
	out["online"] = online
	out["base_url"] = base
	out["version"] = s.opt.Version
	out["events"] = s.alert.Recent()
	writeJSON(w, out)
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]{1,253}$`)

func validNets(nets []NetTarget) []NetTarget {
	var out []NetTarget
	for _, t := range nets {
		t.Host = strings.TrimSpace(t.Host)
		if t.Host == "" || !hostRe.MatchString(t.Host) {
			continue
		}
		if t.Method != "icmp" {
			t.Method = "tcp"
		}
		if t.Port <= 0 || t.Port > 65535 {
			t.Port = 80
		}
		if t.Interval < 1 {
			t.Interval = 3
		}
		if t.Interval > 600 {
			t.Interval = 600
		}
		out = append(out, t)
	}
	return out
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var req map[string]json.RawMessage
	if err := decode(r, &req); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.store.mu.Lock()
	st := &s.store.D.Settings
	retention := false
	for k, v := range req {
		switch k {
		case "site_title":
			json.Unmarshal(v, &st.SiteTitle)
		case "default_lang":
			var l string
			json.Unmarshal(v, &l)
			if l != "en" && l != "auto" {
				l = "zh"
			}
			st.DefaultLang = l
		case "base_url":
			json.Unmarshal(v, &st.BaseURL)
		case "timezone":
			json.Unmarshal(v, &st.Timezone)
		case "report_interval":
			json.Unmarshal(v, &st.ReportInterval)
			if st.ReportInterval < 1 || st.ReportInterval > 60 {
				st.ReportInterval = 2
			}
		case "api_token":
			json.Unmarshal(v, &st.APIToken)
		case "auto_update":
			json.Unmarshal(v, &st.AutoUpdate)
		case "best_max_loss":
			var f float64
			if json.Unmarshal(v, &f) == nil {
				if f <= 0 || f > 100 || math.IsNaN(f) {
					f = DefaultBestMaxLoss
				}
				st.BestMaxLoss = math.Round(f*10) / 10
			}
		case "geo_lookup":
			var on bool
			json.Unmarshal(v, &on)
			st.NoGeo = !on
		case "alert":
			var a AlertSettings
			if json.Unmarshal(v, &a) == nil {
				a.Channels = cleanChannels(a.Channels)
				MigrateAlert(&a)
				clampAlertSettings(&a)
				syncLegacy(&a)
				st.Alert = a
			}
		case "reg_token":
			var t string
			if json.Unmarshal(v, &t) == nil && t == "reset" {
				st.RegToken = RandHex(16)
			}
		case "site_desc":
			json.Unmarshal(v, &st.SiteDesc)
			st.SiteDesc = clip(st.SiteDesc, 300)
		case "favicon":
			json.Unmarshal(v, &st.Favicon)
			st.Favicon = clip(strings.TrimSpace(st.Favicon), 100000)
		case "header_html":
			json.Unmarshal(v, &st.HeaderHTML)
			st.HeaderHTML = clip(st.HeaderHTML, 20000)
		case "footer_html":
			json.Unmarshal(v, &st.FooterHTML)
			st.FooterHTML = clip(st.FooterHTML, 20000)
		case "private":
			json.Unmarshal(v, &st.Private)
		case "hist_fine_days":
			json.Unmarshal(v, &st.HistFineDays)
			if st.HistFineDays < 1 || st.HistFineDays > 3 {
				st.HistFineDays = 1
			}
			retention = true
		case "hist_coarse_days":
			json.Unmarshal(v, &st.HistCoarseDays)
			if st.HistCoarseDays < 7 || st.HistCoarseDays > 180 {
				st.HistCoarseDays = 30
			}
			retention = true
		case "auto_backup":
			json.Unmarshal(v, &st.AutoBackup)
		case "auto_backup_no_hist":
			json.Unmarshal(v, &st.AutoBackupNoHist)
		case "auto_backup_keep":
			json.Unmarshal(v, &st.AutoBackupKeep)
			if st.AutoBackupKeep < 1 || st.AutoBackupKeep > 365 {
				st.AutoBackupKeep = 7
			}
		case "nets":
			var nets []NetTarget
			if json.Unmarshal(v, &nets) == nil {
				if vn := validNets(nets); len(vn) > 0 {
					st.Nets = vn
				}
			}
		}
	}
	fine, coarse := st.HistFineDays, st.HistCoarseDays
	s.store.mu.Unlock()
	if retention {
		history.SetRetention(fine, coarse)
		s.hist.Resize()
	}
	s.setLoc()
	s.realignTraffic()
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, ok())
}

func (s *Server) handleNodeSave(w http.ResponseWriter, r *http.Request) {
	var req Node
	if err := decode(r, &req); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		httpErr(w, 400, "名称不能为空")
		return
	}
	s.store.mu.Lock()
	n := s.store.node(req.ID)
	if n == nil {
		n = &Node{ID: s.store.newNodeID(), Token: RandHex(16), ResetDay: 1, Mode: "sum", Sort: len(s.store.D.Nodes)}
		s.store.D.Nodes = append(s.store.D.Nodes, n)
	}
	n.Name, n.Hidden, n.Sort, n.Country, n.Mute, n.NoUpdate = req.Name, req.Hidden, req.Sort, strings.ToUpper(req.Country), req.Mute, req.NoUpdate
	if s.store.group(req.GroupID) != nil {
		n.GroupID = req.GroupID
	} else if n.GroupID == "" {
		n.GroupID = s.store.D.Groups[0].ID
	}
	n.NetsOverride = validNets(req.NetsOverride)
	if req.ResetDay < 1 || req.ResetDay > 31 {
		req.ResetDay = 1
	}
	n.ResetDay, n.QuotaGB, n.Expire, n.Price, n.Currency, n.Cycle, n.Labels = req.ResetDay, req.QuotaGB, req.Expire, req.Price, req.Currency, req.Cycle, req.Labels
	n.Tags, n.PublicRemark, n.Remark = req.Tags, req.PublicRemark, req.Remark
	normNodeText(n) // whitelist currency / cycle / date / country, clip free text
	n.AutoRenew = req.AutoRenew
	n.NoNets = req.NoNets
	if req.OfflineGrace >= 0 && req.OfflineGrace <= 86400 {
		n.OfflineGrace = req.OfflineGrace
	}
	if req.ClaimIPs != nil {
		n.ClaimIPs = normIPs(req.ClaimIPs)
	}
	switch req.Mode {
	case "in", "out", "max", "sum":
		n.Mode = req.Mode
	}
	if req.Traffic.PeriodStart == -1 { // manual reset request from UI
		n.Traffic.In, n.Traffic.Out = 0, 0
	}
	if n.Traffic.PeriodStart > 0 { // reset day edited: move the boundary, keep the counted traffic
		n.Traffic.Align(time.Now().In(s.tz()), n.ResetDay, s.trafficCfg(n), s.trafficInteg(n.ID))
	}
	if n.Mute {
		s.alert.Forget("n:" + n.ID + ":")
	}
	id := n.ID
	s.store.mu.Unlock()
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, map[string]any{"ok": true, "id": id})
}

type idReq struct{ ID string }

func (s *Server) handleNodeDelete(w http.ResponseWriter, r *http.Request) {
	var req idReq
	decode(r, &req)
	s.store.mu.Lock()
	var keep []*Node
	for _, n := range s.store.D.Nodes {
		if n.ID != req.ID {
			keep = append(keep, n)
		}
	}
	s.store.D.Nodes = keep
	s.store.unlinkNodeLocked(req.ID)
	s.store.mu.Unlock()
	s.purgeNode(req.ID)
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, ok())
}

func (s *Server) handleGroupSave(w http.ResponseWriter, r *http.Request) {
	var req Group
	decode(r, &req)
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		httpErr(w, 400, "名称不能为空")
		return
	}
	s.store.mu.Lock()
	g := s.store.group(req.ID)
	if g == nil {
		g = &Group{ID: uniqueID(func(id string) bool { return s.store.group(id) != nil }), RegToken: RandHex(16), Sort: len(s.store.D.Groups)}
		s.store.D.Groups = append(s.store.D.Groups, g)
	}
	g.Name, g.Sort = req.Name, req.Sort
	if req.RegToken == "reset" {
		g.RegToken = RandHex(16)
	}
	s.store.mu.Unlock()
	s.saveLogged()
	writeJSON(w, ok())
}

func (s *Server) handleGroupDelete(w http.ResponseWriter, r *http.Request) {
	var req idReq
	decode(r, &req)
	s.store.mu.Lock()
	defer func() { s.store.mu.Unlock(); s.saveLogged() }()
	if len(s.store.D.Groups) <= 1 {
		httpErr(w, 400, "至少保留一个分组")
		return
	}
	var keep []*Group
	for _, g := range s.store.D.Groups {
		if g.ID != req.ID {
			keep = append(keep, g)
		}
	}
	s.store.D.Groups = keep
	for _, n := range s.store.D.Nodes {
		if n.GroupID == req.ID {
			n.GroupID = keep[0].ID
		}
	}
	writeJSON(w, ok())
}

func (s *Server) handleServiceSave(w http.ResponseWriter, r *http.Request) {
	var req Service
	decode(r, &req)
	req.Name, req.Target = strings.TrimSpace(req.Name), strings.TrimSpace(req.Target)
	if req.Name == "" || req.Target == "" {
		httpErr(w, 400, "名称和目标不能为空")
		return
	}
	if req.Type != "tcp" {
		req.Type = "http"
		if !strings.HasPrefix(req.Target, "http://") && !strings.HasPrefix(req.Target, "https://") {
			httpErr(w, 400, "HTTP 目标需以 http:// 或 https:// 开头")
			return
		}
	}
	if req.Interval < 10 {
		req.Interval = 60
	}
	if req.Interval > maxSvcIntervalSec {
		req.Interval = maxSvcIntervalSec
	}
	if req.Timeout <= 0 || req.Timeout > 60 {
		req.Timeout = 10
	}
	if len(req.Runners) == 0 {
		req.Runners = []string{"server"}
	}
	s.store.mu.Lock()
	found := false
	for i, sv := range s.store.D.Services {
		if sv.ID == req.ID && req.ID != "" {
			s.store.D.Services[i] = &req
			found = true
		}
	}
	if !found {
		req.ID = uniqueID(func(id string) bool {
			for _, x := range s.store.D.Services {
				if x.ID == id {
					return true
				}
			}
			return false
		})
		s.store.D.Services = append(s.store.D.Services, &req)
	}
	s.store.mu.Unlock()
	s.mu.Lock()
	delete(s.svcNext, req.ID)
	delete(s.svcRes, req.ID)
	s.mu.Unlock()
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, ok())
}

func (s *Server) handleServiceDelete(w http.ResponseWriter, r *http.Request) {
	var req idReq
	decode(r, &req)
	s.store.mu.Lock()
	var keep []*Service
	for _, sv := range s.store.D.Services {
		if sv.ID != req.ID {
			keep = append(keep, sv)
		}
	}
	s.store.D.Services = keep
	s.store.mu.Unlock()
	s.hist.DeletePrefix("s:" + req.ID + ":")
	s.alert.Forget("s:" + req.ID + ":")
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, ok())
}

func (s *Server) handlePingSave(w http.ResponseWriter, r *http.Request) {
	var req PingTask
	decode(r, &req)
	req.Name, req.Host = strings.TrimSpace(req.Name), strings.TrimSpace(req.Host)
	if req.Name == "" || len(req.Sources) == 0 || (req.TargetNode == "" && !hostRe.MatchString(req.Host)) {
		httpErr(w, 400, "请填写名称、来源节点和目标")
		return
	}
	if req.Method != "icmp" {
		req.Method = "tcp"
	}
	if req.Port <= 0 || req.Port > 65535 {
		req.Port = 22
		if req.TargetNode == "" {
			req.Port = 80
		}
	}
	if req.Interval < 5 {
		req.Interval = 30
	}
	if req.Interval > maxPingIntervalSec {
		req.Interval = maxPingIntervalSec
	}
	s.store.mu.Lock()
	found := false
	for i, pt := range s.store.D.PingTasks {
		if pt.ID == req.ID && req.ID != "" {
			s.store.D.PingTasks[i] = &req
			found = true
		}
	}
	if !found {
		req.ID = uniqueID(func(id string) bool {
			for _, x := range s.store.D.PingTasks {
				if x.ID == id {
					return true
				}
			}
			return false
		})
		s.store.D.PingTasks = append(s.store.D.PingTasks, &req)
	}
	s.store.mu.Unlock()
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, ok())
}

func (s *Server) handlePingDelete(w http.ResponseWriter, r *http.Request) {
	var req idReq
	decode(r, &req)
	s.store.mu.Lock()
	var keep []*PingTask
	for _, pt := range s.store.D.PingTasks {
		if pt.ID != req.ID {
			keep = append(keep, pt)
		}
	}
	s.store.D.PingTasks = keep
	s.store.mu.Unlock()
	s.hist.DeletePrefix("p:" + req.ID + ":")
	s.mu.Lock()
	delete(s.pingRes, req.ID)
	s.mu.Unlock()
	s.saveLogged()
	s.pushConfigAll()
	writeJSON(w, ok())
}

// handleAlertTest sends a test message to one channel ({"channel":"id"}), or to
// all enabled channels. The channel may be passed unsaved ({"ch":{...}}).
func (s *Server) handleAlertTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel string
		Ch      *Channel
	}
	decode(r, &req)
	s.store.mu.RLock()
	as := s.store.D.Settings.Alert
	s.store.mu.RUnlock()
	lang := NormLang(as.Lang)
	e := Event{Key: "test", Kind: "test", State: "firing", Title: L(lang, "🔔 测试通知", "🔔 Test notification"), Message: L(lang, "LiteProbe 通知渠道测试成功", "LiteProbe notification channel test succeeded"), Time: time.Now().Unix(), Lang: lang}
	if req.Ch != nil {
		c := *req.Ch
		c.Enabled, c.ID = true, "test"
		as.Channels = []*Channel{&c}
	} else if req.Channel != "" {
		e.Channels = []string{req.Channel}
		for _, c := range as.Channels {
			if c.ID == req.Channel {
				cc := *c
				cc.Enabled = true
				as.Channels = []*Channel{&cc}
				break
			}
		}
	}
	if err := s.notify(as, e); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	writeJSON(w, ok())
}

var traceTargetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-:]{0,252}$`)

func (s *Server) handleTraceStart(w http.ResponseWriter, r *http.Request) {
	var req struct{ Node, Target string }
	decode(r, &req)
	req.Target = strings.TrimSpace(req.Target)
	if !traceTargetRe.MatchString(req.Target) {
		httpErr(w, 400, "目标只能是域名或 IP")
		return
	}
	c := s.conn(req.Node)
	if c == nil {
		httpErr(w, 400, "节点不在线")
		return
	}
	id := RandHex(8)
	s.mu.Lock()
	s.traces[id] = &traceEntry{res: proto.TraceResult{ID: id, Target: req.Target}, node: req.Node, at: time.Now()}
	s.mu.Unlock()
	c.push(proto.TypeTrace, proto.TraceRequest{ID: id, Target: req.Target, MaxHop: 30})
	writeJSON(w, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleTraceGet(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	e := s.traces[r.URL.Query().Get("id")]
	var res proto.TraceResult
	if e != nil {
		res = e.res
		if !res.Done && time.Since(e.at) > 3*time.Minute {
			res.Done, res.Err = true, "超时"
		}
	}
	s.mu.Unlock()
	if e == nil {
		httpErr(w, 404, "不存在")
		return
	}
	writeJSON(w, res)
}
