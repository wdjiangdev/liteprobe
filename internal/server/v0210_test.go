package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func TestClientIPTrustedProxies(t *testing.T) {
	def, _ := ParseTrustedProxies(DefaultTrustedProxies)
	dock, err := ParseTrustedProxies("127.0.0.1,::1,10.0.0.9")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseTrustedProxies("127.0.0.1,nope"); err == nil {
		t.Fatal("bad entry accepted")
	}
	if l, err := ParseTrustedProxies("10.0.0.0/8, 2001:db8::/32"); err != nil || len(l) != 2 {
		t.Fatal("cidr", l, err)
	}
	cases := []struct {
		remote  string
		hdr     map[string]string
		trusted string
		want    string
	}{
		// untrusted peer: headers are ignored
		{"203.0.113.9:5555", map[string]string{"CF-Connecting-IP": "1.2.3.4"}, "def", "203.0.113.9"},
		{"203.0.113.9:5555", map[string]string{"X-Forwarded-For": "1.2.3.4"}, "def", "203.0.113.9"},
		{"172.17.0.3:5555", map[string]string{"CF-Connecting-IP": "1.2.3.4"}, "dock", "172.17.0.3"}, // other container
		// trusted peer
		{"127.0.0.1:5555", map[string]string{"CF-Connecting-IP": "1.2.3.4"}, "def", "1.2.3.4"},
		{"[::1]:5555", map[string]string{"X-Real-IP": "2001:db8::1"}, "def", "2001:db8::1"},
		{"10.0.0.9:5555", map[string]string{"CF-Connecting-IP": "198.51.100.7"}, "dock", "198.51.100.7"},
		{"127.0.0.1:5555", map[string]string{"CF-Connecting-IP": "not-an-ip", "X-Forwarded-For": "9.9.9.9, 5.6.7.8, 127.0.0.1"}, "def", "5.6.7.8"},
		{"127.0.0.1:5555", map[string]string{"X-Forwarded-For": "9.9.9.9"}, "def", "9.9.9.9"},
		{"127.0.0.1:5555", nil, "def", "127.0.0.1"},
	}
	for i, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.hdr {
			r.Header.Set(k, v)
		}
		tl := def
		if c.trusted == "dock" {
			tl = dock
		}
		if got := clientIPFrom(r, tl); got != c.want {
			t.Errorf("case %d: got %s want %s", i, got, c.want)
		}
	}
}

