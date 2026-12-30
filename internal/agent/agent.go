// Package agent implements the LiteProbe agent: metrics, latency probes,
// service checks, traceroute and self-update over one WebSocket.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/fsutil"
	"github.com/wdjiangdev/liteprobe/internal/probe"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

type Options struct {
	Server     string // https://probe.example.com
	Token      string
	ConfigPath string // where a registered node token is persisted
	Proc       string // procfs root (e.g. /host/proc in Docker)
	Root       string // fs root for disk stats
	Version    string
	NoUpdate   bool
	Insecure   bool   // skip TLS verification (self-signed servers)
	Name       string // optional node name used when registering with a registration token
	ClaimCode  string // one-time code for claiming a pending node by name
}

type savedConfig struct {
	Server string `json:"server"`
	Token  string `json:"token"`
}

type Agent struct {
	opt      Options
	col      *Collector
	conn     *websocket.Conn
	wmu      sync.Mutex
	traceSem chan struct{} // bounds concurrent traceroutes

	mu         sync.Mutex
	interval   int
	runners    map[string]*runner
	results    []proto.TaskResult
	ipv4, ipv6 string
}

type runner struct {
	spec   string
	cancel context.CancelFunc
	win    *probe.Window
	key    string
	isNet  bool
}

func New(opt Options) *Agent {
	if opt.ConfigPath != "" {
		if b, err := os.ReadFile(opt.ConfigPath); err == nil {
			var sc savedConfig
			if json.Unmarshal(b, &sc) == nil && sc.Token != "" && (opt.Server == "" || sc.Server == opt.Server) {
				opt.Token = sc.Token // registered node token supersedes the group token
				if opt.Server == "" {
					opt.Server = sc.Server
				}
			}
		}
	}
	return &Agent{opt: opt, col: NewCollector(opt.Proc, opt.Root), interval: 2, runners: map[string]*runner{}, traceSem: make(chan struct{}, 2)}
}

// jitterBackoff spreads a reconnect delay by ±25% (frac in [0,1)) so a fleet
// that lost its server at the same moment does not reconnect in lockstep.
func jitterBackoff(d time.Duration, frac float64) time.Duration {
	if frac < 0 {
		frac = 0
	}
	if frac >= 1 {
		frac = 0.999999
	}
	return time.Duration(float64(d) * (0.75 + 0.5*frac))
}

// Run connects forever with exponential backoff.
func (a *Agent) Run(ctx context.Context) error {
	if a.opt.Server == "" || a.opt.Token == "" {
		return errors.New("--server 和 --token 必填")
	}
	if _, err := wsURL(a.opt.Server); err != nil {
		return err // a malformed address never connects: fail fast instead of retrying forever
	}
	ipReady := make(chan struct{})
	go a.ipLoop(ctx, ipReady)
	select { // wait briefly for public IP detection so the first hello carries it
	case <-ipReady:
	case <-time.After(20 * time.Second):
	}
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			break
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		wait := jitterBackoff(backoff, rand.Float64())
		log.Printf("disconnected: %v; retry in %s", err, wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
	a.stopAll()
	return nil
}

// agentReadTimeout bounds how long the agent waits for the next server
// message. The server sends a WebSocket ping every 30s but data messages
// only on connect/config change, and ReadMessage does not return for ping
// frames — so the ping handler must extend the deadline, or every session
// dies exactly one timeout after the last data message.
const agentReadTimeout = 120 * time.Second

func pingHandler(conn *websocket.Conn, timeout time.Duration) func(string) error {
	return func(appData string) error {
		conn.SetReadDeadline(time.Now().Add(timeout))
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(10*time.Second))
	}
}

// App-level heartbeat: the agent pings every heartbeatInterval and, once
// the server has advertised support (Welcome.Heartbeat), treats
// heartbeatTimeout without any server data message as a half-open
// connection and reconnects. A WebSocket ping frame does not count as
// proof of life — an intermediary (e.g. a tunnel edge) can keep sending
// those after the server is gone, which is exactly how a session once
// stayed ESTAB with a growing send queue and never self-healed. Against
// an old server without the capability mark the timeout is not enforced
// and the session falls back to the plain read deadline.
const (
	heartbeatInterval = 20 * time.Second
	heartbeatTimeout  = 60 * time.Second
)

type heartbeat struct {
	lastMsg atomic.Int64 // UnixNano of the last server data message
	enabled atomic.Bool  // server advertised Welcome.Heartbeat
}

func (h *heartbeat) seen() { h.lastMsg.Store(time.Now().UnixNano()) }

