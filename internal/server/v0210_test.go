package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestClientIPTrustedProxies(t *testing.T) {
	def, _ := ParseTrustedProxies(DefaultTrustedProxies)
	dock, err := ParseTrustedProxies("127.0.0.1,::1,172.17.0.4")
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
		{"172.17.0.4:5555", map[string]string{"CF-Connecting-IP": "198.51.100.7"}, "dock", "198.51.100.7"},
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
