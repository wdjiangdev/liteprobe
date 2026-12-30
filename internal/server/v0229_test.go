package server

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func TestProbeReasonSanitized(t *testing.T) {
	if probeReason("dns", false) != "dns" || probeReason("timeout", false) != "timeout" {
		t.Fatal("known reason dropped")
	}
	if probeReason("dns", true) != "" {
		t.Fatal("a success must carry no reason")
	}
	if probeReason("<b>x</b>", false) != "" || probeReason("connection refused by 10.0.0.1", false) != "" {
		t.Fatal("free text must not reach public pages")
	}
}

// Ping-task results carry the DNS reason into the public state; results
// from older agents (no reason) still show as before.
func TestPingResultReasonInState(t *testing.T) {
	s, _ := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "n1", Name: "N1", Token: "t1", GroupID: "default"}, &Node{ID: "n2", Name: "N2", Token: "t2", GroupID: "default"})
	s.store.D.PingTasks = append(s.store.D.PingTasks, &PingTask{ID: "p1", Name: "P", Host: "nx.example", Sources: []string{"n1", "n2"}, Public: true})
	s.store.mu.Unlock()
	now := time.Now().Unix()
	s.onTaskResults("n1", []proto.TaskResult{{Kind: "ping", ID: "p1", OK: false, Ms: -1, Loss: 100, Err: "dns", At: now}})
	s.onTaskResults("n2", []proto.TaskResult{{Kind: "ping", ID: "p1", OK: false, Ms: -1, Loss: 100, At: now}})
	st := s.publicState(false)
	if len(st.Pings) != 1 {
		t.Fatalf("pings %d", len(st.Pings))
	}
	got := map[string]any{}
	for _, r := range st.Pings[0].Results {
		got[r["node_id"].(string)] = r["err"]
	}
	if got["n1"] != "dns" {
		t.Fatalf("n1 err %v, want dns", got["n1"])
	}
	if got["n2"] != nil {
		t.Fatalf("old-agent result gained a reason: %v", got["n2"])
	}
	// loss history keeps the old meaning: DNS failures count as loss
	s.mu.Lock()
	r := s.pingRes["p1"]["n1"]
	s.mu.Unlock()
	if r == nil || r.Loss != 100 {
		t.Fatal("loss not recorded")
	}
}

// Concurrent deliveries are capped; extra events wait instead of being dropped.
func TestNotifyConcurrencyCapped(t *testing.T) {
	s := alertServer(t)
	oldWaits, oldSend := notifyRetryWaits, sendChannelFn
	t.Cleanup(func() { notifyRetryWaits, sendChannelFn = oldWaits, oldSend })
	notifyRetryWaits = []time.Duration{0}
	var cur, peak, done atomic.Int32
	sendChannelFn = func(ch *Channel, e Event, title, body string) error {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		cur.Add(-1)
		done.Add(1)
		return nil
	}
	as := AlertSettings{Channels: []*Channel{{ID: "a", Name: "A", Type: "webhook", Enabled: true}}}
	const n = 40
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.notifyRetry(as, Event{Key: "k", State: "resolved"}) }()
	}
	wg.Wait()
	if done.Load() != n {
		t.Fatalf("delivered %d of %d", done.Load(), n)
	}
	if p := peak.Load(); p > maxNotifyConcurrent {
		t.Fatalf("peak concurrency %d > %d", p, maxNotifyConcurrent)
	}
}
