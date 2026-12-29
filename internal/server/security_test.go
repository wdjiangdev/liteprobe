package server

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// RFC 6238 appendix B (SHA-1, secret "12345678901234567890"); authenticator
// apps use 6 digits, i.e. the last six of the 8-digit reference values.
func TestTOTPRFC6238Vectors(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for ts, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		got, err := TOTPCode(secret, ts/30)
		if err != nil || got != want {
			t.Errorf("T=%d: got %s want %s (%v)", ts, got, want, err)
		}
	}
	now := time.Unix(1111111111, 0)
	if _, ok := VerifyTOTP(secret, "050471", now, 0); !ok {
		t.Error("current code rejected")
	}
	if _, ok := VerifyTOTP(secret, "081804", now, 0); !ok {
		t.Error("previous step (clock skew) rejected")
	}
	if _, ok := VerifyTOTP(secret, "050471", now, now.Unix()/30); ok {
		t.Error("replayed code accepted")
	}
	if _, ok := VerifyTOTP(secret, "000000", now, 0); ok {
		t.Error("wrong code accepted")
	}
	plain, hashed := NewBackupCodes(10)
	if len(plain) != 10 || hashCode(strings.ToUpper(strings.ReplaceAll(plain[0], "-", ""))) != hashed[0] {
		t.Fatal("backup code normalisation")
	}
}

type client struct {
	t   *testing.T
	ts  *httptest.Server
	ck  []*http.Cookie
	ua  string
	jar map[string]string
}

func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.ts.URL+path, rd)
	for _, k := range c.ck {
		req.AddCookie(k)
	}
	req.Header.Set("X-LP", "1")
	req.Header.Set("User-Agent", c.ua)
	r, err := noRedirect.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer r.Body.Close()
	for _, k := range r.Cookies() {
		c.ck = append([]*http.Cookie{k}, c.ck...)
	}
	var m map[string]any
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{"_body": string(b), "_loc": r.Header.Get("Location")}
	}
	return r.StatusCode, m
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func login(t *testing.T, ts *httptest.Server, ua, pass, code string) (*client, int, map[string]any) {
	c := &client{t: t, ts: ts, ua: ua}
	st, m := c.do("POST", "/api/login", map[string]string{"password": pass, "code": code})
	return c, st, m
}

func TestSessionsRevokeAndPasswordChange(t *testing.T) {
	s, ts := newTestServer(t)
	a, st, _ := login(t, ts, "Desktop", "secret-pass", "")
	b, st2, _ := login(t, ts, "Phone", "secret-pass", "")
	c, st3, _ := login(t, ts, "Tablet", "secret-pass", "")
	if st != 200 || st2 != 200 || st3 != 200 {
		t.Fatal("login failed")
	}
	_, m := a.do("GET", "/api/admin/sessions", nil)
	list := m["sessions"].([]any)
	if len(list) != 3 {
		t.Fatalf("sessions: %v", m)
	}
	var phoneID string
	cur := 0
	for _, x := range list {
		e := x.(map[string]any)
		if e["ua"] == "Phone" {
			phoneID = e["id"].(string)
		}
		if e["current"] == true {
			cur++
			if e["ua"] != "Desktop" {
				t.Fatal("wrong current session")
			}
		}
	}
	if cur != 1 || len(phoneID) != 16 {
		t.Fatalf("session list: %v", list)
	}
	// revoke one
	a.do("POST", "/api/admin/sessions/revoke", map[string]string{"id": phoneID})
	if st, _ := b.do("GET", "/api/admin/data", nil); st != 401 {
		t.Fatalf("revoked session still works: %d", st)
	}
	if st, _ := c.do("GET", "/api/admin/data", nil); st != 200 {
		t.Fatalf("other session lost: %d", st)
	}
	// revoke all others
	a.do("POST", "/api/admin/sessions/revoke", map[string]any{"all": true})
	if st, _ := c.do("GET", "/api/admin/data", nil); st != 401 {
		t.Fatal("revoke all others left a session")
	}
	if st, _ := a.do("GET", "/api/admin/data", nil); st != 200 {
		t.Fatal("current session revoked")
	}
	// password change: needs the current password, signs out other devices, keeps this one
	d, _, _ := login(t, ts, "Laptop", "secret-pass", "")
	if st, _ := a.do("POST", "/api/admin/password", map[string]string{"old": "wrong", "new": "another-pass"}); st != 400 {
		t.Fatal("password changed without the current password")
	}
	if st, m := a.do("POST", "/api/admin/password", map[string]string{"old": "secret-pass", "new": "another-pass"}); st != 200 || m["revoked"].(float64) != 1 {
		t.Fatalf("password change: %d %v", st, m)
	}
	if st, _ := d.do("GET", "/api/admin/data", nil); st != 401 {
		t.Fatal("other device still signed in after password change")
	}
	if st, _ := a.do("GET", "/api/admin/data", nil); st != 200 {
		t.Fatal("current device signed out by its own password change")
	}
	if _, st, _ := login(t, ts, "x", "secret-pass", ""); st != 401 {
		t.Fatal("old password still works")
	}
	// logout removes the session server-side
	a.do("POST", "/api/logout", map[string]string{})
	s.store.mu.RLock()
	n := len(s.store.D.Sessions)
	s.store.mu.RUnlock()
	if n != 0 {
		t.Fatalf("%d sessions left after logout", n)
	}
	// audit log recorded logins and failures
	entries := s.readAudit("login", "", 0, 0)
	ok, fail := 0, 0
	for _, e := range entries {
		if e.Action == "login" {
			ok++
		} else if e.Action == "login_fail" {
			fail++
		}
	}
	if ok < 4 || fail < 1 {
		t.Fatalf("audit: ok %d fail %d", ok, fail)
	}
}

