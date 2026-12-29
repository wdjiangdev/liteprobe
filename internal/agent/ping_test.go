package agent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// The server only sends data on connect/config change and pings every 30s;
// the ping handler must extend the read deadline or the session dies one
// timeout after the last data message (the 120s reconnect flap).
func TestPingExtendsReadDeadline(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		// ping well past the client's initial read deadline, then send data
		for i := 0; i < 6; i++ {
			time.Sleep(100 * time.Millisecond)
			if err := c.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)); err != nil {
				return
			}
		}
		c.WriteMessage(websocket.TextMessage, []byte("hello"))
		time.Sleep(200 * time.Millisecond)
	}))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	const timeout = 300 * time.Millisecond
	conn.SetPingHandler(pingHandler(conn, timeout))
	conn.SetReadDeadline(time.Now().Add(timeout))
	start := time.Now()
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read failed after %v (ping did not extend deadline): %v", time.Since(start), err)
	}
	if string(msg) != "hello" || time.Since(start) < 500*time.Millisecond {
		t.Fatalf("msg=%q after %v", msg, time.Since(start))
	}
}
