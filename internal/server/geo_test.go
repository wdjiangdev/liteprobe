package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

var (
	geoMu   sync.Mutex
	geoSeen []string
)

// No test may reach the real geo services: answer from a fixed table.
func TestMain(m *testing.M) {
	geoProviders = []geoProvider{func(ip string) string {
		geoMu.Lock()
		geoSeen = append(geoSeen, ip)
		geoMu.Unlock()
		switch {
		case strings.HasPrefix(ip, "2001:db8"):
			return "jp"
		case strings.HasPrefix(ip, "203.0.113."):
			return "HK"
		}
		return ""
	}}
	os.Exit(m.Run())
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if cond() {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// A data.json rebuilt by hand / reset to defaults (old "geo_lookup": false, nets
// present) must still look up flags, including for IPv6-only nodes; a manual
// country override still wins.
func TestGeoLookupAfterResetIPv6Only(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"settings":{"geo_lookup":false,"nets":[{"key":"ct","name":"电信","host":"a.example","port":80}]},
		"nodes":[{"id":"n1","name":"v6","token":"tok1"},{"id":"n2","name":"ov","token":"tok2","country":"de"}]}`), 0o600)
	s, err := New(Options{DataDir: dir, Version: "0.1.0", Web: fstest.MapFS{}, Install: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if s.store.D.Settings.NoGeo {
		t.Fatal("geo lookup should default to on")
	}
	s.store.mu.Lock()
	s.store.node("n2").Country = "DE"
	s.store.mu.Unlock()
	ts := httptestServer(t, s)
	dialAgent(t, ts, proto.Hello{Token: "tok1", Hostname: "v6", Version: "0.1.0", IPv6: "2001:db8::5"})
	dialAgent(t, ts, proto.Hello{Token: "tok2", Hostname: "ov", Version: "0.1.0", IPv4: "203.0.113.9"})
	waitFor(t, func() bool {
		s.store.mu.RLock()
		defer s.store.mu.RUnlock()
		return s.store.node("n1").Info.Country == "JP" && s.store.node("n2").Info.Country == "HK"
	})
	st := s.publicState(false)
	got := map[string]string{}
	for _, n := range st.Nodes {
		got[n.Name] = n.Country
	}
	if got["v6"] != "JP" || got["ov"] != "DE" {
		t.Fatalf("countries: %v", got)
	}
}

func TestGeoAddrSkipsPrivate(t *testing.T) {
	if a := geoAddr(NodeInfo{IPv4: "10.0.0.1", IPv6: "2001:db8::1"}, "127.0.0.1"); a != "2001:db8::1" {
		t.Fatal(a)
	}
	if a := geoAddr(NodeInfo{}, "192.168.1.2"); a != "" {
		t.Fatal(a)
	}
}

// The public state (and the admin view of /api/state, and /api/v1) must never
// contain the private remark or any IP address.
func TestPublicStateDoesNotLeakPrivateData(t *testing.T) {
	s, ts := newTestServer(t)
	t.Cleanup(func() { time.Sleep(100 * time.Millisecond) }) // let the async save after registration finish before TempDir cleanup
	reg := s.store.D.Groups[0].RegToken
	_, w := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "n", MachineID: "m", Version: "0.1.0", IPv4: "203.0.113.77", IPv6: "2001:db8::77"})
	s.store.mu.Lock()
	n := s.store.node(w.NodeID)
	n.Remark, n.PublicRemark, n.Tags = "SECRET-REMARK-xyz", "公开备注", "长期;500 Mbps<red>"
	s.store.mu.Unlock()

	check := func(name string, raw []byte) {
		for _, bad := range []string{"SECRET-REMARK-xyz", "203.0.113.77", "2001:db8::77", `"remark"`} {
			if strings.Contains(string(raw), bad) {
				t.Fatalf("%s leaks %q: %s", name, bad, raw)
			}
		}
	}
	for _, p := range []string{"/api/state", "/api/v1/nodes", "/api/v1/nodes/" + w.NodeID} {
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		check(p, raw)
		if p == "/api/state" && (!strings.Contains(string(raw), "公开备注") || !strings.Contains(string(raw), `"color":"red"`)) {
			t.Fatalf("public remark/tags missing: %s", raw)
		}
	}
	raw, _ := json.Marshal(s.publicState(true))
	check("admin state", raw)
}

func TestParseTags(t *testing.T) {
	tags := ParseTags("长期；500 Mbps<red>, 免费/月<GREEN>,,x<nocolor>\n")
	want := []TagView{{"长期", ""}, {"500 Mbps", "red"}, {"免费/月", "green"}, {"x<nocolor>", ""}}
	if len(tags) != len(want) {
		t.Fatalf("%+v", tags)
	}
	for i := range want {
		if tags[i] != want[i] {
			t.Fatalf("%d: %+v", i, tags[i])
		}
	}
}

func TestFlagHandler(t *testing.T) {
	_, ts := newTestServer(t)
	for _, cc := range []string{"cn.svg", "US.svg", "zz.svg"} {
		resp, err := http.Get(ts.URL + "/flags/" + cc)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml" || !strings.Contains(string(b), "<path") {
			t.Fatalf("%s: %d %s", cc, resp.StatusCode, b)
		}
	}
	if v, ok := flagSVG("jp"); !ok || len(v) < 50 {
		t.Fatal("jp flag missing")
	}
}

func httptestServer(t *testing.T, s *Server) *httptest.Server {
	ts := httptest.NewServer(s.routes())
	t.Cleanup(ts.Close)
	return ts
}