func TestTOTPLoginFlow(t *testing.T) {
	s, ts := newTestServer(t)
	a, _, _ := login(t, ts, "Desktop", "secret-pass", "")
	_, m := a.do("POST", "/api/admin/totp/setup", map[string]string{})
	sec, _ := m["secret"].(string)
	if sec == "" || !strings.HasPrefix(m["uri"].(string), "otpauth://totp/") {
		t.Fatalf("setup: %v", m)
	}
	if st, _ := a.do("POST", "/api/admin/totp/enable", map[string]string{"code": "000000"}); st != 400 {
		t.Fatal("enabled with a wrong code")
	}
	code, _ := TOTPCode(sec, time.Now().Unix()/30)
	// binding needs the password too (symmetric with disable)
	if st, _ := a.do("POST", "/api/admin/totp/enable", map[string]string{"code": code}); st != 400 {
		t.Fatal("enabled without the password")
	}
	if st, _ := a.do("POST", "/api/admin/totp/enable", map[string]string{"code": code, "password": "wrong"}); st != 400 {
		t.Fatal("enabled with a wrong password")
	}
	st, m := a.do("POST", "/api/admin/totp/enable", map[string]string{"code": code, "password": "secret-pass"})
	codes, _ := m["backup_codes"].([]any)
	if st != 200 || len(codes) != 10 {
		t.Fatalf("enable: %d %v", st, m)
	}
	// password alone is no longer enough
	if _, st, m := login(t, ts, "x", "secret-pass", ""); st != 401 || m["need_totp"] != true {
		t.Fatalf("login without code: %d %v", st, m)
	}
	// the code used to enable cannot be replayed
	if _, st, _ := login(t, ts, "x", "secret-pass", code); st != 401 {
		t.Fatal("replayed TOTP code accepted")
	}
	s.store.mu.Lock()
	s.store.D.Settings.TOTPLastUse -= 2 // pretend the enable happened a minute ago
	s.store.mu.Unlock()
	if _, st, _ := login(t, ts, "x", "secret-pass", code); st != 200 {
		t.Fatal("valid TOTP rejected")
	}
	// backup code works exactly once
	bc := codes[0].(string)
	if _, st, _ := login(t, ts, "y", "secret-pass", bc); st != 200 {
		t.Fatal("backup code rejected")
	}
	if _, st, _ := login(t, ts, "y", "secret-pass", bc); st != 401 {
		t.Fatal("backup code reused")
	}
	// disabling needs the password
	if st, _ := a.do("POST", "/api/admin/totp/disable", map[string]string{"password": "nope"}); st != 400 {
		t.Fatal("disabled without password")
	}
	a.do("POST", "/api/admin/totp/disable", map[string]string{"password": "secret-pass"})
	if _, st, _ := login(t, ts, "z", "secret-pass", ""); st != 200 {
		t.Fatal("still asks for a code after disabling")
	}
	// admin data never contains the secret
	_, m = a.do("GET", "/api/admin/data", nil)
	b, _ := json.Marshal(m)
	if strings.Contains(string(b), sec) || strings.Contains(string(b), "totp_secret") {
		t.Fatal("TOTP secret leaked in admin data")
	}
}

