package server

import "testing"

func TestPingTaskOrder(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	for _, id := range []string{"a", "b", "c", "d"} {
		s.store.D.PingTasks = append(s.store.D.PingTasks, &PingTask{ID: id, Name: id, Host: "192.0.2.1", Method: "tcp", Port: 22, Interval: 30, Public: true})
	}
	s.store.mu.Unlock()
	a, _, _ := login(t, ts, "Desktop", "secret-pass", "")
	if st, m := a.do("POST", "/api/admin/order", map[string][]string{"pings": {"c", "a", "zz", "c"}}); st != 200 || m["pings"] != 2.0 {
		t.Fatalf("order: %d %v", st, m)
	}
	var got string
	for _, p := range s.store.D.PingTasks {
		got += p.ID
	}
	if got != "cabd" { // listed first, the rest keep their order
		t.Fatalf("stored order %q", got)
	}
	_, m := (&client{t: t, ts: ts, ua: "x"}).do("GET", "/api/state", nil)
	pings, _ := m["pings"].([]any)
	got = ""
	for _, p := range pings {
		got += p.(map[string]any)["id"].(string)
	}
	if got != "cabd" {
		t.Fatalf("public state order %q (%v)", got, m["pings"])
	}
}
