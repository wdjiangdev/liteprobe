package server

import (
	"encoding/json"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wdjiangdev/liteprobe/internal/history"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func (s *Server) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /ws/agent", s.handleAgentWS)
	m.HandleFunc("GET /install.sh", s.handleInstallScript)
	m.HandleFunc("GET /download/{file}", s.handleDownload)
	m.HandleFunc("GET /flags/{file}", s.handleFlag)

	m.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.publicState(s.isAdmin(r))) })
	m.HandleFunc("GET /api/history", s.handleNodeHistory)
	m.HandleFunc("GET /api/svc_history", s.handleSvcHistory)
	m.HandleFunc("GET /api/ping_history", s.handlePingHistory)
	m.HandleFunc("POST /api/login", s.handleLogin)
	m.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
		writeJSON(w, ok())
	})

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
	a("POST /api/admin/komari/preview", s.handleKomariPreview)
	a("POST /api/admin/komari/import", s.handleKomariImport)

	sub, _ := fs.Sub(s.opt.Web, "web")
	files := http.FileServer(http.FS(sub))
	ver := s.opt.Version
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { serveFile(w, r, sub, "index.html", ver) })
	m.HandleFunc("GET /index.html", func(w http.ResponseWriter, r *http.Request) { serveFile(w, r, sub, "index.html", ver) })
	m.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) { serveFile(w, r, sub, "admin.html", ver) })
	m.HandleFunc("GET /node", func(w http.ResponseWriter, r *http.Request) { serveFile(w, r, sub, "node.html", ver) })
	m.Handle("GET /", staticCache(files))
	return secHeaders(m)
}

var assetRef = regexp.MustCompile(`((?:src|href)="/[A-Za-z0-9_\-]+\.(?:css|js))"`)

// serveFile serves an HTML page with versioned asset URLs (/app.css?v=X), so a
// new release never pairs fresh HTML with stale CSS/JS from a browser or CDN cache.
func serveFile(w http.ResponseWriter, r *http.Request, f fs.FS, name, ver string) {
	b, err := fs.ReadFile(f, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	v := url.QueryEscape(ver)
	b = assetRef.ReplaceAll(b, []byte(`$1?v=`+v+`"`))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}

// staticCache: versioned assets may be cached long; everything else must revalidate.
func staticCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("v") != "":
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case strings.HasPrefix(r.URL.Path, "/download/") || r.URL.Path == "/install.sh":
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		h.ServeHTTP(w, r)
	})
}

func secHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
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
	json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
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
		h(w, r)
	}
}

