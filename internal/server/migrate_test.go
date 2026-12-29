package server

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func adminLogin(t *testing.T, ts *httptest.Server) *http.Cookie {
	t.Helper()
	r, err := http.Post(ts.URL+"/api/login", "application/json", strings.NewReader(`{"password":"secret-pass"}`))
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("login: %v", err)
	}
	return r.Cookies()[0]
}

func adminDo(t *testing.T, ts *httptest.Server, ck *http.Cookie, method, path string, body io.Reader) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, body)
	req.AddCookie(ck)
	req.Header.Set("X-LP", "1")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	return r, b
}

func TestBackupRoundtrip(t *testing.T) {
	s, ts := newTestServer(t)
	ck := adminLogin(t, ts)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "n1", Name: "alpha", Token: "tok-alpha", GroupID: "default", Price: 9.9, Cycle: "月"})
	s.store.D.Settings.SiteTitle = "备份前"
	s.store.mu.Unlock()
	s.hist.Add("n:n1:cpu", time.Now().Unix()-120, 42)
	s.hist.Tick(time.Now().Unix())

	// export with history
	r, arch := adminDo(t, ts, ck, "GET", "/api/admin/backup", nil)
	if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Disposition"), "liteprobe-backup-") {
		t.Fatalf("export: %d %s", r.StatusCode, r.Header.Get("Content-Disposition"))
	}
	b, err := ReadBackup(bytes.NewReader(arch))
	if err != nil || b.Hist == nil || b.Nodes != 1 {
		t.Fatalf("read backup: %v %+v", err, b)
	}
	// export without history
	_, small := adminDo(t, ts, ck, "GET", "/api/admin/backup?history=0", nil)
	if b2, err := ReadBackup(bytes.NewReader(small)); err != nil || b2.Hist != nil {
		t.Fatalf("no-history export: %v", err)
	}

	// change everything, then import the backup live
	s.store.mu.Lock()
	s.store.D.Nodes = nil
	s.store.D.Settings.SiteTitle = "改过"
	s.store.mu.Unlock()
	s.hist.DeletePrefix("n:")
	s.store.Save()

	// dry run validates only
	r, body := adminDo(t, ts, ck, "POST", "/api/admin/restore?dry=1", bytes.NewReader(arch))
	if r.StatusCode != 200 || s.store.D.Settings.SiteTitle != "改过" {
		t.Fatalf("dry run: %d %s", r.StatusCode, body)
	}
	r, body = adminDo(t, ts, ck, "POST", "/api/admin/restore", bytes.NewReader(arch))
	if r.StatusCode != 200 {
		t.Fatalf("restore: %d %s", r.StatusCode, body)
	}
	if s.store.D.Settings.SiteTitle != "备份前" || len(s.store.D.Nodes) != 1 || s.store.D.Nodes[0].Token != "tok-alpha" {
		t.Fatalf("not restored: %+v", s.store.D.Settings.SiteTitle)
	}
	if len(s.hist.Keys("n:n1:")) == 0 {
		t.Fatal("history not restored")
	}
	if m, _ := filepath.Glob(filepath.Join(s.opt.DataDir, "data.json.pre-import-*")); len(m) == 0 {
		t.Fatal("pre-import copy missing")
	}
	// on disk too
	ls, err := LoadStore(filepath.Join(s.opt.DataDir, "data.json"))
	if err != nil || ls.D.Settings.SiteTitle != "备份前" {
		t.Fatalf("disk not restored: %v", err)
	}
	// the admin session survives the restore
	if r, _ := adminDo(t, ts, ck, "GET", "/api/admin/data", nil); r.StatusCode != 200 {
		t.Fatalf("session lost after restore: %d", r.StatusCode)
	}
	// garbage rejected, auth + CSRF required
	if r, _ := adminDo(t, ts, ck, "POST", "/api/admin/restore", strings.NewReader("not a backup")); r.StatusCode != 400 {
		t.Fatalf("garbage accepted: %d", r.StatusCode)
	}
	req, _ := http.NewRequest("POST", ts.URL+"/api/admin/restore", bytes.NewReader(arch))
	req.AddCookie(ck)
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != 403 {
		t.Fatalf("csrf guard missing: %d", r.StatusCode)
	}
	if r, _ := http.Post(ts.URL+"/api/admin/restore", "application/gzip", bytes.NewReader(arch)); r.StatusCode != 401 {
		t.Fatalf("unauthenticated restore: %d", r.StatusCode)
	}
}

