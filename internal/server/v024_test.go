package server

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func TestSanitizeClampsNumericConfig(t *testing.T) {
	d := Data{
		Settings: Settings{
			ReportInterval: math.MaxInt32,
			AutoBackupKeep: math.MaxInt32,
			Nets:           []NetTarget{{Key: "ct", Host: "h", Port: 99999, Interval: math.MaxInt32}},
			Alert: AlertSettings{
				CooldownMin: math.MaxInt32,
				Rules: map[string]*AlertRule{
					"offline": {Enabled: true, Threshold: 1e18, Minutes: math.MaxInt32},
					"cpu":     {Enabled: true, Threshold: math.NaN(), Minutes: -5},
				},
			},
		},
		Nodes:     []*Node{{ID: "n1", Name: "n", Token: "tok1", OfflineGrace: math.MaxInt32, QuotaGB: math.Inf(1), Price: math.NaN()}},
		Services:  []*Service{{ID: "s1", Interval: math.MaxInt32, Timeout: math.MaxInt32}},
		PingTasks: []*PingTask{{ID: "p1", Interval: math.MaxInt32, Port: -1}},
	}
	d.Sanitize()
	if d.Settings.ReportInterval != maxReportIntervalSec {
		t.Fatalf("report interval %d", d.Settings.ReportInterval)
	}
	if d.Settings.AutoBackupKeep != 365 {
		t.Fatalf("backup keep %d", d.Settings.AutoBackupKeep)
	}
	if n := d.Settings.Nets[0]; n.Interval != maxNetIntervalSec || n.Port != 80 {
		t.Fatalf("net %+v", n)
	}
	if d.Settings.Alert.CooldownMin != maxAlertMinutes {
		t.Fatalf("cooldown %d", d.Settings.Alert.CooldownMin)
	}
	if r := d.Settings.Alert.Rules["offline"]; r.Threshold != 1e6 || r.Minutes != maxAlertMinutes {
		t.Fatalf("offline rule %+v", r)
	}
	if r := d.Settings.Alert.Rules["cpu"]; r.Threshold != 0 || r.Minutes != 0 {
		t.Fatalf("cpu rule %+v", r)
	}
	if n := d.Nodes[0]; n.OfflineGrace != maxOfflineGraceSec || n.QuotaGB != 0 || n.Price != 0 {
		t.Fatalf("node %+v", n)
	}
	if sv := d.Services[0]; sv.Interval != maxSvcIntervalSec || sv.Timeout != 10 {
		t.Fatalf("service %+v", sv)
	}
	if pt := d.PingTasks[0]; pt.Interval != maxPingIntervalSec || pt.Port != 80 {
		t.Fatalf("ping %+v", pt)
	}
	// duration helpers must not overflow on hostile intervals
	if dashTaskWindow(math.MaxInt32) > time.Hour {
		t.Fatal("dashTaskWindow overflowed")
	}
}

func TestStoreSaveSkipsUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	st, err := LoadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(); err != nil { // unchanged: no disk write
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); !fi.ModTime().Equal(old) {
		t.Fatalf("unchanged save rewrote file: mtime %v", fi.ModTime())
	}
	st.mu.Lock()
	st.D.Settings.SiteTitle = "changed"
	st.mu.Unlock()
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.ModTime().Equal(old) {
		t.Fatal("changed save did not write")
	}
	// after invalidate (backup restore), even identical content is rewritten
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	st.invalidateSaved()
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.ModTime().Equal(old) {
		t.Fatal("invalidateSaved did not force a write")
	}
}

func TestPushConfigCoalescesLatest(t *testing.T) {
	c := &agentConn{send: make(chan []byte, 1), nodeID: "n1", closed: make(chan struct{}), cfgWake: make(chan struct{}, 1)}
	c.send <- []byte("filler") // queue full: config must still not be lost
	c.push(proto.TypeConfig, proto.AgentConfig{ReportInterval: 2})
	c.push(proto.TypeConfig, proto.AgentConfig{ReportInterval: 7})
	b := c.takePendingCfg()
	if b == nil {
		t.Fatal("no pending config")
	}
	var env proto.Envelope
	if err := json.Unmarshal(b, &env); err != nil || env.T != proto.TypeConfig {
		t.Fatalf("envelope %+v err %v", env, err)
	}
	var cfg proto.AgentConfig
	if err := json.Unmarshal(env.D, &cfg); err != nil || cfg.ReportInterval != 7 {
		t.Fatalf("want latest config (7), got %+v err %v", cfg, err)
	}
	if c.takePendingCfg() != nil {
		t.Fatal("pending config not cleared")
	}
	select {
	case <-c.cfgWake:
	default:
		t.Fatal("writer was not signalled")
	}
	// non-config push on a full queue drops (logged) instead of blocking
	c.push(proto.TypePong, nil)
}

