package probe

import (
	"fmt"
	"testing"
	"time"
)

func clearDNSCache(t *testing.T) {
	t.Helper()
	dnsCache.Range(func(k, _ any) bool { dnsCache.Delete(k); return true })
	dnsCacheN.Store(0)
	t.Cleanup(func() {
		dnsCache.Range(func(k, _ any) bool { dnsCache.Delete(k); return true })
		dnsCacheN.Store(0)
	})
}

func TestDNSCacheCapEvictsExpiredFirst(t *testing.T) {
	clearDNSCache(t)
	old := dnsCacheMax
	dnsCacheMax = 3
	t.Cleanup(func() { dnsCacheMax = old })

	past := time.Now().Add(-dnsStaleGrace - time.Minute)
	dnsCachePut("expired.example", dnsEntry{"192.0.2.1", past})
	dnsCachePut("fresh1.example", dnsEntry{"192.0.2.2", time.Now().Add(time.Minute)})
	dnsCachePut("fresh2.example", dnsEntry{"192.0.2.3", time.Now().Add(time.Minute)})
	dnsCachePut("new.example", dnsEntry{"192.0.2.4", time.Now().Add(time.Minute)})

	if _, ok := dnsCache.Load("expired.example"); ok {
		t.Fatal("expired entry should be evicted first")
	}
	for _, h := range []string{"fresh1.example", "fresh2.example", "new.example"} {
		if _, ok := dnsCache.Load(h); !ok {
			t.Fatalf("%s should survive", h)
		}
	}
	if n := dnsCacheN.Load(); n != 3 {
		t.Fatalf("count %d, want 3", n)
	}
}

func TestDNSCacheCapClearsWhenAllFresh(t *testing.T) {
	clearDNSCache(t)
	old := dnsCacheMax
	dnsCacheMax = 4
	t.Cleanup(func() { dnsCacheMax = old })

	for i := 0; i < 20; i++ {
		dnsCachePut(fmt.Sprintf("h%d.example", i), dnsEntry{"192.0.2.1", time.Now().Add(time.Minute)})
		if n := dnsCacheN.Load(); n > int64(dnsCacheMax) {
			t.Fatalf("count %d exceeds cap %d after put %d", n, dnsCacheMax, i)
		}
	}
	if _, ok := dnsCache.Load("h19.example"); !ok {
		t.Fatal("newest entry should be present")
	}
	// refreshing an existing host does not grow the count
	before := dnsCacheN.Load()
	dnsCachePut("h19.example", dnsEntry{"192.0.2.9", time.Now().Add(2 * time.Minute)})
	if dnsCacheN.Load() != before {
		t.Fatalf("refresh changed count %d -> %d", before, dnsCacheN.Load())
	}
	if v, _ := dnsCache.Load("h19.example"); v.(dnsEntry).ip != "192.0.2.9" {
		t.Fatal("refresh did not update entry")
	}
}
