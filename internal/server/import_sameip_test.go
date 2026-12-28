package server

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// Two komari machines behind one NAT IPv4 must be imported as two nodes, and
// the shared IPv4 must never claim either of them.
func TestImportSharedIPv4NotMergedNorClaimed(t *testing.T) {
	s, ts := newTestServer(t)
	ck := adminLogin(t, ts)
	items := []ImportItem{
		{UUID: "uuid-a", Name: "NAT A", IPs: []string{"203.0.113.77", "2001:db8::a"}, Mode: "sum", Currency: "USD"},
		{UUID: "uuid-b", Name: "NAT B", IPs: []string{"203.0.113.77", "2001:db8::b"}, Mode: "sum", Currency: "USD"},
		{UUID: "uuid-c", Name: "NAT C", IPs: []string{"203.0.113.77"}, Mode: "sum", Currency: "USD"},
		{UUID: "uuid-a", Name: "NAT A again", IPs: []string{"198.51.100.1"}, Mode: "sum", Currency: "USD"}, // same uuid twice in one batch
	}
	req, _ := json.Marshal(map[string]any{"items": items, "dup": "merge"})
	r, body := adminDo(t, ts, ck, "POST", "/api/admin/komari/import", bytes.NewReader(req))
	var ir struct{ Result ImportResult }
	json.Unmarshal(body, &ir)
	if r.StatusCode != 200 || ir.Result.Created != 3 || ir.Result.Merged != 0 || ir.Result.Skipped != 1 {
		t.Fatalf("import: %d %s", r.StatusCode, body)
	}
	byName := map[string]*Node{}
	for _, n := range s.store.D.Nodes {
		byName[n.Name] = n
	}
	for _, nm := range []string{"NAT A", "NAT B", "NAT C"} {
		if byName[nm] == nil || !byName[nm].Pending {
			t.Fatalf("%s not imported as pending: %+v", nm, byName)
		}
	}
	glob := s.store.D.Settings.RegToken
	count := len(s.store.D.Nodes)
	// shared IPv4 only → ambiguous → new node, nothing claimed
	_, w := dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "x1", MachineID: "m-x1", IPv4: "203.0.113.77", Version: "0.2.1"})
	if len(s.store.D.Nodes) != count+1 || w.NodeID == byName["NAT A"].ID || w.NodeID == byName["NAT B"].ID || w.NodeID == byName["NAT C"].ID {
		t.Fatalf("shared IPv4 claimed a node: %+v", w)
	}
	// IPv6 is unique → claims exactly that node even though the IPv4 is shared
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "b", MachineID: "m-b", IPv4: "203.0.113.77", IPv6: "2001:db8::b", Version: "0.2.1"})
	if w.NodeID != byName["NAT B"].ID || byName["NAT B"].Pending || !byName["NAT A"].Pending {
		t.Fatalf("IPv6 claim: %+v", w)
	}
	// after B is claimed the IPv4 is still shared (by A and C): still never used
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "x2", MachineID: "m-x2", IPv4: "203.0.113.77", Version: "0.2.1"})
	if !byName["NAT A"].Pending || !byName["NAT C"].Pending || w.NodeID == byName["NAT A"].ID || w.NodeID == byName["NAT C"].ID {
		t.Fatalf("shared IPv4 claimed after sibling was claimed: %+v", w)
	}
	// --name still works
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "c", MachineID: "m-c", IPv4: "203.0.113.77", Name: "NAT C", Version: "0.2.1"})
	if w.NodeID != byName["NAT C"].ID {
		t.Fatalf("name claim: %+v", w)
	}
	// re-importing merges by uuid (not by the shared IP) and keeps three nodes
	req, _ = json.Marshal(map[string]any{"items": items[:3], "dup": "merge"})
	_, body = adminDo(t, ts, ck, "POST", "/api/admin/komari/import", bytes.NewReader(req))
	json.Unmarshal(body, &ir)
	if ir.Result.Created != 0 || ir.Result.Merged != 3 {
		t.Fatalf("re-import: %s", body)
	}
}

// A pending node whose only claim IP is already reported by a connected node
// (e.g. its NAT sibling) is not claimed by that IP.
func TestClaimSkipsIPOfConnectedNode(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes,
		&Node{ID: "live", Name: "Live", Token: "t-live", GroupID: "default", Info: NodeInfo{IPv4: "198.51.100.9", LastSeen: 1}},
		&Node{ID: "pend", Name: "Pend", Token: "t-pend", GroupID: "default", Pending: true, ClaimIPs: []string{"198.51.100.9"}})
	s.store.mu.Unlock()
	_, w := dialAgent(t, ts, proto.Hello{Token: s.store.D.Settings.RegToken, Hostname: "z", MachineID: "m-z", IPv4: "198.51.100.9", Version: "0.2.1"})
	if w.NodeID == "pend" {
		t.Fatal("claimed via an IP a connected node already uses")
	}
}