func TestAuditBackupExportAndDownload(t *testing.T) {
	s, _ := newTestServer(t)
	ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }
	for _, path := range []string{"/api/admin/backup?history=0", "/api/admin/backups/liteprobe-backup-20261229-1200.tar.gz"} {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "203.0.113.9:1234"
		s.auditWrite(ok)(httptest.NewRecorder(), req)
	}
	// a plain admin GET is not audited
	req := httptest.NewRequest("GET", "/api/admin/backups", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	s.auditWrite(ok)(httptest.NewRecorder(), req)

	entries := s.readAudit("backup", "", 0, 10)
	if len(entries) != 2 {
		t.Fatalf("want 2 backup audit entries, got %+v", entries)
	}
	actions := map[string]string{}
	for _, e := range entries {
		actions[e.Action] = e.Detail
		if !e.OK || e.IP != "203.0.113.9" {
			t.Fatalf("entry %+v", e)
		}
	}
	if actions["backup_export"] != "history=0" {
		t.Fatalf("export detail %q", actions["backup_export"])
	}
	if !strings.Contains(actions["backup_download"], "liteprobe-backup-20261229-1200.tar.gz") {
		t.Fatalf("download detail %q", actions["backup_download"])
	}
}

func TestGeoBackoffAndNegativeCache(t *testing.T) {
	if geoBackoff(1) != 2*time.Minute || geoBackoff(2) != 4*time.Minute ||
		geoBackoff(5) != 32*time.Minute || geoBackoff(100) != time.Hour {
		t.Fatalf("backoff: %v %v %v %v", geoBackoff(1), geoBackoff(2), geoBackoff(5), geoBackoff(100))
	}
	s, _ := newTestServer(t)
	n := &Node{ID: "g9", Name: "g", Token: "tok-g9", GroupID: "default"}
	n.Info.IPv4 = "1.1.1.1"
	s.store.D.Nodes = append(s.store.D.Nodes, n)
	old := geoProviders
	t.Cleanup(func() { geoProviders = old })
	calls := 0
	geoProviders = []geoProvider{func(ip string) string { calls++; return "" }}
	s.lookupCountry("g9", "1.1.1.1")
	s.lookupCountry("g9", "1.1.1.1") // negative cache: no second provider round
	if calls != 1 {
		t.Fatalf("provider calls %d, want 1 (backing off)", calls)
	}
}

func TestTruncateRunesAndChannelCap(t *testing.T) {
	long := strings.Repeat("告", 5000)
	got := truncateRunes(long, 4000)
	if utf8.RuneCountInString(got) != 4000 || !strings.HasSuffix(got, "…") || !utf8.ValidString(got) {
		t.Fatalf("truncate: %d runes", utf8.RuneCountInString(got))
	}
	if truncateRunes("短", 4000) != "短" {
		t.Fatal("short string mangled")
	}
	// wecom payload content is capped at 2040 bytes (UTF-8 safe)
	var content string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Text struct {
				Content string `json:"content"`
			} `json:"text"`
		}
		json.NewDecoder(r.Body).Decode(&v)
		content = v.Text.Content
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer ts.Close()
	ch := &Channel{Type: "wecom", URL: ts.URL}
	if err := sendChannel(ch, Event{}, strings.Repeat("题", 900), long); err != nil {
		t.Fatal(err)
	}
	if n := len(content); n > maxWecomBytes || n < maxWecomBytes-3 || !utf8.ValidString(content) {
		t.Fatalf("wecom content %d bytes, want <=%d and valid UTF-8", n, maxWecomBytes)
	}
}

func TestForwardedProtoOnlyFromTrustedProxy(t *testing.T) {
	s, _ := newTestServer(t) // trusted: 127.0.0.1,::1
	mk := func(remote string) *http.Request {
		r := httptest.NewRequest("GET", "http://probe.example/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-Proto", "https")
		return r
	}
	if s.requestHTTPS(mk("203.0.113.9:1234")) {
		t.Fatal("untrusted peer's X-Forwarded-Proto must be ignored")
	}
	if !s.requestHTTPS(mk("127.0.0.1:1234")) {
		t.Fatal("trusted proxy's X-Forwarded-Proto must be believed")
	}
	if got := s.baseURL(mk("203.0.113.9:1234"), ""); got != "http://probe.example" {
		t.Fatalf("baseURL from untrusted peer: %s", got)
	}
	if got := s.baseURL(mk("127.0.0.1:1234"), ""); got != "https://probe.example" {
		t.Fatalf("baseURL from trusted proxy: %s", got)
	}
	// session cookie Secure flag follows the same rule
	rec := httptest.NewRecorder()
	s.setSessionCookie(rec, mk("203.0.113.9:1234"), "v", 60)
	if strings.Contains(rec.Header().Get("Set-Cookie"), "Secure") {
		t.Fatal("cookie Secure set from untrusted X-Forwarded-Proto")
	}
	rec = httptest.NewRecorder()
	s.setSessionCookie(rec, mk("127.0.0.1:1234"), "v", 60)
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "Secure") {
		t.Fatal("cookie Secure missing behind trusted https proxy")
	}
}
