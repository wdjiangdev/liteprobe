package server

import (
	"strings"
	"testing"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// Two pending nodes sharing one NAT IPv4: the shared IPv4 must never claim
// either of them; a unique source IPv6 or --name+claim code still does.
// Since v0.2.18 only the connection source address counts — the addresses
// an agent reports about itself are never used for claiming.
func TestSharedIPv4NotClaimed(t *testing.T) {
	s, _ := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes,
		&Node{ID: "na", Name: "NAT A", Token: "t-a", GroupID: "default", Pending: true, ClaimIPs: []string{"203.0.113.77", "2001:db8::a"}, ClaimCode: "code-a"},
		&Node{ID: "nb", Name: "NAT B", Token: "t-b", GroupID: "default", Pending: true, ClaimIPs: []string{"203.0.113.77", "2001:db8::b"}, ClaimCode: "code-b"},
		&Node{ID: "nc", Name: "NAT C", Token: "t-c", GroupID: "default", Pending: true, ClaimIPs: []string{"203.0.113.77"}, ClaimCode: "code-c"})
	s.store.mu.Unlock()
	byName := map[string]*Node{}
	for _, n := range s.store.D.Nodes {
		byName[n.Name] = n
	}
	glob := s.store.D.Settings.RegToken
	count := len(s.store.D.Nodes)
	auth := func(h proto.Hello, remote string) *Node {
		h.Token = glob
		h.Version = "0.2.18"
		n, _, why := s.authAgent(h, remote)
		if n == nil {
			t.Fatalf("auth failed: %s", why)
		}
		return n
	}
	// shared source IPv4 only → ambiguous → new node, nothing claimed
	if n := auth(proto.Hello{Hostname: "x1", MachineID: "m-x1"}, "203.0.113.77"); n.ID == "na" || n.ID == "nb" || n.ID == "nc" || len(s.store.D.Nodes) != count+1 {
		t.Fatalf("shared IPv4 claimed a node: %+v", n)
	}
	// self-reported IPs never claim, even a unique one
	if n := auth(proto.Hello{Hostname: "spoof", MachineID: "m-spoof", IPv4: "203.0.113.77", IPv6: "2001:db8::b"}, "198.51.100.1"); n.ID == "nb" || !byName["NAT B"].Pending {
		t.Fatalf("self-reported IP claimed a node: %+v", n)
	}
	// unique source IPv6 → claims exactly that node even though the IPv4 is shared
	if n := auth(proto.Hello{Hostname: "b", MachineID: "m-b"}, "2001:db8::b"); n.ID != "nb" || byName["NAT B"].Pending || !byName["NAT A"].Pending {
		t.Fatalf("source IPv6 claim: %+v", n)
	}
	if byName["NAT B"].ClaimCode != "" {
		t.Fatal("claim code not cleared after claim")
	}
	// after B is claimed the IPv4 is still shared (by A and C): still never used
	if n := auth(proto.Hello{Hostname: "x2", MachineID: "m-x2"}, "203.0.113.77"); !byName["NAT A"].Pending || !byName["NAT C"].Pending || n.ID == "na" || n.ID == "nc" {
		t.Fatalf("shared IPv4 claimed after sibling was claimed: %+v", n)
	}
	// --name alone no longer claims; the one-time code is required
	if n := auth(proto.Hello{Hostname: "c", MachineID: "m-c", Name: "NAT C"}, "198.51.100.2"); n.ID == "nc" || !byName["NAT C"].Pending {
		t.Fatalf("name-only claim: %+v", n)
	}
	if n := auth(proto.Hello{Hostname: "c", MachineID: "m-c2", Name: "NAT C", ClaimCode: "wrong"}, "198.51.100.2"); n.ID == "nc" || !byName["NAT C"].Pending {
		t.Fatalf("wrong claim code claimed: %+v", n)
	}
	if n := auth(proto.Hello{Hostname: "c", MachineID: "m-c3", Name: "NAT C", ClaimCode: "code-c"}, "198.51.100.2"); n.ID != "nc" || byName["NAT C"].Pending || byName["NAT C"].ClaimCode != "" {
		t.Fatalf("name+code claim: %+v", n)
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
// (e.g. its NAT sibling) is not claimed by that IP, even from that source.
func TestClaimSkipsIPOfConnectedNode(t *testing.T) {
	s, _ := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Nodes = append(s.store.D.Nodes,
		&Node{ID: "live", Name: "Live", Token: "t-live", GroupID: "default", Info: NodeInfo{IPv4: "198.51.100.9", LastSeen: 1}},
		&Node{ID: "pend", Name: "Pend", Token: "t-pend", GroupID: "default", Pending: true, ClaimIPs: []string{"198.51.100.9"}, ClaimCode: "code-p"})
	s.store.mu.Unlock()
	n, _, _ := s.authAgent(proto.Hello{Token: s.store.D.Settings.RegToken, Hostname: "z", MachineID: "m-z", Version: "0.2.18"}, "198.51.100.9")
	if n == nil || n.ID == "pend" {
		t.Fatal("claimed via an IP a connected node already uses")
	}
}

// A self-reported machine id no longer claims a pending node, and a group
// registration token cannot claim another group's pending node.
func TestPendingClaimMachineIDAndGroupScope(t *testing.T) {
	s, _ := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Groups = append(s.store.D.Groups, &Group{ID: "g2", Name: "G2", RegToken: "reg-g2"})
	s.store.D.Nodes = append(s.store.D.Nodes,
		&Node{ID: "pend", Name: "Pend", Token: "t-pend", GroupID: "g2", Pending: true,
			ClaimIPs: []string{"203.0.113.9"}, ClaimCode: "code-p", Info: NodeInfo{MachineID: "m-pend"}})
	s.store.mu.Unlock()
	pend := s.store.node("pend")
	glob := s.store.D.Settings.RegToken
	// machine id alone: no claim, a fresh node is created instead
	if n, _, _ := s.authAgent(proto.Hello{Token: glob, Hostname: "evil", MachineID: "m-pend", Version: "0.2.18"}, "198.51.100.7"); n == nil || n.ID == "pend" || !pend.Pending {
		t.Fatalf("machine id claimed pending node: %+v", n)
	}
	// default-group token cannot claim g2's pending node by source IP or name+code
	defTok := s.store.D.Groups[0].RegToken
	if defTok == glob {
		t.Skip("default group token is the global token in this fixture")
	}
	if n, _, _ := s.authAgent(proto.Hello{Token: defTok, Hostname: "evil2", MachineID: "m-e2", Version: "0.2.18"}, "203.0.113.9"); n == nil || n.ID == "pend" || !pend.Pending {
		t.Fatalf("group token claimed other group's node by IP: %+v", n)
	}
	if n, _, _ := s.authAgent(proto.Hello{Token: defTok, Hostname: "evil3", MachineID: "m-e3", Name: "Pend", ClaimCode: "code-p", Version: "0.2.18"}, "198.51.100.8"); n == nil || n.ID == "pend" || !pend.Pending {
		t.Fatalf("group token claimed other group's node by name+code: %+v", n)
	}
	// its own group's token claims it by source IP
	if n, tok, _ := s.authAgent(proto.Hello{Token: "reg-g2", Hostname: "real", MachineID: "m-real", Version: "0.2.18"}, "203.0.113.9"); n == nil || n.ID != "pend" || pend.Pending || tok != "t-pend" {
		t.Fatalf("own-group source IP claim: %+v tok=%q", n, tok)
	}
}