func TestPrivateSiteAndShareLinks(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "n1", Name: "Visible", Token: "tk", GroupID: "default", Info: NodeInfo{IPv4: "198.51.100.7", LastSeen: 1}})
	s.store.mu.Unlock()
	anon := &client{t: t, ts: ts}
	if st, _ := anon.do("GET", "/api/state", nil); st != 200 {
		t.Fatal("public site not public")
	}
	adm, _, _ := login(t, ts, "Desktop", "secret-pass", "")
	adm.do("POST", "/api/admin/settings", map[string]any{"private": true})

	for _, p := range []string{"/api/state", "/api/history?node=n1&range=1h", "/api/v1/nodes"} {
		if st, _ := anon.do("GET", p, nil); st != 401 {
			t.Errorf("%s visible on a private site: %d", p, st)
		}
	}
	if st, m := anon.do("GET", "/", nil); st != 302 || !strings.HasPrefix(m["_loc"].(string), "/admin") {
		t.Fatalf("private page not redirected: %d %v", st, m)
	}
	if st, _ := adm.do("GET", "/api/state", nil); st != 200 {
		t.Fatal("admin blocked on private site")
	}
	// share link: token URL sets a cookie, then the page and data are readable
	_, m := adm.do("POST", "/api/admin/share", map[string]any{"name": "朋友", "hours": 24})
	tok := m["token"].(string)
	if !strings.Contains(m["url"].(string), "/?share="+tok) {
		t.Fatalf("share url: %v", m)
	}
	guest := &client{t: t, ts: ts}
	if st, m := guest.do("GET", "/?share="+tok, nil); st != 302 || strings.Contains(m["_loc"].(string), "share=") {
		t.Fatalf("share redirect: %d %v", st, m)
	}
	st, m := guest.do("GET", "/api/state", nil)
	b, _ := json.Marshal(m)
	if st != 200 || !strings.Contains(string(b), "Visible") || strings.Contains(string(b), "198.51.100.7") {
		t.Fatalf("share view: %d %s", st, b)
	}
	if st, _ := guest.do("GET", "/api/admin/data", nil); st != 401 {
		t.Fatal("share link grants admin")
	}
	if st, _ := (&client{t: t, ts: ts}).do("GET", "/?share=bogus", nil); st != 302 {
		t.Fatal("bogus share accepted")
	}
	// revoke
	adm.do("POST", "/api/admin/share/delete", map[string]string{"token": tok})
	if st, _ := guest.do("GET", "/api/state", nil); st != 401 {
		t.Fatal("revoked share still works")
	}
	// expired
	_, m = adm.do("POST", "/api/admin/share", map[string]any{"hours": 1})
	tok2 := m["token"].(string)
	g2 := &client{t: t, ts: ts}
	g2.do("GET", "/?share="+tok2, nil)
	s.store.mu.Lock()
	for _, sh := range s.store.D.Settings.Shares {
		if sh.Token == tok2 {
			sh.Expires = time.Now().Add(-time.Minute).Unix()
		}
	}
	s.store.mu.Unlock()
	if st, _ := g2.do("GET", "/api/state", nil); st != 401 {
		t.Fatal("expired share still works")
	}
	// v1 API with a token works on a private site
	adm.do("POST", "/api/admin/settings", map[string]any{"api_token": "tok-123"})
	if st, _ := anon.do("GET", "/api/v1/nodes?token=tok-123", nil); st != 200 {
		t.Fatal("v1 with token blocked")
	}
	// back to public
	adm.do("POST", "/api/admin/settings", map[string]any{"private": false})
	if st, _ := anon.do("GET", "/api/state", nil); st != 200 {
		t.Fatal("site still private")
	}
}

func TestCustomizePage(t *testing.T) {
	s, err := New(Options{DataDir: t.TempDir(), Version: "0.2.1",
		Web: fstest.MapFS{"web/index.html": {Data: []byte(`<html><head><link rel="icon" href="/icon.svg" type="image/svg+xml"><title>LiteProbe</title></head><body><main></main></body></html>`)}}})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := HashPassword("secret-pass")
	s.store.D.Settings.AdminHash = h
	ts := httptest.NewServer(s.routes())
	defer ts.Close()
	adm, _, _ := login(t, ts, "Desktop", "secret-pass", "")
	adm.do("POST", "/api/admin/settings", map[string]any{"site_desc": "我的\"探针\"", "favicon": "javascript:alert(1)", "header_html": "<b>HI</b>", "footer_html": "<i>BYE</i>"})
	_, m := (&client{t: t, ts: ts}).do("GET", "/", nil)
	page := m["_body"].(string)
	if !strings.Contains(page, `content="我的&#34;探针&#34;"`) || !strings.Contains(page, "<b>HI</b>") || !strings.Contains(page, "<i>BYE</i>") {
		t.Fatalf("customize: %s", page)
	}
	if strings.Contains(page, "javascript:") {
		t.Fatal("unsafe favicon URL injected")
	}
}

