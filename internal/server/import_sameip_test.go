package server

import (
	"strings"
	"testing"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// Two pending nodes sharing one NAT IPv4: the shared IPv4 must never claim
// either of them; a unique IPv6 or --name still does.
func TestSharedIPv4NotClaimed(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes,
		&Node{ID: "na", Name: "NAT A", Token: "t-a", GroupID: "default", Pending: true, ClaimIPs: []string{"203.0.113.77", "2001:db8::a"}},
		&Node{ID: "nb", Name: "NAT B", Token: "t-b", GroupID: "default", Pending: true, ClaimIPs: []string{"203.0.113.77", "2001:db8::b"}},
		&Node{ID: "nc", Name: "NAT C", Token: "t-c", GroupID: "default", Pending: true, ClaimIPs: []string{"203.0.113.77"}})
	s.store.mu.Unlock()
	byName := map[string]*Node{}
	for _, n := range s.store.D.Nodes {
		byName[n.Name] = n
	}
	glob := s.store.D.Settings.RegToken
	count := len(s.store.D.Nodes)
	// shared IPv4 only → ambiguous → new node, nothing claimed
	_, w := dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "x1", MachineID: "m-x1", IPv4: "203.0.113.77", Version: "0.2.2"})
	if len(s.store.D.Nodes) != count+1 || w.NodeID == "na" || w.NodeID == "nb" || w.NodeID == "nc" {
		t.Fatalf("shared IPv4 claimed a node: %+v", w)
	}
	// IPv6 is unique → claims exactly that node even though the IPv4 is shared
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "b", MachineID: "m-b", IPv4: "203.0.113.77", IPv6: "2001:db8::b", Version: "0.2.2"})
	if w.NodeID != "nb" || byName["NAT B"].Pending || !byName["NAT A"].Pending {
		t.Fatalf("IPv6 claim: %+v", w)
	}
	// after B is claimed the IPv4 is still shared (by A and C): still never used
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "x2", MachineID: "m-x2", IPv4: "203.0.113.77", Version: "0.2.2"})
	if !byName["NAT A"].Pending || !byName["NAT C"].Pending || w.NodeID == "na" || w.NodeID == "nc" {
		t.Fatalf("shared IPv4 claimed after sibling was claimed: %+v", w)
	}
	// --name still works
	_, w = dialAgent(t, ts, proto.Hello{Token: glob, Hostname: "c", MachineID: "m-c", IPv4: "203.0.113.77", Name: "NAT C", Version: "0.2.2"})
	if w.NodeID != "nc" {
		t.Fatalf("name claim: %+v", w)
	}
}

// The komari import endpoints are gone.
func TestKomariEndpointsRemoved(t *testing.T) {
	_, ts := newTestServer(t)
	ck := adminLogin(t, ts)
	for _, p := range []string{"/api/admin/komari/preview", "/api/admin/komari/import"} {
		if r, _ := adminDo(t, ts, ck, "POST", p, strings.NewReader("{}")); r.StatusCode == 200 {
			t.Fatalf("%s still answers 200", p)
		}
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