func (h *heartbeat) stale(timeout time.Duration) bool {
	return h.enabled.Load() && time.Since(time.Unix(0, h.lastMsg.Load())) > timeout
}

// heartbeatLoop sends app-level pings on conn and closes conn when the
// server has been silent past timeout (or a ping write fails), so the
// session read loop errors out and the caller reconnects with backoff.
func (a *Agent) heartbeatLoop(ctx context.Context, conn *websocket.Conn, interval, timeout time.Duration, hb *heartbeat) {
	check := interval / 4
	if check <= 0 {
		check = interval
	}
	tk := time.NewTicker(check)
	defer tk.Stop()
	lastPing := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tk.C:
			if hb.stale(timeout) {
				log.Printf("heartbeat timeout: no server message for %s, reconnecting",
					time.Since(time.Unix(0, hb.lastMsg.Load())).Round(time.Second))
				conn.Close()
				return
			}
			if now.Sub(lastPing) >= interval {
				lastPing = now
				if err := a.sendOn(conn, proto.TypePing, nil); err != nil {
					conn.Close()
					return
				}
			}
		}
	}
}

func wsURL(server string) (string, error) {
	u, err := url.Parse(strings.TrimRight(server, "/"))
	if err != nil {
		return "", fmt.Errorf("服务器地址无效 / invalid server address %q: %v", server, err)
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("服务器地址需以 http://、https://、ws:// 或 wss:// 开头 / server address must start with http://, https://, ws:// or wss:// (got %q)", server)
	}
	if u.Host == "" {
		return "", fmt.Errorf("服务器地址缺少主机名 / server address has no host: %q", server)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(server, "?#") {
		return "", fmt.Errorf("服务器地址不能带 ? 查询参数或 # 片段，请只填 https://域名[:端口][/路径] / server address must not contain a ?query or #fragment (got %q)", server)
	}
	u.Path += "/ws/agent"
	return u.String(), nil
}

// sendOn writes one frame on conn — only while conn is still the current
// connection, so a report loop of an ended session can never write on the
// next one (e.g. before its hello). nil = whatever connection is current.
func (a *Agent) sendOn(conn *websocket.Conn, t string, v any) error {
	b, err := proto.Encode(t, v)
	if err != nil {
		return err
	}
	return a.sendRaw(conn, b)
}

func (a *Agent) sendRaw(conn *websocket.Conn, b []byte) error {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if a.conn == nil || (conn != nil && a.conn != conn) {
		return errors.New("not connected")
	}
	a.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return a.conn.WriteMessage(websocket.TextMessage, b)
}

// Task results wait in a bounded backlog while the server is unreachable and
// are replayed in batches that stay well under the server's 1 MB frame limit.
const (
	maxBacklog       = 2000      // results kept while offline (oldest dropped)
	batchMax         = 200       // results per frame
	batchMaxBytes    = 256 << 10 // encoded size per frame
	batchesPerReport = 5         // frames sent per report tick while draining
)

// resultBatchGap spaces the batches of one flush (the server accepts a burst
// of 12 and ~5 frames/s sustained per connection). A var so tests can shrink it.
var resultBatchGap = 250 * time.Millisecond

// addResult queues one task result, dropping the oldest beyond maxBacklog.
func (a *Agent) addResult(tr proto.TaskResult) {
	if len(tr.Err) > 300 {
		tr.Err = tr.Err[:300]
	}
	a.mu.Lock()
	a.results = append(a.results, tr)
	if over := len(a.results) - maxBacklog; over > 0 {
		a.results = append(a.results[:0:0], a.results[over:]...)
	}
	a.mu.Unlock()
}

// takeBatch removes up to batchMax of the oldest results.
func (a *Agent) takeBatch() []proto.TaskResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := len(a.results)
	if n > batchMax {
		n = batchMax
	}
	if n == 0 {
		return nil
	}
	b := append([]proto.TaskResult(nil), a.results[:n]...)
	a.results = append(a.results[:0:0], a.results[n:]...)
	return b
}

// requeue puts an unsent batch back in front, keeping order and the cap.
func (a *Agent) requeue(b []proto.TaskResult) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.results = append(append([]proto.TaskResult(nil), b...), a.results...)
	if over := len(a.results) - maxBacklog; over > 0 {
		a.results = a.results[over:]
	}
}

