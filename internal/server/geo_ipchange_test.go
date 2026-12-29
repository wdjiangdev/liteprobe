package server

import "testing"

func TestGeoResultDroppedWhenIPChanged(t *testing.T) {
	s, _ := newTestServer(t)
	n := &Node{ID: "g1", Name: "g", Token: "tok-g", GroupID: "default"}
	n.Info.IPv4 = "1.1.1.1"
	s.store.D.Nodes = append(s.store.D.Nodes, n)
	old := geoProviders
	t.Cleanup(func() { geoProviders = old })
	calls := 0
	geoProviders = []geoProvider{func(ip string) string {
		calls++
		if ip == "1.1.1.1" {
			// the node moves while the first lookup is in flight
			s.store.mu.Lock()
			n.Info.IPv4 = "8.8.8.8"
			s.store.mu.Unlock()
			return "AU"
		}
		return "US"
	}}
	s.lookupCountry("g1", "1.1.1.1")
	if n.Info.Country != "US" || calls != 2 {
		t.Fatalf("country=%q calls=%d", n.Info.Country, calls)
	}
}