// A forged X-Forwarded-For from an untrusted peer must not reset the login limit.
func TestLoginLimitNotBypassedByForgedHeader(t *testing.T) {
	s, err := New(Options{DataDir: t.TempDir(), Version: "0.2.10", Web: fstest.MapFS{}, TrustedProxies: "192.0.2.1"}) // loopback is NOT trusted here
	if err != nil {
		t.Fatal(err)
	}
	h, _ := HashPassword("secret-pass")
	s.store.D.Settings.AdminHash = h
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	post := func(pass, xff string) int {
		req, _ := http.NewRequest("POST", ts.URL+"/api/login", strings.NewReader(`{"password":"`+pass+`"}`))
		req.Header.Set("X-Forwarded-For", xff)
		req.Header.Set("CF-Connecting-IP", xff)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	for i := 0; i < 5; i++ {
		post("wrong", "10.0.0."+itoa(i+1))
	}
	if st := post("secret-pass", "10.0.0.99"); st != 429 {
		t.Fatalf("limit bypassed with a forged header: %d", st)
	}
	if e := s.readAudit("login_fail", "", 0, 0); len(e) == 0 || e[0].IP != "127.0.0.1" {
		t.Fatalf("audit should show the real peer: %+v", e)
	}
}

func dialAgentEnv(t *testing.T, ts *httptest.Server, hello proto.Hello) proto.Envelope {
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/agent", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	b, _ := proto.Encode(proto.TypeHello, hello)
	c.WriteMessage(websocket.TextMessage, b)
	return readEnv(t, c)
}

// A registration token + a known machine id must not return a claimed node's
// token; the node's own token still works; pending nodes can still be claimed.
func TestRegTokenNeverReturnsExistingNodeToken(t *testing.T) {
	s, ts := newTestServer(t)
	reg := s.store.D.Settings.RegToken
	_, w := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "a", MachineID: "mid-a", Version: "0.2.10"})
	if w.NodeToken == "" {
		t.Fatal("first registration got no token")
	}
	env := dialAgentEnv(t, ts, proto.Hello{Token: reg, Hostname: "evil", MachineID: "mid-a", Version: "0.2.10"})
	if env.T != proto.TypeError || strings.Contains(string(env.D), w.NodeToken) {
		t.Fatalf("machine id takeover: %s %s", env.T, env.D)
	}
	// group token too
	grp := s.store.D.Groups[0].RegToken
	if env := dialAgentEnv(t, ts, proto.Hello{Token: grp, Hostname: "evil", MachineID: "mid-a", Version: "0.2.10"}); env.T != proto.TypeError {
		t.Fatalf("group token takeover: %s", env.T)
	}
	// the node token reconnects fine
	_, w2 := dialAgent(t, ts, proto.Hello{Token: w.NodeToken, Hostname: "a", MachineID: "mid-a", Version: "0.2.10"})
	if w2.NodeID != w.NodeID || w2.NodeToken != "" {
		t.Fatalf("node token reconnect: %+v", w2)
	}
	// a pending node is NOT claimed by self-reported machine id any more
	// (v0.2.18, audit high-5): the reg token creates a fresh node instead,
	// and the pending node is claimed by --name + one-time claim code.
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "pend1", Name: "P", Token: "tok-pend1", GroupID: "default", Pending: true, ClaimCode: "code-p1", Info: NodeInfo{MachineID: "mid-p"}})
	s.store.mu.Unlock()
	_, w3 := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "p", MachineID: "mid-p", Version: "0.2.18"})
	if w3.NodeID == "pend1" || w3.NodeToken == "tok-pend1" {
		t.Fatalf("pending claimed by machine id: %+v", w3)
	}
	_, w4 := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "p", MachineID: "mid-p2", Name: "P", ClaimCode: "code-p1", Version: "0.2.18"})
	if w4.NodeID != "pend1" || w4.NodeToken != "tok-pend1" {
		t.Fatalf("pending claim by name+code: %+v", w4)
	}
	if n := len(s.store.D.Nodes); n != 3 {
		t.Fatalf("nodes = %d", n)
	}
	if len(w.NodeID) != 16 {
		t.Fatalf("node id should be 64-bit hex: %q", w.NodeID)
	}
}

// Concurrent wrong logins: the check and the count are one step, so no more
// than loginMaxFails requests ever reach bcrypt; audit entries are merged.
func TestLoginLimitAtomicAndAuditMerged(t *testing.T) {
	s, ts := newTestServer(t)
	var wg sync.WaitGroup
	codes := make(chan int, 30)
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := http.Post(ts.URL+"/api/login", "application/json", strings.NewReader(`{"password":"nope"}`))
			if err == nil {
				codes <- r.StatusCode
				r.Body.Close()
			}
		}()
	}
	wg.Wait()
	close(codes)
	n401 := 0
	for c := range codes {
		if c == 401 {
			n401++
		} else if c != 429 {
			t.Fatalf("unexpected status %d", c)
		}
	}
	if n401 > loginMaxFails || n401 == 0 {
		t.Fatalf("%d requests reached the password check", n401)
	}
	if e := s.readAudit("login_fail", "", 0, 0); len(e) != 1 {
		t.Fatalf("want 1 merged audit entry, got %d", len(e))
	}
	s.loginHousekeeping(time.Now().Add(loginWindow + time.Minute))
	e := s.readAudit("login_fail", "", 0, 0)
	if len(e) != 2 || !strings.Contains(e[0].Detail, "29") {
		t.Fatalf("summary entry: %+v", e)
	}
	// records expire and are dropped
	s.loginHousekeeping(time.Now().Add(3 * loginWindow))
	s.login.mu.Lock()
	left := len(s.login.ips)
	s.login.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d stale login records kept", left)
	}
}