func TestAdvanceExpireAndAutoRenew(t *testing.T) {
	loc := time.UTC
	today := time.Date(2026, 3, 15, 10, 0, 0, 0, loc)
	cases := []struct{ in, cycle, want string }{
		{"2026-03-10", "月", "2026-04-10"},
		{"2026-01-31", "月", "2026-03-31"},
		{"2025-12-20", "季", "2026-03-20"},
		{"2024-02-29", "年", "2027-02-28"},
		{"2026-03-15", "月", "2026-03-15"},   // today: not passed yet
		{"2026-03-01", "一次性", "2026-03-01"}, // no fixed cycle
		{"", "月", ""},
	}
	for _, c := range cases {
		got, _ := AdvanceExpire(c.in, c.cycle, today)
		if got != c.want {
			t.Errorf("AdvanceExpire(%s,%s) = %s want %s", c.in, c.cycle, got, c.want)
		}
	}
	s, _ := newTestServer(t)
	s.loc.Store(loc)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes,
		&Node{ID: "r1", Name: "Renew Me", GroupID: "default", Expire: "2026-03-01", Cycle: "月", AutoRenew: true},
		&Node{ID: "r2", Name: "Leave Me", GroupID: "default", Expire: "2026-03-01", Cycle: "月"})
	s.store.mu.Unlock()
	s.autoRenew(today)
	if s.store.node("r1").Expire != "2026-04-01" || s.store.node("r2").Expire != "2026-03-01" {
		t.Fatalf("auto renew: %s %s", s.store.node("r1").Expire, s.store.node("r2").Expire)
	}
	if e := s.readAudit("auto_renew", "", 0, 0); len(e) != 1 || !strings.Contains(e[0].Detail, "Renew Me") || !strings.Contains(e[0].Detail, "2026-04-01") {
		t.Fatalf("auto renew not logged: %+v", e)
	}
}

func TestBatchOps(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Groups = append(s.store.D.Groups, &Group{ID: "g2", Name: "二组"})
	for _, id := range []string{"a", "b", "c"} {
		s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: id, Name: "node-" + id, Token: "tok-" + id, GroupID: "default"})
	}
	s.store.mu.Unlock()
	adm, _, _ := login(t, ts, "Desktop", "secret-pass", "")
	for _, op := range []map[string]any{{"ids": []string{"a", "b"}, "op": "move", "group_id": "g2"}, {"ids": []string{"a"}, "op": "hide"},
		{"ids": []string{"b", "c"}, "op": "mute"}, {"ids": []string{"c"}, "op": "renew_on"}} {
		if st, m := adm.do("POST", "/api/admin/nodes/batch", op); st != 200 {
			t.Fatalf("%v: %d %v", op, st, m)
		}
	}
	a, b, c := s.store.node("a"), s.store.node("b"), s.store.node("c")
	if a.GroupID != "g2" || b.GroupID != "g2" || c.GroupID != "default" || !a.Hidden || b.Hidden || !b.Mute || !c.Mute || a.Mute || !c.AutoRenew {
		t.Fatalf("batch: %+v %+v %+v", a, b, c)
	}
	_, m := adm.do("POST", "/api/admin/nodes/batch", map[string]any{"ids": []string{"a", "c"}, "op": "export"})
	b2, _ := json.Marshal(m)
	if len(m["nodes"].([]any)) != 2 || strings.Contains(string(b2), "tok-a") || !strings.Contains(string(b2), "二组") {
		t.Fatalf("export: %s", b2)
	}
	if st, _ := adm.do("POST", "/api/admin/nodes/batch", map[string]any{"ids": []string{"a"}, "op": "explode"}); st != 400 {
		t.Fatal("unknown op accepted")
	}
	adm.do("POST", "/api/admin/nodes/batch", map[string]any{"ids": []string{"a", "b"}, "op": "delete"})
	if s.store.node("a") != nil || s.store.node("b") != nil || s.store.node("c") == nil {
		t.Fatal("batch delete")
	}
	if e := s.readAudit("node_batch", "", 0, 0); len(e) < 5 {
		t.Fatalf("batch ops not audited: %d", len(e))
	}
}