func (s *Server) v1(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.store.mu.RLock()
		tok := s.store.D.Settings.APIToken
		s.store.mu.RUnlock()
		w.Header().Set("Access-Control-Allow-Origin", "*")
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
	Pending      bool          `json:"pending,omitempty"` // admin only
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

func (s *Server) publicState(admin bool) State {
	now := time.Now()
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	st := State{Title: s.store.D.Settings.SiteTitle, Version: s.opt.Version, Admin: admin, Now: now.Unix()}
	groups := append([]*Group(nil), s.store.D.Groups...)
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Sort < groups[j].Sort })
	for _, g := range groups {
		st.Groups = append(st.Groups, GroupView{g.ID, g.Name})
	}
	nodes := append([]*Node(nil), s.store.D.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Sort < nodes[j].Sort })
	names := map[string]string{}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range nodes {
		names[n.ID] = n.Name
		if (n.Hidden || n.Pending) && !admin {
			continue
		}
		v := NodeView{ID: n.ID, Name: n.Name, Group: n.GroupID, Hidden: n.Hidden, Country: firstNonEmpty(n.Country, n.Info.Country),
			OS: n.Info.OS, Arch: n.Info.Arch, Kernel: n.Info.Kernel, Virt: n.Info.Virt, CPUModel: n.Info.CPUModel, CPUCores: n.Info.CPUCores,
			IPv4: n.Info.IPv4 != "", IPv6: n.Info.IPv6 != "", Version: n.Info.Version, LastSeen: n.Info.LastSeen,
			TrafficUsed: n.Traffic.Used(n.Mode), TrafficIn: n.Traffic.In, TrafficOut: n.Traffic.Out,
			TrafficQuota: uint64(n.QuotaGB * (1 << 30)), TrafficMode: firstNonEmpty(n.Mode, "sum"),
			TrafficReset: NextReset(now.In(s.loc), n.ResetDay).Unix(),
			Expire:       n.Expire, Price: n.Price, Currency: n.Currency, Cycle: n.Cycle, Labels: n.Labels,
			Tags: ParseTags(n.Tags), PublicRemark: n.PublicRemark, Pending: n.Pending && admin}
		if d := s.daysLeft(n.Expire, now); d != -9999 {
			v.DaysLeft = &d
			if rv, ok := RemainValue(n.Price, n.Cycle, d); ok {
				v.RemainValue = &rv
			}
		}
		rt := s.rt[n.ID]
		for _, t := range s.store.netsFor(n) {
			nv := NetView{Key: t.Key, Name: t.Name, Ms: -1, Avg: -1}
			if rt != nil && rt.rep != nil && rt.conn != nil {
				for _, ns := range rt.rep.Nets {
					if ns.Key == t.Key {
						nv.Ms, nv.Avg, nv.Loss = ns.Ms, ns.Avg, ns.Loss
					}
				}
				if rr := rt.recent[t.Key]; rr != nil {
					nv.Spark = rr.list()
				}
			}
			v.Nets = append(v.Nets, nv)
		}
		if rt != nil && rt.conn != nil {
			v.Online = true
			v.Report = rt.rep
		}
		st.Nodes = append(st.Nodes, v)
	}
	for _, sv := range s.store.D.Services {
		if !sv.Public && !admin {
			continue
		}
		vw := SvcView{ID: sv.ID, Name: sv.Name, Type: sv.Type, Status: "unknown"}
		if admin {
			vw.Target = sv.Target
		}
		up, down := 0, 0
		var cert int64
		for runner, r := range s.svcRes[sv.ID] {
			if !contains(sv.Runners, runner) {
				continue
			}
			rn := "服务端"
			if runner != "server" {
				rn = names[runner]
			}
			vw.Runners = append(vw.Runners, SvcRunnerView{Runner: rn, OK: r.OK, Ms: r.Ms, Code: r.Code, Err: r.Err, At: r.At})
			if r.OK {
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
	for _, pt := range s.store.D.PingTasks {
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
			if r := s.pingRes[pt.ID][src]; r != nil {
				res["ms"], res["loss"], res["ok"], res["at"] = r.Ms, r.Loss, r.OK, r.At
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
	if to-from > history.FineStep*history.FineSlots {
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

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.loginAllowed(ip, false) {
		httpErr(w, 429, "尝试次数过多，请 10 分钟后再试")
		return
	}
	var req struct{ Password string }
	decode(r, &req)
	s.store.mu.RLock()
	hash := s.store.D.Settings.AdminHash
	s.store.mu.RUnlock()
	if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		s.loginAllowed(ip, true)
		time.Sleep(500 * time.Millisecond)
		httpErr(w, 401, "密码错误")
		return
	}
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.newSession(), Path: "/", HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode, MaxAge: 7 * 86400})
	writeJSON(w, ok())
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct{ Old, New string }
	decode(r, &req)
	s.store.mu.RLock()
	hash := s.store.D.Settings.AdminHash
	s.store.mu.RUnlock()
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Old)) != nil {
		httpErr(w, 400, "原密码错误")
		return
	}
	if len(req.New) < 8 {
		httpErr(w, 400, "新密码至少 8 位")
		return
	}
	h, _ := HashPassword(req.New)
	s.store.mu.Lock()
	s.store.D.Settings.AdminHash = h
	s.store.mu.Unlock()
	s.store.Save()
	writeJSON(w, ok())
}

// ---------- admin data ----------

