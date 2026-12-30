// Package probe holds latency probes (TCP connect / ICMP echo), a rolling
// loss window, and HTTP/TCP service checks, shared by server and agent.
package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

type dnsEntry struct {
	ip  string
	exp time.Time
}

var dnsCache sync.Map

// dnsCacheMax bounds the cache: probe targets are operator-configured, but a
// long-lived process must not accumulate entries without limit.
var dnsCacheMax = 1024

var dnsCacheN atomic.Int64

// dnsMu serialises writers so the count and the map change together and the
// cap is never overshot by concurrent puts; readers stay lock-free.
var dnsMu sync.Mutex

// dnsCachePut stores an entry, evicting expired entries (then everything)
// when the cache is at capacity. Existing hosts just refresh in place.
func dnsCachePut(host string, e dnsEntry) {
	dnsMu.Lock()
	defer dnsMu.Unlock()
	if _, ok := dnsCache.Load(host); ok {
		dnsCache.Store(host, e)
		return
	}
	if dnsCacheN.Load() >= int64(dnsCacheMax) {
		now := time.Now()
		dnsCache.Range(func(k, v any) bool {
			if now.After(v.(dnsEntry).exp.Add(dnsStaleGrace)) {
				if _, loaded := dnsCache.LoadAndDelete(k); loaded {
					dnsCacheN.Add(-1)
				}
			}
			return true
		})
	}
	if dnsCacheN.Load() >= int64(dnsCacheMax) {
		dnsCache.Range(func(k, _ any) bool {
			dnsCache.Delete(k)
			return true
		})
		dnsCacheN.Store(0)
	}
	dnsCache.Store(host, e)
	dnsCacheN.Add(1)
}

func dnsCacheDrop(host string) {
	dnsMu.Lock()
	defer dnsMu.Unlock()
	if _, loaded := dnsCache.LoadAndDelete(host); loaded && dnsCacheN.Load() > 0 {
		dnsCacheN.Add(-1)
	}
}

// dnsStaleGrace is how long past its expiry a cached answer may still be used
// while lookups fail; after that the host is reported as unresolvable instead
// of probing an address that may no longer belong to it.
var dnsStaleGrace = 30 * time.Minute

// DNSError marks a probe that failed because the target name did not
// resolve, so it can be told apart from a timeout or a refused connection.
type DNSError struct{ Err error }

func (e *DNSError) Error() string { return "dns: " + e.Err.Error() }
func (e *DNSError) Unwrap() error { return e.Err }

// lookupIPAddr is the resolver call (a variable so tests can count calls).
var lookupIPAddr = net.DefaultResolver.LookupIPAddr

// inflight merges concurrent lookups of one host into a single query (a
// tiny singleflight, to avoid a new dependency).
type dnsCall struct {
	done chan struct{}
	ips  []net.IPAddr
	err  error
}

var (
	inflightMu sync.Mutex
	inflight   = map[string]*dnsCall{}
)

func lookupShared(host string) ([]net.IPAddr, error) {
	inflightMu.Lock()
	if c, ok := inflight[host]; ok {
		inflightMu.Unlock()
		<-c.done
		return c.ips, c.err
	}
	c := &dnsCall{done: make(chan struct{})}
	inflight[host] = c
	inflightMu.Unlock()
	func() {
		defer func() { // never leave waiters hanging, even on panic
			inflightMu.Lock()
			delete(inflight, host)
			inflightMu.Unlock()
			close(c.done)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c.ips, c.err = lookupIPAddr(ctx, host)
	}()
	return c.ips, c.err
}

// resolve caches lookups for 5 minutes so that probes measure the network
// round trip, not resolver latency. Failures are returned as *DNSError.
func resolve(host string) (string, error) {
	if net.ParseIP(host) != nil {
		return host, nil
	}
	if v, ok := dnsCache.Load(host); ok && time.Now().Before(v.(dnsEntry).exp) {
		return v.(dnsEntry).ip, nil
	}
	ips, err := lookupShared(host)
	if err != nil || len(ips) == 0 {
		if v, ok := dnsCache.Load(host); ok { // a stale answer, for a while only
			if time.Now().Before(v.(dnsEntry).exp.Add(dnsStaleGrace)) {
				return v.(dnsEntry).ip, nil
			}
			dnsCacheDrop(host)
		}
		if err == nil {
			err = errors.New("no address")
		}
		return "", &DNSError{err}
	}
	ip := ips[0].IP
	for _, a := range ips { // prefer IPv4 like the default targets
		if a.IP.To4() != nil {
			ip = a.IP
			break
		}
	}
	dnsCachePut(host, dnsEntry{ip.String(), time.Now().Add(5 * time.Minute)})
	return ip.String(), nil
}

// Failure reasons carried in probe results (proto NetStat.Err / TaskResult.Err).
const (
	ReasonDNS         = "dns"
	ReasonTimeout     = "timeout"
	ReasonRefused     = "refused"
	ReasonUnreachable = "unreachable"
	ReasonError       = "error"
)

// ValidReason reports whether r is one of the reason codes above.
func ValidReason(r string) bool {
	switch r {
	case ReasonDNS, ReasonTimeout, ReasonRefused, ReasonUnreachable, ReasonError:
		return true
	}
	return false
}

// ErrReason classifies a probe error into a short reason code ("" for nil).
func ErrReason(err error) string {
	if err == nil {
		return ""
	}
	var de *DNSError
	if errors.As(err, &de) {
		return ReasonDNS
	}
	var ne net.Error
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &ne) && ne.Timeout()) || err.Error() == "timeout" {
		return ReasonTimeout
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return ReasonRefused
	}
	if errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
		return ReasonUnreachable
	}
	return ReasonError
}