func TestTOTPQRCode(t *testing.T) {
	_, ts := newTestServer(t)
	a, _, _ := login(t, ts, "Desktop", "secret-pass", "")
	a.do("POST", "/api/admin/totp/setup", map[string]string{})
	req, _ := http.NewRequest("GET", ts.URL+"/api/admin/totp/qr.png", nil)
	for _, k := range a.ck {
		req.AddCookie(k)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	img, err := png.Decode(r.Body)
	if err != nil || img.Bounds().Dx() < 150 {
		t.Fatalf("qr png: %v %v", err, img)
	}
	// the corner finder pattern sits inside the quiet zone: dark at (4.5, 4.5) modules
	if gr, _, _, _ := img.At(4*6+3, 4*6+3).RGBA(); gr != 0 {
		t.Fatal("finder pattern not where expected (QR not scaled)")
	}
}

func TestManualOrder(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Groups = append(s.store.D.Groups, &Group{ID: "g2", Name: "二组", Sort: 1})
	for i, id := range []string{"a", "b", "c", "d"} {
		g := "default"
		if id == "d" {
			g = "g2"
		}
		s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: id, Name: "node-" + id, Token: "t" + id, GroupID: g, Sort: i, Info: NodeInfo{LastSeen: 1}})
	}
	s.store.mu.Unlock()
	// CSRF: no X-LP header → refused
	ck := adminLogin(t, ts)
	req, _ := http.NewRequest("POST", ts.URL+"/api/admin/order", strings.NewReader(`{"nodes":["c","a"]}`))
	req.AddCookie(ck)
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != 403 {
		t.Fatalf("order without CSRF header: %d", r.StatusCode)
	}
	anon := &client{t: t, ts: ts}
	if st, _ := anon.do("POST", "/api/admin/order", map[string]any{"nodes": []string{"c"}}); st != 401 {
		t.Fatal("order without login")
	}
	adm, _, _ := login(t, ts, "Desktop", "secret-pass", "")
	// partial list + unknown + duplicate ids; group order swapped
	st, m := adm.do("POST", "/api/admin/order", map[string]any{"groups": []string{"g2", "default"}, "nodes": []string{"c", "zzz", "a", "c"}})
	if st != 200 || m["nodes"].(float64) != 2 || m["groups"].(float64) != 2 {
		t.Fatalf("order: %d %v", st, m)
	}
	want := map[string]int{"c": 0, "a": 1, "b": 2, "d": 3}
	for id, w := range want {
		if got := s.store.node(id).Sort; got != w {
			t.Errorf("%s sort %d want %d", id, got, w)
		}
	}
	if s.store.group("g2").Sort != 0 || s.store.group("default").Sort != 1 {
		t.Fatal("group order not saved")
	}
	// homepage default order: groups first (g2 → d), then node sort (c, a, b)
	var state State
	_, m = adm.do("GET", "/api/state", nil)
	b, _ := json.Marshal(m)
	json.Unmarshal(b, &state)
	var ids []string
	for _, n := range state.Nodes {
		ids = append(ids, n.ID)
	}
	if strings.Join(ids, ",") != "d,c,a,b" {
		t.Fatalf("homepage order %v", ids)
	}
	if e := s.readAudit("order_save", "", 0, 0); len(e) != 1 || !strings.Contains(e[0].Detail, "nodes=4") {
		t.Fatalf("order not audited: %+v", e)
	}
	if st, _ := adm.do("POST", "/api/admin/order", map[string]any{}); st != 400 {
		t.Fatal("empty order accepted")
	}
}

func TestPublicPeriodUpDown(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "p", Name: "P", GroupID: "default", Mode: "max", QuotaGB: 1,
		Traffic: Traffic{In: 300, Out: 500}, Info: NodeInfo{LastSeen: 1}})
	s.store.mu.Unlock()
	for _, p := range []string{"/api/state", "/api/v1/nodes"} {
		_, m := (&client{t: t, ts: ts}).do("GET", p, nil)
		b, _ := json.Marshal(m)
		if p == "/api/v1/nodes" {
			r, _ := http.Get(ts.URL + p)
			b, _ = io.ReadAll(r.Body)
			r.Body.Close()
		}
		if !strings.Contains(string(b), `"period_up":500`) || !strings.Contains(string(b), `"period_down":300`) || !strings.Contains(string(b), `"traffic_used":500`) {
			t.Fatalf("%s: %s", p, b)
		}
	}
}