func baseURL(r *http.Request, configured string) string {
	if configured != "" {
		return strings.TrimRight(configured, "/")
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) handleAdminData(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	d := s.store.D
	b, _ := json.Marshal(d)
	base := baseURL(r, d.Settings.BaseURL)
	s.store.mu.RUnlock()
	var out map[string]any
	json.Unmarshal(b, &out)
	if st, ok := out["settings"].(map[string]any); ok {
		delete(st, "admin_hash")
		delete(st, "session_secret")
		st["geo_lookup"] = !d.Settings.NoGeo
	}
	online := map[string]bool{}
	s.mu.Lock()
	for id, rt := range s.rt {
		online[id] = rt.conn != nil
	}
	s.mu.Unlock()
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
	for k, v := range req {
		switch k {
		case "site_title":
			json.Unmarshal(v, &st.SiteTitle)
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
		case "geo_lookup":
			var on bool
			json.Unmarshal(v, &on)
			st.NoGeo = !on
		case "alert":
			json.Unmarshal(v, &st.Alert)
		case "reg_token":
			var t string
			if json.Unmarshal(v, &t) == nil && t == "reset" {
				st.RegToken = RandHex(16)
			}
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
	s.store.mu.Unlock()
	s.setLoc()
	s.store.Save()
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
		n = &Node{ID: NewID(), Token: RandHex(16), ResetDay: 1, Mode: "sum", Sort: len(s.store.D.Nodes)}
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
	n.ResetDay, n.QuotaGB, n.Expire, n.Price, n.Currency, n.Cycle, n.Labels = req.ResetDay, req.QuotaGB, req.Expire, req.Price, req.Currency, NormCycle(req.Cycle), req.Labels
	n.Tags, n.PublicRemark, n.Remark = clip(req.Tags, 300), clip(req.PublicRemark, 300), clip(req.Remark, 2000)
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
	if n.Mute {
		s.alert.Forget("n:" + n.ID + ":")
	}
	id := n.ID
	s.store.mu.Unlock()
	s.store.Save()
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
	s.store.mu.Unlock()
	if c := s.conn(req.ID); c != nil {
		c.ws.Close()
	}
	s.mu.Lock()
	delete(s.rt, req.ID)
	s.mu.Unlock()
	s.hist.DeletePrefix("n:" + req.ID + ":")
	s.alert.Forget("n:" + req.ID + ":")
	s.store.Save()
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
		g = &Group{ID: NewID(), RegToken: RandHex(16), Sort: len(s.store.D.Groups)}
		s.store.D.Groups = append(s.store.D.Groups, g)
	}
	g.Name, g.Sort = req.Name, req.Sort
	if req.RegToken == "reset" {
		g.RegToken = RandHex(16)
	}
	s.store.mu.Unlock()
	s.store.Save()
	writeJSON(w, ok())
}

func (s *Server) handleGroupDelete(w http.ResponseWriter, r *http.Request) {
	var req idReq
	decode(r, &req)
	s.store.mu.Lock()
	defer func() { s.store.mu.Unlock(); s.store.Save() }()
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
		req.ID = NewID()
		s.store.D.Services = append(s.store.D.Services, &req)
	}
	s.store.mu.Unlock()
	s.mu.Lock()
	delete(s.svcNext, req.ID)
	delete(s.svcRes, req.ID)
	s.mu.Unlock()
	s.store.Save()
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
	s.store.Save()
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
	s.store.mu.Lock()
	found := false
	for i, pt := range s.store.D.PingTasks {
		if pt.ID == req.ID && req.ID != "" {
			s.store.D.PingTasks[i] = &req
			found = true
		}
	}
	if !found {
		req.ID = NewID()
		s.store.D.PingTasks = append(s.store.D.PingTasks, &req)
	}
	s.store.mu.Unlock()
	s.store.Save()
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
	s.store.Save()
	s.pushConfigAll()
	writeJSON(w, ok())
}

func (s *Server) handleAlertTest(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	as := s.store.D.Settings.Alert
	title := s.store.D.Settings.SiteTitle
	s.store.mu.RUnlock()
	e := Event{Key: "test", Kind: "test", State: "firing", Title: "🔔 测试通知", Message: title + " 告警通道测试成功", Time: time.Now().Unix()}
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