// TCPPing measures TCP connect time (DNS resolved beforehand and cached).
func TCPPing(host string, port int, timeout time.Duration) (time.Duration, error) {
	ip, err := resolve(host)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, fmt.Sprint(port)), timeout)
	if err != nil {
		return 0, err
	}
	d := time.Since(start)
	c.Close()
	return d, nil
}

var icmpSeq uint32
var icmpMu sync.Mutex

// ICMPPing sends one echo request. It tries an unprivileged datagram socket
// first (needs net.ipv4.ping_group_range) and falls back to a raw socket (root).
func ICMPPing(host string, timeout time.Duration) (time.Duration, error) {
	ip, err := resolve(host)
	if err != nil {
		return 0, err
	}
	ipa := &net.IPAddr{IP: net.ParseIP(ip)}
	v6 := ipa.IP.To4() == nil
	icmpMu.Lock()
	icmpSeq++
	seq := int(icmpSeq & 0xffff)
	icmpMu.Unlock()
	var typ icmp.Type = ipv4.ICMPTypeEcho
	proto := 1
	nets := []string{"udp4", "ip4:icmp"}
	if v6 {
		typ, proto, nets = ipv6.ICMPTypeEchoRequest, 58, []string{"udp6", "ip6:ipv6-icmp"}
	}
	var lastErr error
	for _, nw := range nets {
		conn, err := icmp.ListenPacket(nw, "")
		if err != nil {
			lastErr = err
			continue
		}
		d, err := icmpOnce(conn, nw, ipa, typ, proto, seq, timeout)
		conn.Close()
		return d, err
	}
	return 0, lastErr
}

func icmpOnce(conn *icmp.PacketConn, nw string, ipa *net.IPAddr, typ icmp.Type, proto, seq int, timeout time.Duration) (time.Duration, error) {
	id := os.Getpid() & 0xffff
	msg := icmp.Message{Type: typ, Body: &icmp.Echo{ID: id, Seq: seq, Data: []byte("liteprobe")}}
	b, _ := msg.Marshal(nil)
	var dst net.Addr = ipa
	if strings.HasPrefix(nw, "udp") {
		dst = &net.UDPAddr{IP: ipa.IP, Zone: ipa.Zone}
	}
	start := time.Now()
	if _, err := conn.WriteTo(b, dst); err != nil {
		return 0, err
	}
	deadline := start.Add(timeout)
	conn.SetReadDeadline(deadline)
	buf := make([]byte, 1500)
	for {
		n, peer, err := conn.ReadFrom(buf)
		if err != nil {
			return 0, err
		}
		// Only the target itself may answer: a forged reply from another
		// host must not fake latency/loss numbers.
		if pa, ok := peer.(*net.IPAddr); ok && !pa.IP.Equal(ipa.IP) {
			continue
		}
		if pa, ok := peer.(*net.UDPAddr); ok && !pa.IP.Equal(ipa.IP) {
			continue
		}
		rm, err := icmp.ParseMessage(proto, buf[:n])
		if err != nil {
			continue
		}
		if echoReplyMatches(rm, nw, id, seq) {
			return time.Since(start), nil
		}
		if time.Now().After(deadline) {
			return 0, os.ErrDeadlineExceeded
		}
	}
}

// echoReplyMatches reports whether rm is the echo reply to our request.
// Raw sockets (ip4:icmp / ip6:ipv6-icmp) see every echo reply on the host, so
// the Echo ID must match ours too. Unprivileged datagram sockets (udp4/udp6)
// have the kernel rewrite the ID to the socket's own and only deliver replies
// for that socket, so the ID cannot (and need not) be checked there.
func echoReplyMatches(rm *icmp.Message, nw string, id, seq int) bool {
	if rm.Type != ipv4.ICMPTypeEchoReply && rm.Type != ipv6.ICMPTypeEchoReply {
		return false
	}
	e, ok := rm.Body.(*icmp.Echo)
	if !ok || e.Seq != seq {
		return false
	}
	return strings.HasPrefix(nw, "udp") || e.ID == id
}