// flushResults sends queued results in batches on conn. A batch whose send
// fails goes back to the queue instead of being lost.
func (a *Agent) flushResults(ctx context.Context, conn *websocket.Conn) error {
	for i := 0; i < batchesPerReport; i++ {
		if i > 0 && resultBatchGap > 0 {
			// pace batches so the server's per-connection limiter never drops one
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(resultBatchGap):
			}
		}
		b := a.takeBatch()
		if len(b) == 0 {
			return nil
		}
		for {
			msg, err := proto.Encode(proto.TypeTaskResult, b)
			if err != nil {
				return err
			}
			if len(msg) <= batchMaxBytes || len(b) == 1 {
				if err := a.sendRaw(conn, msg); err != nil {
					a.requeue(b)
					return err
				}
				break
			}
			half := len(b) / 2 // too big: send the first half now, the rest later
			a.requeue(b[half:])
			b = b[:half]
		}
	}
	return nil
}

func (a *Agent) session(ctx context.Context) error {
	u, err := wsURL(a.opt.Server)
	if err != nil {
		return err
	}
	d := *websocket.DefaultDialer
	d.HandshakeTimeout = 15 * time.Second
	if a.opt.Insecure {
		d.TLSClientConfig = insecureTLS()
	}
	conn, _, err := d.DialContext(ctx, u, http.Header{"User-Agent": {"LiteProbe-Agent/" + a.opt.Version}})
	if err != nil {
		return err
	}
	conn.SetReadLimit(1 << 20)
	conn.SetPingHandler(pingHandler(conn, agentReadTimeout))
	a.wmu.Lock()
	a.conn = conn
	a.wmu.Unlock()
	defer func() {
		a.wmu.Lock()
		a.conn = nil
		a.wmu.Unlock()
		conn.Close()
	}()

	h := proto.Hello{Token: a.opt.Token, Version: a.opt.Version, Name: a.opt.Name, ClaimCode: a.opt.ClaimCode}
	a.col.HostInfo(&h)
	a.mu.Lock()
	h.IPv4, h.IPv6 = a.ipv4, a.ipv6
	a.mu.Unlock()
	if err := a.sendOn(conn, proto.TypeHello, h); err != nil {
		return err
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { <-sctx.Done(); conn.Close() }()
	go a.reportLoop(sctx, conn)
	hb := &heartbeat{}
	hb.seen()
	go a.heartbeatLoop(sctx, conn, heartbeatInterval, heartbeatTimeout, hb)

	for {
		conn.SetReadDeadline(time.Now().Add(agentReadTimeout))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		hb.seen() // any server data message is proof of life; WS pings are not
		var env proto.Envelope
		if json.Unmarshal(msg, &env) != nil {
			continue
		}
		switch env.T {
		case proto.TypeError:
			var s string
			json.Unmarshal(env.D, &s)
			return fmt.Errorf("server: %s", s)
		case proto.TypeWelcome:
			var w proto.Welcome
			json.Unmarshal(env.D, &w)
			log.Printf("connected as node %q (%s)", w.Name, w.NodeID)
			if w.Heartbeat {
				hb.enabled.Store(true)
			}
			CommitUpdate() // a self-update on trial reached the server
			if w.NodeToken != "" && w.NodeToken != a.opt.Token {
				a.opt.Token = w.NodeToken
				a.persistToken()
			}
		case proto.TypeConfig:
			var c proto.AgentConfig
			if json.Unmarshal(env.D, &c) == nil {
				a.apply(c)
			}
		case proto.TypeTrace:
			var tr proto.TraceRequest
			if json.Unmarshal(env.D, &tr) == nil {
				go a.trace(tr, conn)
			}
		case proto.TypeUpdate:
			var up proto.UpdateInfo
			if json.Unmarshal(env.D, &up) == nil && !a.opt.NoUpdate {
				go a.selfUpdate(up)
			}
		}
	}
}

func (a *Agent) persistToken() {
	if a.opt.ConfigPath == "" {
		return
	}
	b, _ := json.Marshal(savedConfig{Server: a.opt.Server, Token: a.opt.Token})
	if err := fsutil.WriteAtomic(a.opt.ConfigPath, b, 0600); err != nil {
		log.Printf("save token: %v", err)
	}
}

func (a *Agent) reportLoop(ctx context.Context, conn *websocket.Conn) {
	a.col.Collect() // prime counters
	for {
		a.mu.Lock()
		iv := clampInt(a.interval, 1, maxReportInterval, 2)
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(iv) * time.Second):
		}
		rep := a.col.Collect()
		a.mu.Lock()
		for _, r := range a.runners {
			if r.isNet {
				last, avg, loss, seq := r.win.Stats()
				rep.Nets = append(rep.Nets, proto.NetStat{Key: r.key, Ms: round(last), Avg: round(avg), Loss: round(loss), Seq: seq, Err: r.win.LastReason()})
			}
		}
		a.mu.Unlock()
		if err := a.sendOn(conn, proto.TypeReport, rep); err != nil {
			a.failSession(conn, err) // results stay queued for the next session
			return
		}
		if err := a.flushResults(ctx, conn); err != nil {
			a.failSession(conn, err)
			return
		}
	}
}