func TestLoginLimiterCap(t *testing.T) {
	l := newLoginLimiter()
	now := time.Now()
	for i := 0; i < loginMaxIPs; i++ {
		ip := "10.0." + itoa(i/256) + "." + itoa(i%256)
		l.reserve(ip, now)
		l.release(ip, true, now)
	}
	if l.reserve("192.0.2.1", now) {
		t.Fatal("table over the cap accepted a new IP (should refuse while full of live records)")
	}
	if !l.reserve("192.0.2.1", now.Add(loginWindow+time.Second)) || len(l.ips) > loginMaxIPs {
		t.Fatalf("expired records not reclaimed: %d", len(l.ips))
	}
	// global hourly audit cap
	l2 := newLoginLimiter()
	w := 0
	for i := 0; i < loginAuditPerHr+20; i++ {
		if ok, _ := l2.auditFail("10.1.0."+itoa(i), now); ok {
			w++
		}
	}
	if w != loginAuditPerHr {
		t.Fatalf("hourly cap: wrote %d", w)
	}
	if out := l2.cleanup(now.Add(time.Hour + time.Second)); len(out) == 0 || out[len(out)-1].n != 20 {
		t.Fatalf("overflow summary: %+v", out)
	}
}

func TestPasswordLengthLimit(t *testing.T) {
	if _, err := HashPassword(strings.Repeat("a", 73)); err == nil {
		t.Fatal("73-byte password hashed")
	}
	if h, err := HashPassword(strings.Repeat("a", 72)); err != nil || h == "" {
		t.Fatal("72-byte password refused", err)
	}
	s, ts := newTestServer(t)
	adm, st, _ := login(t, ts, "x", "secret-pass", "")
	if st != 200 {
		t.Fatal("login")
	}
	before := s.store.D.Settings.AdminHash
	st, m := adm.do("POST", "/api/admin/password", map[string]string{"old": "secret-pass", "new": strings.Repeat("密", 25)})
	if st != 400 || m["code"] != "password_too_long" {
		t.Fatalf("long password: %d %v", st, m)
	}
	if s.store.D.Settings.AdminHash != before || before == "" {
		t.Fatal("hash changed or empty")
	}
}

const hostileData = `{"settings":{"admin_hash":"x","reg_token":"dup","alert":{"rules":{"cpu":null,"bogus":null},"channels":[null,{"id":"","type":"webhook"},{"id":"","type":"webhook"}]},
 "shares":[null,{"token":""}],"nets":[{"key":"ct","host":""},{"key":"cu","name":"联通","host":"example.com","port":80}]},
 "groups":[null,{"id":"g","name":"A","reg_token":"dup"},{"id":"g","name":"B"}],
 "nodes":[null,{"id":"n1","name":"one","token":"t"},{"id":"n1","name":"two","token":"t","currency":"<img src=x onerror=alert(1)>","cycle":"<b>","expire":"soon","country":"<x>"},{"name":"","token":""}],
 "services":[null,{"id":"s"},{"id":"s"}],"ping_tasks":[null,{}],"sessions":[null,{"id":"short"}]}`

func TestSanitizeHostileData(t *testing.T) {
	var d Data
	if err := json.Unmarshal([]byte(hostileData), &d); err != nil {
		t.Fatal(err)
	}
	fixes := d.Sanitize()
	if len(fixes) == 0 {
		t.Fatal("no fixes reported")
	}
	if len(d.Groups) != 2 || d.Groups[0].ID == d.Groups[1].ID || d.Groups[0].RegToken == "dup" {
		t.Fatalf("groups: %+v %+v", d.Groups[0], d.Groups[1])
	}
	if len(d.Nodes) != 3 {
		t.Fatalf("nodes: %d", len(d.Nodes))
	}
	ids, toks := map[string]bool{}, map[string]bool{}
	for _, n := range d.Nodes {
		if n.ID == "" || ids[n.ID] || n.Token == "" || toks[n.Token] || n.Name == "" {
			t.Fatalf("node not repaired: %+v", n)
		}
		ids[n.ID], toks[n.Token] = true, true
	}
	two := d.Nodes[1]
	if two.Currency != "" || two.Cycle != "" || two.Expire != "" || two.Country != "" {
		t.Fatalf("free text kept: %+v", two)
	}
	if len(d.Services) != 2 || d.Services[0].ID == d.Services[1].ID || len(d.PingTasks) != 1 || d.PingTasks[0].ID == "" || len(d.Sessions) != 0 || len(d.Settings.Shares) != 0 {
		t.Fatal("services/pings/sessions/shares")
	}
	if len(d.Settings.Alert.Channels) != 2 || d.Settings.Alert.Channels[0].ID == d.Settings.Alert.Channels[1].ID || d.Settings.Alert.Rules["cpu"] != nil {
		t.Fatal("alert")
	}
	if _, ok := d.Settings.Alert.Rules["cpu"]; ok {
		t.Fatal("null rule kept")
	}
	if len(d.Settings.Nets) != 1 {
		t.Fatalf("nets: %+v", d.Settings.Nets)
	}
}

