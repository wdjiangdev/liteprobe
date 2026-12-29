package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// heartbeatHarness wires a client conn to a test server running handler,
// starts the agent read loop (any data message marks the heartbeat seen,
// exactly as session does) and the heartbeat loop with test-scale timings.
func heartbeatHarness(t *testing.T, handler func(*websocket.Conn), enabled bool) (readErr chan error, cancel context.CancelFunc) {
	t.Helper()
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		handler(c)
	}))
	t.Cleanup(srv.Close)

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetPingHandler(pingHandler(conn, agentReadTimeout))

	a := &Agent{conn: conn}
	hb := &heartbeat{}
	hb.seen()
	hb.enabled.Store(enabled)
	ctx, cancel := context.WithCancel(context.Background())
	go a.heartbeatLoop(ctx, conn, 50*time.Millisecond, 200*time.Millisecond, hb)

	readErr = make(chan error, 1)
	go func() {
		for {
			_, _, err := conn.ReadMessage()
			if err != nil {
				readErr <- err
				return
			}
			hb.seen()
		}
	}()
	return readErr, cancel
}

// Half-open: the server (or an intermediary) keeps sending WebSocket ping
// frames but no data ever arrives. WS pings must not count as proof of
// life; the heartbeat timeout has to close the connection so the agent
// reconnects instead of sitting ESTAB forever.
func TestHeartbeatHalfOpenReconnects(t *testing.T) {
	readErr, cancel := heartbeatHarness(t, func(c *websocket.Conn) {
		go func() {
			tk := time.NewTicker(40 * time.Millisecond)
			defer tk.Stop()
			for range tk.C {
				if err := c.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)); err != nil {
					return
				}
			}
		}()
		for { // swallow app pings, never answer
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}, true)
	defer cancel()

	select {
	case <-readErr: // heartbeat closed the conn: session would reconnect
	case <-time.After(2 * time.Second):
		t.Fatal("half-open connection not closed by heartbeat timeout")
	}
}

// Normal: server answers app pings with pongs; the connection must stay
// up well past several heartbeat timeouts.
func TestHeartbeatPongKeepsAlive(t *testing.T) {
	readErr, cancel := heartbeatHarness(t, func(c *websocket.Conn) {
		for {
			_, _, err := c.ReadMessage()
			if err != nil {
				return
			}
			b, _ := proto.Encode(proto.TypePong, nil)
			if err := c.WriteMessage(websocket.TextMessage, b); err != nil {
				return
			}
		}
	}, true)
	defer cancel()

	select {
	case err := <-readErr:
		t.Fatalf("connection dropped despite pongs: %v", err)
	case <-time.After(700 * time.Millisecond): // > 3x the 200ms timeout
	}
}

// Old server: no Welcome.Heartbeat capability, pings go unanswered. The
// heartbeat timeout must not be enforced (no false disconnects); the
// session falls back to the plain read deadline.
func TestHeartbeatOldServerNotEnforced(t *testing.T) {
	readErr, cancel := heartbeatHarness(t, func(c *websocket.Conn) {
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}, false)
	defer cancel()

	select {
	case err := <-readErr:
		t.Fatalf("connection dropped against old server: %v", err)
	case <-time.After(700 * time.Millisecond):
	}
}