// failSession tears the session down after a write failure. Returning
// silently would leave the read side believing it is still connected:
// reporting stops forever and the agent never reconnects. Closing conn
// makes the session read loop error out into the reconnect backoff.
func (a *Agent) failSession(conn *websocket.Conn, err error) {
	log.Printf("report write failed: %v; reconnecting", err)
	conn.Close()
}

func round(v float64) float64 { return float64(int64(v*10)) / 10 }

// Config bounds: a hostile or corrupted server config must not overflow
// time.Duration multiplications or spawn unbounded probe goroutines.
const (
	maxReportInterval = 60    // seconds
	maxNetInterval    = 600   // seconds, matches the server-side limit
	maxPingInterval   = 3600  // seconds
	maxSvcInterval    = 86400 // seconds
	maxSvcTimeout     = 60    // seconds
	maxTasksPerKind   = 256
)

func clampInt(v, lo, hi, def int) int {
	if v < lo {
		return def
	}
	if v > hi {
		return hi
	}
	return v
}

// sanitizeAgentConfig clamps every numeric field of a pushed config to a sane
// range and caps the task counts. It reports whether anything was truncated.
func sanitizeAgentConfig(c proto.AgentConfig) (proto.AgentConfig, bool) {
	truncated := false
	if c.ReportInterval > maxReportInterval {
		c.ReportInterval = maxReportInterval
	}
	if len(c.Nets) > maxTasksPerKind {
		c.Nets, truncated = c.Nets[:maxTasksPerKind], true
	}
	if len(c.PingTasks) > maxTasksPerKind {
		c.PingTasks, truncated = c.PingTasks[:maxTasksPerKind], true
	}
	if len(c.Services) > maxTasksPerKind {
		c.Services, truncated = c.Services[:maxTasksPerKind], true
	}
	for i := range c.Nets {
		c.Nets[i].Interval = clampInt(c.Nets[i].Interval, 1, maxNetInterval, 3)
		if c.Nets[i].Port <= 0 || c.Nets[i].Port > 65535 {
			c.Nets[i].Port = 80
		}
	}
	for i := range c.PingTasks {
		c.PingTasks[i].Target.Interval = clampInt(c.PingTasks[i].Target.Interval, 1, maxPingInterval, 30)
		if p := c.PingTasks[i].Target.Port; p <= 0 || p > 65535 {
			c.PingTasks[i].Target.Port = 80
		}
	}
	for i := range c.Services {
		c.Services[i].Interval = clampInt(c.Services[i].Interval, 10, maxSvcInterval, 60)
		if c.Services[i].Timeout <= 0 || c.Services[i].Timeout > maxSvcTimeout {
			c.Services[i].Timeout = 10
		}
	}
	return c, truncated
}

// apply reconciles probe runners with a new config (live, no restart).
func (a *Agent) apply(c proto.AgentConfig) {
	var truncated bool
	c, truncated = sanitizeAgentConfig(c)
	if truncated {
		log.Printf("config truncated to %d tasks per kind", maxTasksPerKind)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.ReportInterval >= 1 {
		a.interval = c.ReportInterval
	}
	want := map[string]func(ctx context.Context, r *runner){}
	specs := map[string]string{}
	isNet := map[string]bool{}
	for _, t := range c.Nets {
		t := t
		k := "net:" + t.Key
		specs[k] = fmt.Sprintf("%s|%d|%s|%d", t.Host, t.Port, t.Method, t.Interval)
		isNet[k] = true
		want[k] = func(ctx context.Context, r *runner) { a.pingLoop(ctx, r, t, nil) }
	}
	for _, p := range c.PingTasks {
		p := p
		k := "ping:" + p.ID
		specs[k] = fmt.Sprintf("%s|%d|%s|%d", p.Target.Host, p.Target.Port, p.Target.Method, p.Target.Interval)
		want[k] = func(ctx context.Context, r *runner) { a.pingLoop(ctx, r, p.Target, &p.ID) }
	}
	for _, s := range c.Services {
		s := s
		k := "svc:" + s.ID
		specs[k] = fmt.Sprintf("%s|%s|%d|%d|%s|%v|%v", s.Type, s.Target, s.Interval, s.Timeout, s.Keyword, s.Insecure, s.NoFollow)
		want[k] = func(ctx context.Context, r *runner) { a.svcLoop(ctx, s) }
	}
	for k, r := range a.runners {
		if specs[k] != r.spec {
			r.cancel()
			delete(a.runners, k)
		}
	}
	for k, fn := range want {
		if _, ok := a.runners[k]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		r := &runner{spec: specs[k], cancel: cancel, win: probe.NewWindow(100), key: strings.TrimPrefix(k, "net:"), isNet: isNet[k]}
		a.runners[k] = r
		go fn(ctx, r)
	}
	log.Printf("config applied: %d nets, %d ping tasks, %d services, report every %ds", len(c.Nets), len(c.PingTasks), len(c.Services), a.interval)
}

func (a *Agent) stopAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, r := range a.runners {
		r.cancel()
		delete(a.runners, k)
	}
}

