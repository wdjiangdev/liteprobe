package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func TestBacklogCapAndRequeue(t *testing.T) {
	a := New(Options{})
	for i := 0; i < maxBacklog+500; i++ {
		a.addResult(proto.TaskResult{Kind: "ping", ID: "p", At: int64(i)})
	}
	if len(a.results) != maxBacklog || a.results[0].At != 500 {
		t.Fatalf("backlog not capped to the newest %d: %d, first %d", maxBacklog, len(a.results), a.results[0].At)
	}
	// not connected: the batch goes back, in order, nothing lost
	if err := a.flushResults(context.Background(), nil); err == nil {
		t.Fatal("flush without a connection must fail")
	}
	if len(a.results) != maxBacklog || a.results[0].At != 500 || a.results[maxBacklog-1].At != maxBacklog+499 {
		t.Fatalf("failed send lost or reordered results: %d", len(a.results))
	}
}

func TestBacklogReplayInBatches(t *testing.T) {
	var mu sync.Mutex
	var frames [][]proto.TaskResult
	var sizes []int
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		c.SetReadLimit(1 << 20)
		for {
			_, b, err := c.ReadMessage()
			if err != nil {
				return
			}
			var env proto.Envelope
			json.Unmarshal(b, &env)
			var res []proto.TaskResult
			json.Unmarshal(env.D, &res)
			mu.Lock()
			frames, sizes = append(frames, res), append(sizes, len(b))
			mu.Unlock()
		}
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	a := New(Options{})
	a.conn = conn
	long := strings.Repeat("x", 1000) // clipped to 300
	for i := 0; i < maxBacklog; i++ {
		a.addResult(proto.TaskResult{Kind: "svc", ID: "s", Err: long, At: int64(i)})
	}
	for len(a.results) > 0 {
		if err := a.flushResults(context.Background(), conn); err != nil {
			t.Fatal(err)
		}
	}
	// a stale connection handle (ended session) cannot write on the current one
	a.addResult(proto.TaskResult{Kind: "svc", ID: "s", At: 9999})
	if err := a.flushResults(context.Background(), &websocket.Conn{}); err == nil || len(a.results) != 1 {
		t.Fatal("old session wrote on the current connection")
	}
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	total, next := 0, int64(0)
	for i, f := range frames {
		if len(f) > batchMax || sizes[i] > batchMaxBytes {
			t.Fatalf("frame %d too big: %d results, %d bytes", i, len(f), sizes[i])
		}
		for _, r := range f {
			if r.At != next || len(r.Err) > 300 {
				t.Fatalf("out of order or unclipped: at %d want %d", r.At, next)
			}
			next++
		}
		total += len(f)
	}
	if total != maxBacklog {
		t.Fatalf("replayed %d of %d", total, maxBacklog)
	}
}