// Ping dispatches by method; icmp falls back to tcp if no socket permission.
func Ping(method, host string, port int, timeout time.Duration) (time.Duration, error) {
	if method == "icmp" {
		d, err := ICMPPing(host, timeout)
		if err == nil || port <= 0 || !isPerm(err) {
			return d, err
		}
	}
	if port <= 0 {
		port = 80
	}
	return TCPPing(host, port, timeout)
}

func isPerm(err error) bool {
	return errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "permission") || strings.Contains(err.Error(), "not permitted")
}

// Window keeps the last N probe outcomes for loss/avg computation.
type Window struct {
	mu   sync.Mutex
	vals []float64 // ms, <0 = lost
	pos  int
	full bool
	Last float64
	Seq  uint64
	// LastErr is the failure reason of the last probe ("" when it succeeded).
	LastErr string
}

func NewWindow(n int) *Window { return &Window{vals: make([]float64, n)} }

func (w *Window) Add(ms float64) { w.AddResult(ms, "") }

// AddResult records one probe outcome with its failure reason (see ErrReason).
func (w *Window) AddResult(ms float64, reason string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ms >= 0 {
		reason = ""
	}
	w.LastErr = reason
	w.vals[w.pos] = ms
	w.pos = (w.pos + 1) % len(w.vals)
	if w.pos == 0 {
		w.full = true
	}
	w.Last = ms
	w.Seq++
}

// LastReason returns the failure reason of the most recent probe.
func (w *Window) LastReason() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.LastErr
}

// Stats returns last ms, average of successes, loss percent, seq.
func (w *Window) Stats() (last, avg, loss float64, seq uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := w.pos
	if w.full {
		n = len(w.vals)
	}
	if n == 0 {
		return -1, -1, 0, 0
	}
	lost, sum, ok := 0, 0.0, 0
	for i := 0; i < n; i++ {
		if w.vals[i] < 0 {
			lost++
		} else {
			sum += w.vals[i]
			ok++
		}
	}
	avg = -1
	if ok > 0 {
		avg = sum / float64(ok)
	}
	return w.Last, avg, float64(lost) * 100 / float64(n), w.Seq
}

// CheckResult is the outcome of a service check.
type CheckResult struct {
	OK         bool
	Ms         float64
	Code       int
	Err        string
	CertExpiry int64
}

// MaxRedirects is how many redirects an HTTP check follows before failing.
const MaxRedirects = 5

// Check runs an HTTP(S) or TCP service check. For https targets and
// tcp targets prefixed "tls://", the peer certificate expiry is returned.
// HTTP checks follow up to MaxRedirects redirects and judge the final answer;
// with noFollow the first answer is judged and a 3xx counts as healthy.
func Check(typ, target, keyword string, timeout time.Duration, insecure, noFollow bool) CheckResult {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	switch typ {
	case "tcp":
		useTLS := strings.HasPrefix(target, "tls://")
		addr := strings.TrimPrefix(target, "tls://")
		start := time.Now()
		var conn net.Conn
		var err error
		d := &net.Dialer{Timeout: timeout}
		if useTLS {
			host, _, _ := net.SplitHostPort(addr)
			conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{ServerName: host, InsecureSkipVerify: insecure})
		} else {
			conn, err = d.Dial("tcp", addr)
		}
		if err != nil {
			return CheckResult{Err: shortErr(err)}
		}
		defer conn.Close()
		r := CheckResult{OK: true, Ms: ms(time.Since(start))}
		if tc, ok := conn.(*tls.Conn); ok {
			r.CertExpiry = certExpiry(tc.ConnectionState())
		}
		return r
	default:
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
		if err != nil {
			return CheckResult{Err: shortErr(err)}
		}
		req.Header.Set("User-Agent", "LiteProbe-Monitor/1.0")
		tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure}, DisableKeepAlives: true, Proxy: nil}
		cl := &http.Client{Transport: tr, CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if noFollow {
				return http.ErrUseLastResponse
			}
			if len(via) > MaxRedirects {
				return fmt.Errorf("超过 %d 次跳转", MaxRedirects)
			}
			return nil
		}}
		start := time.Now()
		resp, err := cl.Do(req)
		if err != nil {
			return CheckResult{Err: shortErr(err)}
		}
		defer resp.Body.Close()
		r := CheckResult{Code: resp.StatusCode, Ms: ms(time.Since(start))}
		if resp.TLS != nil {
			r.CertExpiry = certExpiry(*resp.TLS)
		}
		r.OK = resp.StatusCode < 400
		if !r.OK {
			r.Err = resp.Status
		}
		if r.OK && keyword != "" {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if !strings.Contains(string(body), keyword) {
				r.OK, r.Err = false, "关键字未找到"
			}
		}
		return r
	}
}

func certExpiry(st tls.ConnectionState) int64 {
	if len(st.PeerCertificates) > 0 {
		return st.PeerCertificates[0].NotAfter.Unix()
	}
	return 0
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}