// Hostile data on disk and in a backup must load without panicking.
func TestHostileDataLoadsAndImports(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "data.json"), []byte(hostileData), 0600)
	s, err := New(Options{DataDir: dir, Version: "0.2.10", Web: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	for _, p := range []string{"/api/state", "/api/v1/nodes"} {
		r, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	}
	s.evalAlerts(time.Now())
	s.pushConfigAll()

	// import the same data as a backup through the API
	_, ts2 := newTestServer(t)
	adm, _, _ := login(t, ts2, "x", "secret-pass", "")
	var buf bytes.Buffer
	if err := WriteBackup(&buf, "0.2.10", []byte(hostileData), nil); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", ts2.URL+"/api/admin/restore", &buf)
	req.Header.Set("X-LP", "1")
	for _, c := range adm.ck {
		req.AddCookie(c)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("restore status %d", r.StatusCode)
	}
	if st, _ := adm.do("GET", "/api/admin/data", nil); st != 200 {
		t.Fatalf("admin data after restore: %d", st)
	}
}

func TestLocalPathRedirect(t *testing.T) {
	for in, want := range map[string]string{
		"/node":            "/node?id=1",
		"//evil.example/x": "/evil.example/x?id=1",
		"/\\evil.example":  "/evil.example?id=1",
		"\\\\evil.example": "/evil.example?id=1",
		"":                 "/?id=1",
	} {
		if got := localPath(in, "id=1"); got != want {
			t.Errorf("localPath(%q) = %q want %q", in, got, want)
		}
	}
	// share links redirect to a same-site path only
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Settings.Private = true
	s.store.D.Settings.Shares = []*Share{{Token: "sharetok", Name: "x"}}
	s.store.mu.Unlock()
	req, _ := http.NewRequest("GET", ts.URL+"/?share=sharetok&a=1", nil)
	r, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if loc := r.Header.Get("Location"); r.StatusCode != 302 || loc != "/?a=1" {
		t.Fatalf("share redirect: %d %q", r.StatusCode, loc)
	}
}

func TestNodeSaveWhitelistsPublicText(t *testing.T) {
	s, ts := newTestServer(t)
	adm, _, _ := login(t, ts, "x", "secret-pass", "")
	st, m := adm.do("POST", "/api/admin/node", map[string]any{"name": "x", "currency": `"><img src=x onerror=alert(1)>`, "cycle": "<script>", "expire": "<b>2026</b>", "country": "<svg>", "price": 3})
	if st != 200 {
		t.Fatalf("save: %d %v", st, m)
	}
	n := s.store.node(m["id"].(string))
	if n.Currency != "" || n.Cycle != "" || n.Expire != "" || n.Country != "" {
		t.Fatalf("free text stored: %+v", n)
	}
	adm.do("POST", "/api/admin/node", map[string]any{"id": n.ID, "name": "x", "currency": "usd", "cycle": "月付", "expire": "2027-01-02", "country": "hk"})
	if n.Currency != "USD" || n.Cycle != "月" || n.Expire != "2027-01-02" || n.Country != "HK" {
		t.Fatalf("valid values: %+v", n)
	}
	_, pub := (&client{t: t, ts: ts}).do("GET", "/api/state", nil)
	b, _ := json.Marshal(pub)
	if strings.Contains(string(b), "<img") || strings.Contains(string(b), "<script") {
		t.Fatal("markup in public state")
	}
}

// Changing the timezone while pages are served must not race (go test -race).
func TestTimezoneChangeNoRace(t *testing.T) {
	s, ts := newTestServer(t)
	adm, _, _ := login(t, ts, "x", "secret-pass", "")
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			tz := "Asia/Shanghai"
			if i%2 == 0 {
				tz = "UTC"
			}
			adm.do("POST", "/api/admin/settings", map[string]any{"timezone": tz})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			s.publicState(false)
			s.daysLeft("2030-01-01", time.Now())
			s.maybeAutoBackup(time.Now())
		}
	}()
	wg.Wait()
}

