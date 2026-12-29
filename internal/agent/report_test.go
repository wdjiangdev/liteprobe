package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A report write failure must tear the session down (close conn so the
// read loop errors into reconnect), not silently stop reporting while
// the agent believes it is still connected.
func TestReportWriteFailureClosesSession(t *testing.T) {
	up := websocket.Upgrader{}
	serverClosed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				serverClosed <- struct{}{}
				return
			}
		}
	}))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	sessionConn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sessionConn.Close()
	// A different current connection makes sendOn(sessionConn) fail
	// deterministically ("not connected"), standing in for a write error.
	otherConn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer otherConn.Close()

	a := &Agent{
		col:      NewCollector(t.TempDir(), t.TempDir()),
		conn:     otherConn,
		interval: 1,
		runners:  map[string]*runner{},
	}
	done := make(chan struct{})
	go func() {
		a.reportLoop(context.Background(), sessionConn)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("reportLoop did not return after write failure")
	}
	select {
	case <-serverClosed: // session conn was closed, read side would reconnect
	case <-time.After(2 * time.Second):
		t.Fatal("session connection not closed after report write failure")
	}
}
