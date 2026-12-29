package probe

import (
	"testing"
	"time"
)

func TestResolveStaleExpires(t *testing.T) {
	h := "nonexistent.invalid"
	dnsCache.Store(h, dnsEntry{"192.0.2.1", time.Now().Add(-time.Minute)})
	if ip, err := resolve(h); err != nil || ip != "192.0.2.1" {
		t.Fatalf("within grace: %q %v", ip, err)
	}
	dnsCache.Store(h, dnsEntry{"192.0.2.1", time.Now().Add(-dnsStaleGrace - time.Minute)})
	if ip, err := resolve(h); err == nil {
		t.Fatalf("past grace should fail, got %q", ip)
	}
	if _, ok := dnsCache.Load(h); ok {
		t.Fatal("stale entry should be dropped")
	}
}
