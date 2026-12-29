package server

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// Deleting a connected node closes its connection, drops its runtime state,
// and later reports from the dead connection must not rebuild its history.
func TestDeleteConnectedNodePurgesRuntime(t *testing.T) {
	s, ts := newTestServer(t)
	reg := s.store.D.Groups[0].RegToken
	c, w := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "victim", MachineID: "m-victim", Version: "0.2.18"})
	readEnv(t, c) // config
	id := w.NodeID

	// same sequence as handleNodeDelete
	s.store.mu.Lock()
	var keep []*Node
	for _, n := range s.store.D.Nodes {
		if n.ID != id {
			keep = append(keep, n)
		}
	}
	s.store.D.Nodes = keep
	s.store.unlinkNodeLocked(id)
	s.store.mu.Unlock()
	s.purgeNode(id)

	s.mu.Lock()
	_, rtLeft := s.rt[id]
	s.mu.Unlock()
	if rtLeft {
		t.Fatal("rt entry left behind after node deletion")
	}
	// server must have closed the agent connection
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if _, _, err := c.ReadMessage(); err != nil {
			break
		}
	}
	// a report/result arriving for the deleted node writes no history
	s.onReport(id, &proto.Report{CPU: 50, MemTotal: 100, MemUsed: 50})
	s.onTaskResults(id, []proto.TaskResult{{ID: "x", OK: true, At: time.Now().Unix()}})
	if keys := s.hist.Keys("n:" + id + ":"); len(keys) != 0 {
		t.Fatalf("deleted node history rebuilt: %v", keys)
	}
}

// Agents handshaking while their node is deleted/recreated (or data is
// swapped by a backup restore) must never panic, and no zombie runtime
// entry for a deleted node may survive.
func TestHandshakeVsDeleteRestoreRace(t *testing.T) {
	s, ts := newTestServer(t)
	reg := s.store.D.Groups[0].RegToken
	_, w := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "racer", MachineID: "m-racer", Version: "0.2.18"})
	id, tok := w.NodeID, w.NodeToken
	if tok == "" {
		t.Fatal("no node token issued")
	}
	// a backup of the current data, restored repeatedly below
	data, hist, err := s.snapshot(true)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteBackup(&buf, "0.2.18", data, hist); err != nil {
		t.Fatal(err)
	}
	backupBytes := buf.Bytes()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/agent"
	var wg sync.WaitGroup
	stop := make(chan struct{})
	// reconnect storm with the node token
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				c, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
				if err != nil {
					continue
				}
				b, _ := proto.Encode(proto.TypeHello, proto.Hello{Token: tok, Hostname: "racer", MachineID: "m-racer", Version: "0.2.18"})
				c.WriteMessage(websocket.TextMessage, b)
				c.SetReadDeadline(time.Now().Add(2 * time.Second))
				c.ReadMessage() // welcome or error or close: all fine, panic is not
				rb, _ := proto.Encode(proto.TypeReport, proto.Report{CPU: 1, MemTotal: 10, MemUsed: 1})
				c.WriteMessage(websocket.TextMessage, rb)
				c.Close()
			}
		}()
	}
	// delete + recreate the node, and restore the backup, in a loop
	for i := 0; i < 30; i++ {
		s.store.mu.Lock()
		var keep []*Node
		for _, n := range s.store.D.Nodes {
			if n.ID != id {
				keep = append(keep, n)
			}
		}
		s.store.D.Nodes = keep
		s.store.unlinkNodeLocked(id)
		s.store.mu.Unlock()
		s.purgeNode(id)

		b, err := ReadBackup(bytes.NewReader(backupBytes))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.restoreLive(b); err != nil {
			t.Fatalf("restore %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()

	// final state: node exists (restored), and after a last delete no
	// runtime entry or history for it may remain
	s.store.mu.Lock()
	var keep []*Node
	for _, n := range s.store.D.Nodes {
		if n.ID != id {
			keep = append(keep, n)
		}
	}
	s.store.D.Nodes = keep
	s.store.unlinkNodeLocked(id)
	s.store.mu.Unlock()
	s.purgeNode(id)
	// give any in-flight handshake a moment to hit the abort path
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		_, rtLeft := s.rt[id]
		s.mu.Unlock()
		if !rtLeft {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("zombie rt entry for deleted node survived")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if keys := s.hist.Keys("n:" + id + ":"); len(keys) != 0 {
		// history from before the final delete is purged by purgeNode; a
		// zombie report after it would have rebuilt these
		fmt.Printf("history keys after final delete: %v\n", keys)
		t.Fatalf("deleted node history rebuilt: %v", keys)
	}
}
