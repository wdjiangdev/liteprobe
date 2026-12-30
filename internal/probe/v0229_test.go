package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// Concurrent resolves of one uncached host share a single lookup.
func TestResolveSingleflight(t *testing.T) {
	clearDNSCache(t)
	old := lookupIPAddr
	t.Cleanup(func() { lookupIPAddr = old })
	var calls atomic.Int32
	release := make(chan struct{})
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		calls.Add(1)
		<-release
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.7")}}, nil
	}
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ip, err := resolve("sf.example")
			if err == nil && ip != "192.0.2.7" {
				err = fmt.Errorf("got %s", ip)
			}
			errs <- err
		}()
	}
	time.Sleep(50 * time.Millisecond) // let every goroutine join the in-flight call
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if c := calls.Load(); c != 1 {
		t.Fatalf("lookups = %d, want 1", c)
	}
	inflightMu.Lock()
	left := len(inflight)
	inflightMu.Unlock()
	if left != 0 {
		t.Fatalf("%d in-flight entries leaked", left)
	}
}

// A failed lookup is a *DNSError, classified as "dns".
func TestResolveFailureIsDNSError(t *testing.T) {
	clearDNSCache(t)
	old := lookupIPAddr
	t.Cleanup(func() { lookupIPAddr = old })
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	_, err := TCPPing("nx.example", 80, time.Second)
	var de *DNSError
	if !errors.As(err, &de) || ErrReason(err) != ReasonDNS {
		t.Fatalf("err %v (reason %q), want dns", err, ErrReason(err))
	}
	if _, err := Ping("icmp", "nx.example", 80, time.Second); ErrReason(err) != ReasonDNS {
		t.Fatalf("icmp: err %v, want dns", err)
	}
}

func TestErrReason(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{&DNSError{errors.New("x")}, ReasonDNS},
		{os.ErrDeadlineExceeded, ReasonTimeout},
		{&net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, ReasonTimeout},
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, ReasonRefused},
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}, ReasonUnreachable},
		{errors.New("weird"), ReasonError},
	}
	for _, c := range cases {
		if got := ErrReason(c.err); got != c.want {
			t.Errorf("ErrReason(%v) = %q, want %q", c.err, got, c.want)
		}
		if c.want != "" && !ValidReason(c.want) {
			t.Errorf("%q not valid", c.want)
		}
	}
	if ValidReason("<script>") || ValidReason("") {
		t.Fatal("unknown reason accepted")
	}
}

// A refused TCP connect is reported as refused, not dns/timeout.
func TestTCPPingRefusedReason(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	_, err = TCPPing("127.0.0.1", port, time.Second)
	if r := ErrReason(err); r != ReasonRefused {
		t.Fatalf("reason %q (%v), want refused", r, err)
	}
}

func TestWindowLastReason(t *testing.T) {
	w := NewWindow(4)
	w.AddResult(-1, ReasonDNS)
	if w.LastReason() != ReasonDNS {
		t.Fatal("reason not kept")
	}
	w.AddResult(12, ReasonDNS) // a success never carries a reason
	if w.LastReason() != "" {
		t.Fatal("success kept a reason")
	}
	w.Add(-1)
	if w.LastReason() != "" {
		t.Fatal("Add without reason should leave it empty")
	}
	if _, _, loss, _ := w.Stats(); loss != float64(2)*100/3 {
		t.Fatalf("loss %v: DNS failures still count as loss", loss)
	}
}

// Raw sockets must check the Echo ID; datagram sockets (kernel-rewritten
// ID) must not.
func TestEchoReplyMatches(t *testing.T) {
	const id, seq = 0x1234, 7
	reply := func(typ icmp.Type, rid, rseq int) *icmp.Message {
		return &icmp.Message{Type: typ, Body: &icmp.Echo{ID: rid, Seq: rseq}}
	}
	cases := []struct {
		name string
		m    *icmp.Message
		nw   string
		want bool
	}{
		{"raw v4 ok", reply(ipv4.ICMPTypeEchoReply, id, seq), "ip4:icmp", true},
		{"raw v4 foreign id", reply(ipv4.ICMPTypeEchoReply, id+1, seq), "ip4:icmp", false},
		{"raw v6 foreign id", reply(ipv6.ICMPTypeEchoReply, id+1, seq), "ip6:ipv6-icmp", false},
		{"raw v6 ok", reply(ipv6.ICMPTypeEchoReply, id, seq), "ip6:ipv6-icmp", true},
		{"udp4 rewritten id", reply(ipv4.ICMPTypeEchoReply, 999, seq), "udp4", true},
		{"udp6 rewritten id", reply(ipv6.ICMPTypeEchoReply, 999, seq), "udp6", true},
		{"wrong seq", reply(ipv4.ICMPTypeEchoReply, id, seq+1), "ip4:icmp", false},
		{"udp wrong seq", reply(ipv4.ICMPTypeEchoReply, id, seq+1), "udp4", false},
		{"request not reply", reply(ipv4.ICMPTypeEcho, id, seq), "ip4:icmp", false},
	}
	for _, c := range cases {
		if got := echoReplyMatches(c.m, c.nw, id, seq); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// Concurrent puts of distinct hosts never push the count past the cap and
// the count always equals the real number of entries.
func TestDNSCacheConcurrentCap(t *testing.T) {
	clearDNSCache(t)
	old := dnsCacheMax
	dnsCacheMax = 8
	t.Cleanup(func() { dnsCacheMax = old })
	var wg sync.WaitGroup
	var over atomic.Bool
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				dnsCachePut(fmt.Sprintf("g%d-%d.example", g, i), dnsEntry{"192.0.2.1", time.Now().Add(time.Minute)})
				if dnsCacheN.Load() > int64(dnsCacheMax) {
					over.Store(true)
				}
				if i%7 == 0 {
					dnsCacheDrop(fmt.Sprintf("g%d-%d.example", g, i))
				}
			}
		}(g)
	}
	wg.Wait()
	if over.Load() {
		t.Fatal("count exceeded the cap")
	}
	cnt := 0
	dnsCache.Range(func(_, _ any) bool { cnt++; return true })
	if int64(cnt) != dnsCacheN.Load() || cnt > dnsCacheMax {
		t.Fatalf("count %d, entries %d, cap %d", dnsCacheN.Load(), cnt, dnsCacheMax)
	}
}