func (a *Agent) pingLoop(ctx context.Context, r *runner, t proto.Target, taskID *string) {
	iv := time.Duration(clampInt(t.Interval, 1, maxPingInterval, 3)) * time.Second
	// Like ServerStatus: a TCP probe slower than 1s means the first SYN was
	// lost and retransmitted, so it counts as packet loss, not as latency.
	timeout := time.Second
	if t.Method == "icmp" {
		timeout = 2 * time.Second
	}
	tk := time.NewTicker(iv)
	defer tk.Stop()
	for {
		d, err := probe.Ping(t.Method, t.Host, t.Port, timeout)
		ms := -1.0
		if err == nil {
			ms = float64(d.Microseconds()) / 1000
		}
		reason := probe.ErrReason(err)
		r.win.AddResult(ms, reason)
		if taskID != nil {
			_, _, loss, _ := r.win.Stats()
			// Err carries the failure reason code (dns/timeout/...); older
			// servers ignore it for ping results.
			a.addResult(proto.TaskResult{Kind: "ping", ID: *taskID, OK: err == nil, Ms: round(ms), Loss: round(loss), Err: reason, At: time.Now().Unix()})
		}
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
	}
}

func (a *Agent) svcLoop(ctx context.Context, s proto.ServiceCheck) {
	iv := time.Duration(clampInt(s.Interval, 10, maxSvcInterval, 60)) * time.Second
	timeout := s.Timeout
	if timeout <= 0 || timeout > maxSvcTimeout {
		timeout = 10
	}
	tk := time.NewTicker(iv)
	defer tk.Stop()
	for {
		res := probe.Check(s.Type, s.Target, s.Keyword, time.Duration(timeout)*time.Second, s.Insecure, s.NoFollow)
		a.addResult(proto.TaskResult{Kind: "svc", ID: s.ID, OK: res.OK, Ms: res.Ms, Code: res.Code, Err: res.Err, CertExpiry: res.CertExpiry, At: time.Now().Unix()})
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
	}
}

// mergeIPs keeps the last known address when a detection round fails (empty
// result): a transient lookup failure must not clear a known IP on the server.
func mergeIPs(old4, old6, new4, new6 string) (v4, v6 string, changed bool) {
	v4, v6 = new4, new6
	if v4 == "" {
		v4 = old4
	}
	if v6 == "" {
		v6 = old6
	}
	return v4, v6, v4 != old4 || v6 != old6
}

// ipLoop detects public IPv4/IPv6 (availability + flag lookup on the server).
func (a *Agent) ipLoop(ctx context.Context, ready chan struct{}) {
	first := true
	for {
		v4 := publicIP("tcp4", "https://api.ipify.org")
		if v4 == "" {
			v4 = publicIP("tcp4", "https://ipv4.icanhazip.com")
		}
		v6 := publicIP("tcp6", "https://api6.ipify.org")
		if v6 == "" {
			v6 = publicIP("tcp6", "https://ipv6.icanhazip.com")
		}
		a.mu.Lock()
		var changed bool
		v4, v6, changed = mergeIPs(a.ipv4, a.ipv6, v4, v6)
		a.ipv4, a.ipv6 = v4, v6
		a.mu.Unlock()
		if first {
			close(ready)
			first = false
		} else if changed {
			h := proto.Hello{Version: a.opt.Version, IPv4: v4, IPv6: v6}
			a.col.HostInfo(&h)
			a.wmu.Lock()
			conn := a.conn
			a.wmu.Unlock()
			if conn != nil {
				a.sendOn(conn, proto.TypeInfo, h) // identity-checked: never on a newer session
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Minute):
		}
	}
}

func publicIP(network, u string) string {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
	}}
	cl := &http.Client{Transport: tr, Timeout: 8 * time.Second}
	resp, err := cl.Get(u)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	ip := net.ParseIP(strings.TrimSpace(string(b)))
	if ip == nil {
		return ""
	}
	return ip.String()
}
