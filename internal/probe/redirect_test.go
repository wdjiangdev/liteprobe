package probe

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHTTPCheckFollowsRedirects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/dead", http.StatusFound) })
	mux.HandleFunc("/dead", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "x", http.StatusServiceUnavailable) })
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	ts := httptest.NewServer(mux)
	defer ts.Close()
	if r := Check("http", ts.URL+"/a", "", 5*time.Second, false, false); r.OK || r.Code != 503 {
		t.Fatalf("follow: %+v", r)
	}
	if r := Check("http", ts.URL+"/a", "", 5*time.Second, false, true); !r.OK || r.Code != 302 {
		t.Fatalf("no follow: %+v", r)
	}
	if r := Check("http", ts.URL+"/loop", "", 5*time.Second, false, false); r.OK {
		t.Fatalf("loop: %+v", r)
	}
}