// 不测三网: no carrier targets are sent to the agent, the public state carries
// no carrier values, and the node is left out of the dashboard line lists.
func TestNoNetsNode(t *testing.T) {
	s, ts := newTestServer(t)
	reg := s.store.D.Groups[0].RegToken
	c, w := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "warp", MachineID: "m-warp", Version: "0.2.10"})
	var cfg proto.AgentConfig
	for i := 0; i < 5; i++ {
		if env := readEnv(t, c); env.T == proto.TypeConfig {
			json.Unmarshal(env.D, &cfg)
			break
		}
	}
	if len(cfg.Nets) == 0 {
		t.Fatal("default config should carry carrier targets")
	}
	rep := &proto.Report{CPU: 1, Nets: []proto.NetStat{{Key: "ct", Ms: 30, Avg: 30}, {Key: "cu", Ms: 40, Avg: 40}}}
	s.onReport(w.NodeID, rep)
	if d := s.dashBest(t, ts); d == 0 {
		t.Fatal("node should be in the best lines before the switch")
	}
	adm, _, _ := login(t, ts, "x", "secret-pass", "")
	if st, _ := adm.do("POST", "/api/admin/nodes/batch", map[string]any{"ids": []string{w.NodeID}, "op": "nonets_on"}); st != 200 {
		t.Fatal("batch nonets_on")
	}
	// live push: the next config has no carrier targets
	got := false // earlier configs (registration push) may still be queued
	for i := 0; i < 6 && !got; i++ {
		if env := readEnv(t, c); env.T == proto.TypeConfig {
			var c2 proto.AgentConfig
			json.Unmarshal(env.D, &c2)
			got = len(c2.Nets) == 0
		}
	}
	if !got {
		t.Fatal("no config without carrier targets pushed")
	}
	if cfg := s.agentConfig(w.NodeID); len(cfg.Nets) != 0 {
		t.Fatal("agentConfig still has carrier targets")
	}
	s.onReport(w.NodeID, &proto.Report{CPU: 1, Nets: []proto.NetStat{{Key: "ct", Ms: 30, Avg: 30}}})
	for _, v := range s.publicState(false).Nodes {
		if v.ID == w.NodeID && (!v.NoNets || len(v.Nets) != 0) {
			t.Fatalf("public view: %+v", v)
		}
	}
	if d := s.dashBest(t, ts); d != 0 {
		t.Fatalf("node still in best lines: %d", d)
	}
	// the node edit form switch round-trips and other fields stay
	s.store.mu.Lock()
	n := s.store.node(w.NodeID)
	n.Price, n.Currency = 5, "USD"
	s.store.mu.Unlock()
	if st, _ := adm.do("POST", "/api/admin/nodes/batch", map[string]any{"ids": []string{w.NodeID}, "op": "nonets_off"}); st != 200 || n.NoNets || n.Price != 5 {
		t.Fatal("batch nonets_off")
	}
	adm.do("POST", "/api/admin/node", map[string]any{"id": w.NodeID, "name": n.Name, "no_nets": true, "price": 5, "currency": "USD"})
	if !n.NoNets {
		t.Fatal("node save no_nets")
	}
}

// dashBest counts entries of the dashboard best/worst lists.
func (s *Server) dashBest(t *testing.T, ts *httptest.Server) int {
	adm, _, _ := login(t, ts, "x", "secret-pass", "")
	_, m := adm.do("GET", "/api/admin/dashboard", nil)
	n := 0
	if best, ok := m["best"].([]any); ok {
		for _, b := range best {
			if l, ok := b.(map[string]any)["nodes"].([]any); ok {
				n += len(l)
			}
		}
	}
	if nets, ok := m["nets"].([]any); ok {
		n += len(nets)
	}
	return n
}