func TestBackupCLIHelpers(t *testing.T) {
	src := t.TempDir()
	st, _ := LoadStore(filepath.Join(src, "data.json"))
	st.D.Nodes = []*Node{{ID: "x", Name: "cli-node", Token: "t"}}
	st.Save()
	var buf bytes.Buffer
	if err := CreateBackupFromDir(&buf, src, "test", true); err != nil {
		t.Fatal(err)
	}
	b, err := ReadBackup(&buf)
	if err != nil || b.Hist != nil { // no history.gob on disk
		t.Fatalf("%v %+v", err, b)
	}
	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, "data.json"), []byte(`{"settings":{"site_title":"old"}}`), 0600)
	if _, err := RestoreToDir(dst, b, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := LoadStore(filepath.Join(dst, "data.json"))
	if len(got.D.Nodes) != 1 || got.D.Nodes[0].Name != "cli-node" {
		t.Fatalf("restore: %+v", got.D.Nodes)
	}
	if m, _ := filepath.Glob(filepath.Join(dst, "data.json.pre-import-*")); len(m) != 1 {
		t.Fatalf("pre-import copies: %v", m)
	}
}

func TestLocalAutoBackupKeepsN(t *testing.T) {
	s, _ := newTestServer(t)
	dir := s.backupDir()
	os.MkdirAll(dir, 0700)
	for _, d := range []string{"20260101", "20260102", "20260103", "20260104"} {
		os.WriteFile(filepath.Join(dir, "liteprobe-backup-"+d+"-0400.tar.gz"), []byte("x"), 0600)
	}
	name, err := s.WriteLocalBackup(false, 3)
	if err != nil {
		t.Fatal(err)
	}
	list := s.localBackups()
	if len(list) != 3 || list[0].Name != name {
		t.Fatalf("keep N: %+v", list)
	}
}

// Pending (待接入) nodes — created by earlier versions' import or by hand —
// are claimed through the registration token by connection source IP, or by
// --name plus the one-time claim code. Self-reported IPs/name alone never
// claim (v0.2.18, audit high-5).
func TestPendingClaim(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	for _, n := range []*Node{
		{ID: "tk", Name: "Tokyo ARM", Token: "t-tk", GroupID: "default", Pending: true, Price: -1, Tags: "500 Mbps<red>;长期", ClaimIPs: []string{"203.0.113.10"}, ClaimCode: "code-tk"},
		{ID: "fra", Name: "Frankfurt", Token: "t-fra", GroupID: "default", Pending: true, ClaimIPs: []string{"2001:db8::30"}, ClaimCode: "code-fra"},
		{ID: "odd", Name: "Odd Cycle", Token: "t-odd", GroupID: "default", Pending: true, ClaimCode: "code-odd"},
		{ID: "hk", Name: "Hong Kong VPS", Token: "t-hk", GroupID: "default", Pending: true, ClaimIPs: []string{"198.51.100.20"}, ClaimCode: "code-hk"},
	} {
		s.store.D.Nodes = append(s.store.D.Nodes, n)
	}
	s.store.mu.Unlock()
	pending := map[string]*Node{}
	for _, n := range s.store.D.Nodes {
		pending[n.Name] = n
	}

	// pending nodes, their IPs and claim codes never appear publicly
	resp, _ := http.Get(ts.URL + "/api/state")
	pub, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(pub), "Tokyo ARM") || strings.Contains(string(pub), "203.0.113.10") || strings.Contains(string(pub), "code-tk") {
		t.Fatal("pending node, claim IP or claim code leaked in public state")
	}

	glob := s.store.D.Settings.RegToken
	auth := func(h proto.Hello, remote string) (*Node, string) {
		h.Version = "0.2.18"
		n, tok, why := s.authAgent(h, remote)
		if n == nil {
			t.Fatalf("auth failed: %s", why)
		}
		return n, tok
	}
	// 1) claim by connection source IPv4 (self-reported address is ignored)
	n, tok := auth(proto.Hello{Token: glob, Hostname: "ubuntu", MachineID: "m-tokyo", IPv4: "192.0.2.1"}, "203.0.113.10")
	tk := pending["Tokyo ARM"]
	if n.ID != tk.ID || tok != tk.Token || n.Name != "Tokyo ARM" {
		t.Fatalf("claim by source IPv4 failed: %+v", n)
	}
	if tk.Pending || tk.Price != -1 || tk.Tags != "500 Mbps<red>;长期" || tk.ClaimCode != "" {
		t.Fatalf("claimed node lost metadata: %+v", tk)
	}
	// 2) claim by source IPv6 written differently
	if n, _ := auth(proto.Hello{Token: glob, Hostname: "fra", MachineID: "m-fra"}, "2001:db8:0::30"); n.ID != pending["Frankfurt"].ID {
		t.Fatalf("claim by source IPv6 failed: %+v", n)
	}
	// 3) group token + exact --name + one-time claim code
	grp := s.store.D.Groups[0].RegToken
	if n, _ := auth(proto.Hello{Token: grp, Hostname: "box", MachineID: "m-odd", Name: "Odd Cycle"}, "192.0.2.99"); n.ID == pending["Odd Cycle"].ID {
		t.Fatal("name-only claim succeeded without claim code")
	}
	if n, _ := auth(proto.Hello{Token: grp, Hostname: "box", MachineID: "m-odd2", Name: "Odd Cycle", ClaimCode: "code-odd"}, "192.0.2.99"); n.ID != pending["Odd Cycle"].ID {
		t.Fatalf("claim by name+code failed: %+v", n)
	}
	// 4) no match → a new node (named by --name), pending ones untouched
	before := len(s.store.D.Nodes)
	_, w := dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "other", MachineID: "m-other", IPv4: "192.0.2.50", Name: "Brand New", Version: "0.2.18"})
	if len(s.store.D.Nodes) != before+1 || w.Name != "Brand New" || !pending["Hong Kong VPS"].Pending {
		t.Fatalf("unmatched agent: %+v", w)
	}
	// 5) a claimed node is not claimed twice; the registration token never hands
	// out a claimed node's token, even to the same machine id (v0.2.10). The
	// claimed node's Info.MachineID is set by the handshake in production;
	// set it here as the handshake would have.
	s.store.mu.Lock()
	tk.Info.MachineID = "m-tokyo"
	s.store.mu.Unlock()
	if env := dialAgentEnv(t, ts, proto.Hello{Token: glob, Hostname: "ubuntu", MachineID: "m-tokyo", IPv4: "203.0.113.10", Version: "0.2.18"}); env.T != proto.TypeError {
		t.Fatalf("re-register with the registration token: %s %s", env.T, env.D)
	}
	if n, _ := auth(proto.Hello{Token: glob, Hostname: "impostor", MachineID: "m-x", IPv4: "203.0.113.10"}, "203.0.113.10"); n.ID == tk.ID {
		t.Fatal("claimed node claimed again")
	}
}

