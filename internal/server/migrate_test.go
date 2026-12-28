package server

import (
	"bytes"
	"encoding/json"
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

func loadFixture(t *testing.T, name string) []byte {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestKomariMapping(t *testing.T) {
	nodes, err := ParseKomariList(loadFixture(t, "komari_nodes.json"))
	if err != nil || len(nodes) != 6 {
		t.Fatalf("parse: %v %d", err, len(nodes))
	}
	clients, err := ParseKomariList(loadFixture(t, "komari_clients.json"))
	if err != nil {
		t.Fatal(err)
	}
	loc := time.FixedZone("CST", 8*3600)
	items := MapKomari(nodes, clients, loc, true)
	by := map[string]ImportItem{}
	for _, it := range items {
		by[it.Name] = it
	}
	tk := by["Tokyo ARM"]
	if tk.Country != "JP" || tk.Group != "Cloud A" || tk.Price != -1 || tk.Cycle != "月" || tk.Expire != "" || !tk.LongTerm ||
		tk.Tags != "500 Mbps<red>;长期" || tk.PublicRemark != "免费机" || tk.QuotaGB != 10240 || tk.Mode != "max" || tk.Sort != 3 ||
		tk.Currency != "USD" || len(tk.IPs) != 2 || tk.IPs[0] != "203.0.113.10" {
		t.Errorf("tokyo: %+v", tk)
	}
	hk := by["Hong Kong VPS"]
	// 2027-03-15T15:59:59Z is 2027-03-15 23:59 in UTC+8
	if hk.Country != "HK" || hk.Group != "默认" || hk.Price != 10 || hk.Expire != "2027-03-15" || !hk.Hidden || hk.QuotaGB != 1024 || hk.Mode != "sum" || len(hk.IPs) != 1 {
		t.Errorf("hk: %+v", hk)
	}
	fr := by["Frankfurt"]
	if fr.Currency != "EUR" || fr.Cycle != "年" || fr.Expire != "2027-01-10" || fr.Mode != "out" || fr.QuotaGB != 500 || len(fr.IPs) != 1 || fr.IPs[0] != "2001:db8::30" {
		t.Errorf("frankfurt: %+v", fr)
	}
	fb := by["Free Box"]
	if fb.Price != -1 || fb.Cycle != "一次性" || fb.Currency != "CNY" || fb.Expire != "" || fb.LongTerm {
		t.Errorf("free box: %+v", fb)
	}
	od := by["Odd Cycle"]
	if od.Country != "" || od.Cycle != "" || od.Expire != "" || od.Currency != "USD" || od.Mode != "max" || len(od.Warnings) < 3 {
		t.Errorf("odd: %+v", od)
	}
	kr := by["Seoul 3Y"]
	if kr.Country != "KR" || kr.Cycle != "三年" || kr.Mode != "in" || kr.QuotaGB != 1 {
		t.Errorf("seoul: %+v", kr)
	}
	// price 0 kept as "未设置" when zeroFree is off
	if it := MapKomari(nodes[:1], nil, loc, false)[0]; it.Price != 0 || len(it.IPs) != 0 {
		t.Errorf("zeroFree=false: %+v", it)
	}
	for _, c := range []struct {
		d    int
		want string
	}{{30, "月"}, {31, "月"}, {92, "季"}, {180, "半年"}, {365, "年"}, {730, "两年"}, {1095, "三年"}, {1825, "五年"}, {-1, "一次性"}, {0, ""}, {45, ""}} {
		if got := KomariCycle(c.d); got != c.want {
			t.Errorf("cycle %d = %q want %q", c.d, got, c.want)
		}
	}
}

func TestKomariImportAndClaim(t *testing.T) {
	s, ts := newTestServer(t)
	ck := adminLogin(t, ts)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "old", Name: "Free Box", Token: "tok-old", GroupID: "default"})
	s.store.mu.Unlock()

	req, _ := json.Marshal(map[string]any{"nodes_json": string(loadFixture(t, "komari_nodes.json")), "clients_json": string(loadFixture(t, "komari_clients.json"))})
	r, body := adminDo(t, ts, ck, "POST", "/api/admin/komari/preview", bytes.NewReader(req))
	if r.StatusCode != 200 {
		t.Fatalf("preview: %d %s", r.StatusCode, body)
	}
	var pv struct {
		Items  []ImportItem `json:"items"`
		WithIP int          `json:"with_ip"`
	}
	json.Unmarshal(body, &pv)
	if len(pv.Items) != 6 || pv.WithIP != 3 {
		t.Fatalf("preview items: %d with_ip %d", len(pv.Items), pv.WithIP)
	}
	dups := 0
	for i := range pv.Items {
		if pv.Items[i].DupReason == "name" && pv.Items[i].DupID == "old" {
			dups++
		}
		if pv.Items[i].Name == "Odd Cycle" {
			pv.Items[i].Country = "nl" // manual override from the preview table
		}
		if pv.Items[i].Name == "Seoul 3Y" {
			pv.Items[i].Skip = true
		}
	}
	if dups != 1 {
		t.Fatalf("duplicate by name not flagged")
	}
	req, _ = json.Marshal(map[string]any{"items": pv.Items, "dup": "skip"})
	r, body = adminDo(t, ts, ck, "POST", "/api/admin/komari/import", bytes.NewReader(req))
	var ir struct{ Result ImportResult }
	json.Unmarshal(body, &ir)
	if r.StatusCode != 200 || ir.Result.Created != 4 || ir.Result.Skipped != 2 || ir.Result.GroupsCreated != 2 {
		t.Fatalf("import: %d %s", r.StatusCode, body)
	}
	pending := map[string]*Node{}
	for _, n := range s.store.D.Nodes {
		if n.Pending {
			pending[n.Name] = n
		}
	}
	if len(pending) != 4 || pending["Odd Cycle"].Country != "NL" || pending["Tokyo ARM"].KomariUUID == "" || s.store.group(pending["Hong Kong VPS"].GroupID).Name != "默认" {
		t.Fatalf("pending nodes: %+v", pending)
	}
	// importing again is idempotent (komari uuid matches)
	r, body = adminDo(t, ts, ck, "POST", "/api/admin/komari/import", bytes.NewReader(req))
	json.Unmarshal(body, &ir)
	if ir.Result.Created != 0 {
		t.Fatalf("re-import created duplicates: %s", body)
	}

	// pending nodes and their IPs never appear publicly
	resp, _ := http.Get(ts.URL + "/api/state")
	pub, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(pub), "Tokyo ARM") || strings.Contains(string(pub), "203.0.113.10") {
		t.Fatal("pending node or claim IP leaked in public state")
	}

	glob := s.store.D.Settings.RegToken
	// 1) claim by public IPv4 reported by the agent
	_, w := dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "ubuntu", MachineID: "m-tokyo", IPv4: "203.0.113.10", Version: "0.2.0"})
	tk := pending["Tokyo ARM"]
	if w.NodeID != tk.ID || w.NodeToken != tk.Token || w.Name != "Tokyo ARM" {
		t.Fatalf("claim by IPv4 failed: %+v", w)
	}
	if tk.Pending || tk.Price != -1 || tk.Tags != "500 Mbps<red>;长期" {
		t.Fatalf("claimed node lost metadata: %+v", tk)
	}
	// 2) claim by IPv6 written differently
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "fra", MachineID: "m-fra", IPv6: "2001:db8:0::30", Version: "0.2.0"})
	if w.NodeID != pending["Frankfurt"].ID {
		t.Fatalf("claim by IPv6 failed: %+v", w)
	}
	// 3) group token + exact --name fallback
	grp := s.store.D.Groups[0].RegToken
	_, w = dialAgent(t, ts, proto.Hello{Token: grp, Hostname: "box", MachineID: "m-odd", IPv4: "192.0.2.99", Name: "Odd Cycle", Version: "0.2.0"})
	if w.NodeID != pending["Odd Cycle"].ID {
		t.Fatalf("claim by name failed: %+v", w)
	}
	// 4) no match → a new node (named by --name), pending ones untouched
	before := len(s.store.D.Nodes)
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "other", MachineID: "m-other", IPv4: "192.0.2.50", Name: "Brand New", Version: "0.2.0"})
	if len(s.store.D.Nodes) != before+1 || w.Name != "Brand New" || !pending["Hong Kong VPS"].Pending {
		t.Fatalf("unmatched agent: %+v", w)
	}
	// 5) a claimed node is not claimed twice; same machine re-registering keeps its node
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "ubuntu", MachineID: "m-tokyo", IPv4: "203.0.113.10", Version: "0.2.0"})
	if w.NodeID != tk.ID {
		t.Fatalf("re-register: %+v", w)
	}
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "impostor", MachineID: "m-x", IPv4: "203.0.113.10", Version: "0.2.0"})
	if w.NodeID == tk.ID {
		t.Fatal("claimed node claimed again")
	}
	// 6) merge mode fills IPs into an existing pending node
	req, _ = json.Marshal(map[string]any{"items": []ImportItem{{UUID: "11111111-aaaa-4bbb-8ccc-000000000002", Name: "Hong Kong VPS", IPs: []string{"198.51.100.21"}, Mode: "sum", Currency: "USD"}}, "dup": "merge"})
	adminDo(t, ts, ck, "POST", "/api/admin/komari/import", bytes.NewReader(req))
	if hk := pending["Hong Kong VPS"]; !contains(hk.ClaimIPs, "198.51.100.21") || !contains(hk.ClaimIPs, "198.51.100.20") {
		t.Fatalf("merge IPs: %+v", hk.ClaimIPs)
	}
}

func TestRegionToCountry(t *testing.T) {
	for in, want := range map[string]string{"🇭🇰": "HK", "🇺🇸": "US", "jp": "JP", "🏳️": "", "": "", "🇺🇳": "UN"} {
		if got := RegionToCountry(in); got != want {
			t.Errorf("%q → %q want %q", in, got, want)
		}
	}
}
