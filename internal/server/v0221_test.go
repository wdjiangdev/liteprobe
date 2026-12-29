package server

import (
	"net/http/httptest"
	"testing"
)

// v0.2.21 (review batch 3, robustness): password-verifying admin ops are
// rate-limited per IP like login.
func TestSensitiveOpsRateLimited(t *testing.T) {
	s := &Server{sens: newLoginLimiter()}
	for i := 0; i < loginMaxFails; i++ {
		r := httptest.NewRequest("POST", "/api/password", nil)
		r.RemoteAddr = "203.0.113.9:1234"
		w := httptest.NewRecorder()
		if !s.sensitiveOK(w, r) {
			t.Fatalf("attempt %d refused early", i)
		}
		s.sensitiveDone(r, true)
	}
	r := httptest.NewRequest("POST", "/api/password", nil)
	r.RemoteAddr = "203.0.113.9:1234"
	w := httptest.NewRecorder()
	if s.sensitiveOK(w, r) {
		t.Fatal("6th failed attempt not rate-limited")
	}
	if w.Code != 429 {
		t.Fatalf("want 429, got %d", w.Code)
	}
	// a different IP is unaffected
	r2 := httptest.NewRequest("POST", "/api/password", nil)
	r2.RemoteAddr = "203.0.113.10:1234"
	if !s.sensitiveOK(httptest.NewRecorder(), r2) {
		t.Fatal("other IP wrongly limited")
	}
}