// data.json written by v0.2.0/v0.2.1 (komari_uuid, claim_ips, pending) still
// loads after the komari import was removed, and the fields survive a save.
func TestLegacyKomariFieldsLoad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "data.json")
	legacy := `{"settings":{"site_title":"t","reg_token":"rt"},"groups":[{"id":"default","name":"默认","reg_token":"gt"}],
"nodes":[
 {"id":"a","name":"Live Imported","token":"ta","group_id":"default","komari_uuid":"11111111-aaaa-4bbb-8ccc-000000000001","claim_ips":["203.0.113.5"],"price":5,"currency":"USD","cycle":"month","info":{"ipv4":"203.0.113.5","last_seen":1700000000}},
 {"id":"b","name":"Still Pending","token":"tb","group_id":"default","pending":true,"komari_uuid":"11111111-aaaa-4bbb-8ccc-000000000002","claim_ips":["2001:db8::b"]},
 {"id":"c","name":"Plain","token":"tc","group_id":"default"}
]}`
	if err := os.WriteFile(p, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadStore(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.D.Nodes) != 3 {
		t.Fatalf("nodes: %d", len(s.D.Nodes))
	}
	a, b := s.node("a"), s.node("b")
	if a == nil || b == nil || a.KomariUUID == "" || !b.Pending || len(b.ClaimIPs) != 1 || a.Price != 5 {
		t.Fatalf("legacy fields lost: %+v %+v", a, b)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, err := LoadStore(p)
	if err != nil {
		t.Fatal(err)
	}
	if n := s2.node("b"); n == nil || n.KomariUUID != b.KomariUUID || !n.Pending || n.ClaimIPs[0] != "2001:db8::b" {
		t.Fatalf("fields not preserved on save: %+v", n)
	}
}

// A manual backup the same day neither counts as the automatic one nor
// pushes automatic backups out of their rotation.
func TestManualBackupSeparateFromAuto(t *testing.T) {
	s, _ := newTestServer(t)
	dir := s.backupDir()
	os.MkdirAll(dir, 0700)
	now := time.Now().In(s.tz())
	if now.Hour() < 4 {
		now = now.Add(5 * time.Hour)
	}
	os.WriteFile(filepath.Join(dir, "liteprobe-backup-"+now.Format("20060102")+"-0001-manual.tar.gz"), []byte("x"), 0600)
	os.WriteFile(filepath.Join(dir, "liteprobe-backup-20200101-0400.tar.gz"), []byte("x"), 0600)
	s.store.D.Settings.AutoBackup = true
	s.store.D.Settings.AutoBackupKeep = 1
	s.maybeAutoBackup(now)
	auto, manual := 0, 0
	for _, b := range s.localBackups() {
		if isManualBackup(b.Name) {
			manual++
		} else {
			auto++
			if b.Name == "liteprobe-backup-20200101-0400.tar.gz" {
				t.Fatal("old auto backup should be rotated out")
			}
		}
	}
	if auto != 1 || manual != 1 {
		t.Fatalf("auto=%d manual=%d", auto, manual)
	}
}
