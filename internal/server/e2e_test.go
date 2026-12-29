package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	s, err := New(Options{DataDir: t.TempDir(), Version: "0.1.0",
		Web: fstest.MapFS{"web/index.html": {Data: []byte("<html>ok</html>")}}, Install: []byte("v=__LP_DEFAULT_VERSION__")})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := HashPassword("secret-pass")
	s.store.D.Settings.AdminHash = h
	ts := httptest.NewServer(s.routes())
	t.Cleanup(ts.Close)
	return s, ts
}

func dialAgent(t *testing.T, ts *httptest.Server, hello proto.Hello) (*websocket.Conn, proto.Welcome) {
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/agent", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	b, _ := proto.Encode(proto.TypeHello, hello)
	c.WriteMessage(websocket.TextMessage, b)
	var w proto.Welcome
	env := readEnv(t, c)
	if env.T != proto.TypeWelcome {
		t.Fatalf("want welcome, got %s %s", env.T, env.D)
	}
	json.Unmarshal(env.D, &w)
	return c, w
}

func readEnv(t *testing.T, c *websocket.Conn) proto.Envelope {
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := c.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var env proto.Envelope
	json.Unmarshal(msg, &env)
	return env
}

func TestAgentRegisterReportAndLiveConfig(t *testing.T) {
	s, ts := newTestServer(t)
	reg := s.store.D.Groups[0].RegToken

	c, w := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "hk-1", MachineID: "m1", Version: "0.1.0", Arch: "amd64", IPv4: "203.0.113.5"})
	if w.NodeToken == "" || w.Name != "hk-1" {
		t.Fatalf("registration failed: %+v", w)
	}
	cfg := readEnv(t, c)
	if cfg.T != proto.TypeConfig || !strings.Contains(string(cfg.D), "zstaticcdn") {
		t.Fatalf("expected default config, got %s", cfg.D)
	}
	rep := proto.Report{CPU: 12, MemTotal: 1000, MemUsed: 500, NetInTotal: 100, NetOutTotal: 50,
		Nets: []proto.NetStat{{Key: "ct", Ms: 30, Avg: 31, Loss: 1, Seq: 1}, {Key: "cu", Ms: 40, Avg: 41, Seq: 1}, {Key: "cm", Ms: 50, Avg: 51, Seq: 1}}}
	b, _ := proto.Encode(proto.TypeReport, rep)
	c.WriteMessage(websocket.TextMessage, b)
	time.Sleep(200 * time.Millisecond)

	resp, _ := http.Get(ts.URL + "/api/state")
	var st State
	json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()
	if len(st.Nodes) != 1 || !st.Nodes[0].Online || st.Nodes[0].Nets[0].Avg != 31 || len(st.Nodes[0].Nets[0].Spark) != 1 {
		t.Fatalf("state: %+v", st.Nodes)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), "203.0.113.5") {
		t.Fatal("public state leaks IP")
	}

	// re-registering with the same machine id is refused (no token hand-out, no duplicate)
	if env := dialAgentEnv(t, ts, proto.Hello{Token: reg, Hostname: "hk-1", MachineID: "m1", Version: "0.1.0"}); env.T != proto.TypeError || len(s.store.D.Nodes) != 1 {
		t.Fatalf("re-register: %s, %d nodes", env.T, len(s.store.D.Nodes))
	}
	c.Close()

	// admin changes targets -> pushed live
	c3, _ := dialAgent(t, ts, proto.Hello{Token: w.NodeToken, Version: "0.1.0"})
	readEnv(t, c3) // initial config
	cl := &http.Client{}
	req, _ := http.NewRequest("POST", ts.URL+"/api/login", strings.NewReader(`{"password":"secret-pass"}`))
	lr, err := cl.Do(req)
	if err != nil || lr.StatusCode != 200 {
		t.Fatalf("login: %v %v", err, lr.Status)
	}
	cookie := lr.Cookies()[0]
	req, _ = http.NewRequest("POST", ts.URL+"/api/admin/settings", strings.NewReader(`{"nets":[{"key":"ct","name":"电信","host":"ct.example.net","port":443,"method":"tcp","interval":5}]}`))
	req.AddCookie(cookie)
	req.Header.Set("X-LP", "1")
	if r, err := cl.Do(req); err != nil || r.StatusCode != 200 {
		t.Fatalf("settings: %v", err)
	}
	env := readEnv(t, c3)
	if env.T != proto.TypeConfig || !strings.Contains(string(env.D), "ct.example.net") {
		t.Fatalf("live config not pushed: %s %s", env.T, env.D)
	}
	// CSRF header required
	req, _ = http.NewRequest("POST", ts.URL+"/api/admin/settings", strings.NewReader(`{}`))
	req.AddCookie(cookie)
	if r, _ := cl.Do(req); r.StatusCode != 403 {
		t.Fatalf("csrf guard missing: %d", r.StatusCode)
	}
	// bad token rejected
	cb, _, _ := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/agent", nil)
	bb, _ := proto.Encode(proto.TypeHello, proto.Hello{Token: "nope"})
	cb.WriteMessage(websocket.TextMessage, bb)
	if e := readEnv(t, cb); e.T != proto.TypeError {
		t.Fatalf("bad token accepted: %s", e.T)
	}
}

func TestVersionLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"0.1.0", "0.2.0", true}, {"v0.2.0", "0.1.9", false}, {"0.1.0", "0.1.0", false}, {"dev", "0.2.0", false}, {"0.1", "0.1.1", true}}
	for _, c := range cases {
		if VersionLess(c.a, c.b) != c.want {
			t.Errorf("VersionLess(%s,%s) != %v", c.a, c.b, c.want)
		}
	}
}
