package server

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/probe"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool { return true }} // agents are not browsers; auth is by token

type agentConn struct {
	ws     *websocket.Conn
	send   chan []byte
	nodeID string
	arch   string
	closed chan struct{}

	// pendingCfg holds the newest unsent config frame. Config pushes
	// coalesce into this slot instead of queueing (or being dropped when
	// the send queue is full): only the latest config matters.
	cfgMu      sync.Mutex
	pendingCfg []byte
	cfgWake    chan struct{}
}

func (c *agentConn) push(t string, v any) {
	b, err := proto.Encode(t, v)
	if err != nil {
		log.Printf("push %s to node %s: encode: %v", t, c.nodeID, err)
		return
	}
	if t == proto.TypeConfig {
		c.cfgMu.Lock()
		c.pendingCfg = b // replace any unsent older config
		c.cfgMu.Unlock()
		select {
		case c.cfgWake <- struct{}{}:
		default: // writer already signalled; it will pick up the newest
		}
		return
	}
	select {
	case c.send <- b:
	default: // slow agent: drop, but never silently
		log.Printf("push %s to node %s dropped: send queue full", t, c.nodeID)
	}
}

// takePendingCfg returns and clears the coalesced config frame, if any.
func (c *agentConn) takePendingCfg() []byte {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	b := c.pendingCfg
	c.pendingCfg = nil
	return b
}

func (c *agentConn) writeFrame(b []byte) bool {
	c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := c.ws.WriteMessage(websocket.TextMessage, b); err != nil {
		c.ws.Close()
		return false
	}
	return true
}

func (c *agentConn) writer() {
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		// Queued frames (welcome first of all) go before a coalesced
		// config, so the welcome is always the first message.
		select {
		case b := <-c.send:
			if !c.writeFrame(b) {
				return
			}
			continue
		default:
		}
		select {
		case b := <-c.send:
			if !c.writeFrame(b) {
				return
			}
		case <-c.cfgWake:
			// drain anything queued meanwhile before the config
		drain:
			for {
				select {
				case b := <-c.send:
					if !c.writeFrame(b) {
						return
					}
				default:
					break drain
				}
			}
			if b := c.takePendingCfg(); b != nil && !c.writeFrame(b) {
				return
			}
		case <-ping.C:
			c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.ws.WriteMessage(websocket.PingMessage, nil); err != nil {
				c.ws.Close()
				return
			}
		case <-c.closed:
			return
		}
	}
}

// DefaultTrustedProxies are the peers whose forwarding headers are believed
// when no --trusted-proxies is given: a reverse proxy on the same host.
const DefaultTrustedProxies = "127.0.0.1,::1"

// ParseTrustedProxies parses a comma separated list of IPs and CIDRs.
func ParseTrustedProxies(list string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, p := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if !strings.Contains(p, "/") {
			ip := net.ParseIP(p)
			if ip == nil {
				return nil, fmt.Errorf("trusted proxy %q is not an IP or CIDR", p)
			}
			bits := 128
			if ip.To4() != nil {
				ip, bits = ip.To4(), 32
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(p)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q is not an IP or CIDR", p)
		}
		out = append(out, n)
	}
	return out, nil
}

func ipTrusted(ip net.IP, trusted []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, n := range trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// peerIP is the TCP peer address of r (nil when unparseable).
func peerIP(r *http.Request) net.IP {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	return net.ParseIP(h)
}

// requestHTTPS reports whether the visitor-facing scheme is https: either
// TLS terminated here, or a trusted proxy says so via X-Forwarded-Proto.
// The header from an untrusted peer is ignored — anyone could otherwise
// flip cookie Secure flags and generated base URLs by setting it.
func (s *Server) requestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !ipTrusted(peerIP(r), s.trusted) {
		return false
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i] // first hop is the visitor-facing scheme
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// clientIP returns the visitor address. Forwarding headers (CF-Connecting-IP,
// X-Real-IP, X-Forwarded-For) are only believed when the TCP peer is a trusted
// proxy; anyone else could put any address in them.
func (s *Server) clientIP(r *http.Request) string { return clientIPFrom(r, s.trusted) }

func clientIPFrom(r *http.Request, trusted []*net.IPNet) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	peer := peerIP(r)
	if !ipTrusted(peer, trusted) {
		if peer != nil {
			return peer.String()
		}
		return h
	}
	for _, name := range []string{"CF-Connecting-IP", "X-Real-IP"} {
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get(name))); ip != nil {
			return ip.String()
		}
	}
	// X-Forwarded-For: walk from the right, skipping our own proxies; the first
	// address not in the trusted list is the client (left entries are forgeable).
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(strings.Join(xff, ","), ",")
		for i := len(parts) - 1; i >= 0; i-- {
			ip := net.ParseIP(strings.TrimSpace(parts[i]))
			if ip == nil {
				break
			}
			if !ipTrusted(ip, trusted) || i == 0 {
				return ip.String()
			}
		}
	}
	return peer.String()
}

const maxAgentConns = 1024 // hard cap on simultaneous agent WebSockets

func (s *Server) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	if s.wsN.Add(1) > maxAgentConns {
		s.wsN.Add(-1)
		httpErr(w, 503, "too many agent connections")
		return
	}
	defer s.wsN.Add(-1)
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, msg, err := ws.ReadMessage()
	if err != nil {
		ws.Close()
		return
	}
	var env proto.Envelope
	var hello proto.Hello
	if json.Unmarshal(msg, &env) != nil || env.T != proto.TypeHello || json.Unmarshal(env.D, &hello) != nil {
		ws.Close()
		return
	}
	remote := s.clientIP(r)
	node, newToken, why := s.authAgent(hello, remote)
	if node == nil {
		if why == "" {
			why = "invalid token"
		}
		b, _ := proto.Encode(proto.TypeError, why)
		ws.WriteMessage(websocket.TextMessage, b)
		ws.Close()
		return
	}
	c := &agentConn{ws: ws, send: make(chan []byte, 64), nodeID: node.ID, arch: hello.Arch, closed: make(chan struct{}), cfgWake: make(chan struct{}, 1)}
	go c.writer()

	s.store.mu.Lock()
	n := s.store.node(node.ID)
	if n == nil { // deleted, or data swapped by a backup restore, mid-handshake
		s.store.mu.Unlock()
		log.Printf("agent handshake aborted: node %s gone during handshake (from %s)", node.ID, remote)
		close(c.closed)
		ws.Close()
		return
	}
	oldIP := n.Info.IPv4 + n.Info.IPv6
	n.Info = proto2info(hello, n.Info)
	fillRemote(&n.Info, remote)
	if n.Info.LastSeen == 0 {
		n.Info.LastSeen = time.Now().Unix() // first sighting only; reports move it after that
	}
	needGeo := !s.store.D.Settings.NoGeo && (n.Info.Country == "" || oldIP != n.Info.IPv4+n.Info.IPv6)
	geoIP := geoAddr(n.Info, remote)
	name := n.Name
	s.store.mu.Unlock()
	if needGeo {
		go s.lookupCountry(node.ID, geoIP)
	}

	if newToken != "" {
		// persist the new/claimed node before the agent learns its token, so a
		// registration is never lost and no write races past the handshake
		if err := s.store.Save(); err != nil {
			log.Printf("save after registration: %v", err)
		}
	}
	// queue welcome + config before the connection becomes visible to
	// pushConfigAll, so the welcome is always the first message
	c.push(proto.TypeWelcome, proto.Welcome{NodeID: node.ID, NodeToken: newToken, Name: name, Heartbeat: true})
	c.push(proto.TypeConfig, s.agentConfig(node.ID))

	// Register under the store write lock (lock order store.mu -> s.mu):
	// node deletion removes the node under store.mu and only then purges
	// runtime state, and restoreLive swaps the data under store.mu before
	// dropping connections. Holding store.mu across the existence check +
	// rt registration makes the two orders safe — either we register first
	// and purge/restore closes this connection, or the node is already
	// gone and we abort instead of leaving a zombie connection whose
	// reports would rebuild a deleted node's history.
	s.store.mu.Lock()
	if s.store.node(node.ID) == nil {
		s.store.mu.Unlock()
		log.Printf("agent handshake aborted: node %s gone before registration (from %s)", node.ID, remote)
		close(c.closed)
		ws.Close()
		return
	}
	s.mu.Lock()
	rt := s.rt[node.ID]
	if rt == nil {
		rt = &nodeRT{recent: map[string]*recentRing{}, lastSeq: map[string]uint64{}}
		s.rt[node.ID] = rt
	}
	if rt.conn != nil { // replace an older connection
		rt.conn.ws.Close()
	}
	rt.conn = c
	rt.rep, rt.repAt = nil, 0 // stale report from a previous session must not read as online
	rt.connectedAt = time.Now().Unix()
	s.mu.Unlock()
	s.store.mu.Unlock()
	log.Printf("agent connected: %s (%s) v%s from %s", name, node.ID, hello.Version, remote)
	s.maybeUpdate(c, hello.Version)
	if newToken != "" {
		s.pushConfigAll() // a new node may be a ping-task target
	}

	defer func() {
		close(c.closed)
		ws.Close()
		s.mu.Lock()
		if rt.conn == c {
			rt.conn = nil
		}
		s.mu.Unlock()
		// LastSeen is deliberately NOT refreshed on disconnect: offline
		// duration counts from the last report, so a crash-looping agent
		// still triggers the offline alert.
		log.Printf("agent disconnected: %s (%s)", name, node.ID)
	}()

	ws.SetPongHandler(func(string) error { ws.SetReadDeadline(time.Now().Add(90 * time.Second)); return nil })
	var lastReport, lastPong time.Time
	resLimit := newTokenBucket(resultFramesPerSec, resultFrameBurst)
	for {
		ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		_, msg, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var env proto.Envelope
		if json.Unmarshal(msg, &env) != nil {
			continue
		}
		switch env.T {
		case proto.TypePing: // app-level heartbeat: prove the server is alive
			if time.Since(lastPong) >= time.Second {
				lastPong = time.Now()
				c.push(proto.TypePong, nil)
			}
		case proto.TypeReport:
			if time.Since(lastReport) < 500*time.Millisecond {
				continue // report flood: drop, agents report every 1-2s
			}
			lastReport = time.Now()
			var rep proto.Report
			if json.Unmarshal(env.D, &rep) == nil {
				s.onReport(node.ID, &rep)
			}
		case proto.TypeTaskResult:
			if !resLimit.allow(time.Now()) {
				continue // result flood: a draining backlog sends ~4 frames/s, well under the bucket
			}
			var res []proto.TaskResult
			if json.Unmarshal(env.D, &res) == nil {
				s.onTaskResults(node.ID, res)
			}
		case proto.TypeInfo:
			var h proto.Hello
			if json.Unmarshal(env.D, &h) == nil {
				s.store.mu.Lock()
				if n := s.store.node(node.ID); n != nil {
					old := n.Info.IPv4 + n.Info.IPv6
					n.Info = proto2info(h, n.Info)
					fillRemote(&n.Info, remote)
					if !s.store.D.Settings.NoGeo && old != n.Info.IPv4+n.Info.IPv6 {
						go s.lookupCountry(node.ID, geoAddr(n.Info, remote))
					}
				}
				s.store.mu.Unlock()
			}
		case proto.TypeTraceRes:
			var tr proto.TraceResult
			if json.Unmarshal(env.D, &tr) == nil {
				s.mu.Lock()
				if e := s.traces[tr.ID]; e != nil && e.node == node.ID {
					e.res = tr
				}
				s.mu.Unlock()
			}
		}
	}
}

// fillRemote uses the connection's source address for an address family the
// agent could not detect itself.
func fillRemote(info *NodeInfo, remote string) {
	ip := net.ParseIP(remote)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() {
		return
	}
	if ip.To4() != nil && info.IPv4 == "" {
		info.IPv4 = ip.String()
	} else if ip.To4() == nil && info.IPv6 == "" {
		info.IPv6 = ip.String()
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func proto2info(h proto.Hello, old NodeInfo) NodeInfo {
	return NodeInfo{Hostname: h.Hostname, MachineID: h.MachineID, OS: h.OS, Kernel: h.Kernel, Arch: h.Arch,
		CPUModel: h.CPUModel, CPUCores: h.CPUCores, Virt: h.Virt, IPv4: h.IPv4, IPv6: h.IPv6,
		Country: old.Country, Version: h.Version, LastSeen: old.LastSeen}
}

// errMachineTaken is sent to an agent that presents a registration token from a
// machine that already belongs to a claimed node. A registration token is shared
// by every install command, so it must never hand out an existing node's token.
const errMachineTaken = "this machine is already registered as a node; reinstall with that node's own install command (node token), or delete the node in the admin panel first"

// authAgent resolves a node token, or registers a machine from a registration
// token (global or group). A registration token only creates new nodes or
// claims pending (待接入) ones: claim by connection source IP → claim by
// exact --name plus the node's one-time claim code → create a new node.
// Self-reported identity (machine id, reported IPs, name alone) never claims
// anything: any holder of the shared registration token could forge it and
// walk away with a pending node's own token. A machine id that belongs to an
// already claimed node is refused.
func (s *Server) authAgent(h proto.Hello, remote string) (*Node, string, string) {
	if h.Token == "" {
		return nil, "", ""
	}
	// Fast path under the read lock: the common case (known node token)
	// must not take the global write lock and stall every report/API call.
	s.store.mu.RLock()
	n := s.store.nodeByToken(h.Token)
	s.store.mu.RUnlock()
	if n != nil {
		return n, "", ""
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if n := s.store.nodeByToken(h.Token); n != nil {
		return n, "", ""
	}
	g := s.store.groupByRegToken(h.Token)
	if g == nil {
		return nil, "", ""
	}
	if h.MachineID != "" {
		for _, n := range s.store.D.Nodes {
			if n.Info.MachineID == h.MachineID && !n.Pending {
				log.Printf("refused registration of %s from %s: machine id belongs to node %s (%s)", h.Hostname, remote, n.Name, n.ID)
				return nil, "", errMachineTaken
			}
		}
	}
	global := h.Token == s.store.D.Settings.RegToken
	if n := s.store.claimPending(h, remote, g.ID, global); n != nil {
		return n, n.Token, ""
	}
	name := strings.TrimSpace(h.Name)
	if name == "" {
		name = h.Hostname
	}
	if name == "" || name == "(none)" || name == "localhost" {
		name = "node-" + RandHex(2)
	}
	nn := &Node{ID: s.store.newNodeID(), Name: clip(name, 100), Token: RandHex(16), GroupID: g.ID, ResetDay: 1, Mode: "sum", Currency: "CNY", Sort: len(s.store.D.Nodes)}
	s.store.D.Nodes = append(s.store.D.Nodes, nn)
	log.Printf("auto-registered node %s (%s) in group %s", name, nn.ID, g.Name)
	return nn, nn.Token, ""
}

// claimPending binds a registering agent to a pending imported node. Only two
// proofs are accepted: the connection's source address (remote, already
// resolved through trusted proxies) matching a known claim IP, or the exact
// --name together with the node's one-time claim code from the admin panel.
// A group registration token only claims pending nodes of its own group; the
// global token claims any. Caller holds the store write lock.
func (s *Store) claimPending(h proto.Hello, remote, groupID string, global bool) *Node {
	eligible := func(n *Node) bool {
		return n.Pending && (global || n.GroupID == groupID)
	}
	claim := func(n *Node, how string) *Node {
		n.Pending = false
		n.ClaimCode = "" // one-time: spent on claim
		log.Printf("node %s (%s) claimed by agent %s via %s", n.Name, n.ID, h.Hostname, how)
		return n
	}
	// An address is only used when exactly one node lists it as a claim IP and
	// no connected node already reports it. Addresses shared by several machines
	// (NAT boxes behind one IPv4, or a sibling that was already claimed) are
	// ambiguous and never claim anything.
	if p := net.ParseIP(remote); p != nil && !p.IsLoopback() && !p.IsPrivate() && !p.IsUnspecified() {
		ip := normIPs([]string{remote})[0]
		var owner *Node
		owners := 0
		taken := false
		for _, n := range s.D.Nodes {
			for _, cip := range normIPs(n.ClaimIPs) {
				if cip == ip {
					owners++
					owner = n
				}
			}
			if !n.Pending {
				for _, rip := range normIPs([]string{n.Info.IPv4, n.Info.IPv6}) {
					if rip == ip {
						taken = true
					}
				}
			}
		}
		if owners == 1 && !taken && eligible(owner) {
			return claim(owner, "source IP")
		}
	}
	if name := strings.TrimSpace(h.Name); name != "" && h.ClaimCode != "" {
		for _, n := range s.D.Nodes {
			if eligible(n) && strings.TrimSpace(n.Name) == name && n.ClaimCode != "" &&
				subtle.ConstantTimeCompare([]byte(h.ClaimCode), []byte(n.ClaimCode)) == 1 {
				return claim(n, "name+claim code")
			}
		}
	}
	return nil
}

// Limits on what one agent can make the server keep: latency keys per report
// and task results per frame. Only keys/IDs the node was configured with are
// accepted at all, so these only bound a misbehaving agent further.
const (
	maxNetKeys        = 16
	maxResultsPerMsg  = 1000
	maxResultAge      = 24 * time.Hour // older replayed results are dropped
	maxResultFutureSk = 5 * time.Second
)

// sanitizeReport clamps agent-supplied floats to sane ranges: a buggy or
// hostile agent must not poison history/panel JSON with Inf/NaN/huge values.
func sanitizeReport(rep *proto.Report) {
	clamp := func(v, lo, hi float64) float64 {
		if v != v || v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	rep.CPU = clamp(rep.CPU, 0, 10000)
	rep.Load1 = clamp(rep.Load1, 0, 1e6)
	rep.Load5 = clamp(rep.Load5, 0, 1e6)
	rep.Load15 = clamp(rep.Load15, 0, 1e6)
	for i := range rep.Nets {
		rep.Nets[i].Ms = clamp(rep.Nets[i].Ms, -1, 600000)
		rep.Nets[i].Avg = clamp(rep.Nets[i].Avg, -1, 600000)
		rep.Nets[i].Loss = clamp(rep.Nets[i].Loss, 0, 100)
		rep.Nets[i].Err = probeReason(rep.Nets[i].Err, rep.Nets[i].Ms >= 0)
	}
	if rep.TCPConns < 0 {
		rep.TCPConns = 0
	}
	if rep.UDPConns < 0 {
		rep.UDPConns = 0
	}
	if rep.Procs < 0 {
		rep.Procs = 0
	}
}

func (s *Server) onReport(id string, rep *proto.Report) {
	sanitizeReport(rep)
	now := time.Now()
	ts := now.Unix() // history uses the server's receive time, never the agent clock
	s.store.mu.RLock()
	if s.store.node(id) == nil {
		s.store.mu.RUnlock()
		return // node deleted: never rebuild its history
	}
	if n := s.store.node(id); n != nil {
		if n.NoNets {
			rep.Nets = nil // carrier probes are off for this node: keep no stale values or history
		} else {
			allowed := map[string]bool{}
			for _, t := range s.store.netsFor(n) {
				allowed[t.Key] = true
			}
			rep.Nets = filterNets(rep.Nets, allowed)
		}
	}
	s.store.mu.RUnlock()
	s.mu.Lock()
	rt := s.rt[id]
	if rt == nil {
		s.mu.Unlock()
		return
	}
	rt.rep, rt.repAt = rep, ts
	for _, ns := range rep.Nets {
		if ns.Seq != rt.lastSeq[ns.Key] {
			rt.lastSeq[ns.Key] = ns.Seq
			rr := rt.recent[ns.Key]
			if rr == nil {
				rr = &recentRing{}
				rt.recent[ns.Key] = rr
			}
			rr.add(ns.Ms)
		}
	}
	s.mu.Unlock()

	p := "n:" + id + ":"
	h := s.hist
	h.Add(p+"cpu", ts, rep.CPU)
	if rep.MemTotal > 0 {
		h.Add(p+"mem", ts, float64(rep.MemUsed)*100/float64(rep.MemTotal))
	}
	if rep.DiskTotal > 0 {
		h.Add(p+"disk", ts, float64(rep.DiskUsed)*100/float64(rep.DiskTotal))
	}
	h.Add(p+"in", ts, float64(rep.NetInRate))
	h.Add(p+"out", ts, float64(rep.NetOutRate))
	h.Add(p+"load", ts, rep.Load1)
	if rep.SwapTotal > 0 {
		h.Add(p+"swap", ts, float64(rep.SwapUsed)*100/float64(rep.SwapTotal))
	}
	h.Add(p+"tcp", ts, float64(rep.TCPConns))
	h.Add(p+"udp", ts, float64(rep.UDPConns))
	h.Add(p+"procs", ts, float64(rep.Procs))
	for _, ns := range rep.Nets {
		if ns.Avg >= 0 {
			h.Add(p+"lat_"+ns.Key, ts, ns.Avg)
		}
		h.Add(p+"loss_"+ns.Key, ts, ns.Loss)
	}

	s.store.mu.Lock()
	if n := s.store.node(id); n != nil {
		n.Traffic.UpdateCfg(rep.NetInTotal, rep.NetOutTotal, rep.Uptime, now.In(s.tz()), n.ResetDay, s.trafficCfg(n), s.trafficInteg(id))
		n.Info.LastSeen = ts
	}
	s.store.mu.Unlock()
}

// probeReason keeps a latency probe's failure reason only when it is a known
// code and the probe actually failed: the value is shown on public pages.
func probeReason(r string, ok bool) string {
	if ok || !probe.ValidReason(r) {
		return ""
	}
	return r
}

// filterNets keeps the latency stats of configured keys only (each once, at
// most maxNetKeys): an agent cannot create history series of its choosing.
func filterNets(in []proto.NetStat, allowed map[string]bool) []proto.NetStat {
	var out []proto.NetStat
	seen := map[string]bool{}
	for _, ns := range in {
		if !allowed[ns.Key] || seen[ns.Key] || len(out) >= maxNetKeys {
			continue
		}
		seen[ns.Key] = true
		out = append(out, ns)
	}
	return out
}

// onTaskResults validates one frame of task results: only services this node
// runs and ping tasks it is a source of are accepted, at most
// maxResultsPerMsg per frame; timestamps are clamped to the server clock
// (future → now) and results older than maxResultAge are dropped.
func (s *Server) onTaskResults(nodeID string, res []proto.TaskResult) {
	if len(res) > maxResultsPerMsg {
		res = res[len(res)-maxResultsPerMsg:]
	}
	svc, ping := map[string]bool{}, map[string]bool{}
	s.store.mu.RLock()
	if s.store.node(nodeID) == nil {
		s.store.mu.RUnlock()
		return // node deleted: drop its results, write no history
	}
	for _, sv := range s.store.D.Services {
		if contains(sv.Runners, nodeID) {
			svc[sv.ID] = true
		}
	}
	for _, pt := range s.store.D.PingTasks {
		if contains(pt.Sources, nodeID) {
			ping[pt.ID] = true
		}
	}
	s.store.mu.RUnlock()
	now := time.Now()
	for _, tr := range res {
		if (tr.Kind == "svc" && !svc[tr.ID]) || (tr.Kind == "ping" && !ping[tr.ID]) {
			continue
		}
		if tr.At == 0 || tr.At > now.Add(maxResultFutureSk).Unix() {
			tr.At = now.Unix()
		}
		if tr.At < now.Add(-maxResultAge).Unix() {
			continue
		}
		if tr.Kind == "ping" {
			tr.Err = probeReason(tr.Err, tr.OK)
		} else {
			tr.Err = clip(tr.Err, 300)
		}
		s.onTaskResult(nodeID, tr)
	}
}

func (s *Server) onTaskResult(nodeID string, tr proto.TaskResult) {
	if tr.At == 0 {
		tr.At = time.Now().Unix()
	}
	switch tr.Kind {
	case "svc":
		s.recordSvc(tr.ID, nodeID, tr)
	case "ping":
		s.mu.Lock()
		m := s.pingRes[tr.ID]
		if m == nil {
			m = map[string]*taskRes{}
			s.pingRes[tr.ID] = m
		}
		if prev := m[nodeID]; prev == nil || tr.At >= prev.At {
			m[nodeID] = &taskRes{TaskResult: tr, RecvAt: time.Now().Unix()} // a replayed older result never replaces a newer one
		}
		s.mu.Unlock()
		k := "p:" + tr.ID + ":" + nodeID + ":"
		if tr.OK {
			s.hist.Add(k+"ms", tr.At, tr.Ms)
		}
		s.hist.Add(k+"loss", tr.At, tr.Loss)
	}
}

func (s *Server) recordSvc(svcID, runner string, tr proto.TaskResult) {
	s.mu.Lock()
	m := s.svcRes[svcID]
	if m == nil {
		m = map[string]*taskRes{}
		s.svcRes[svcID] = m
	}
	// a replayed result older than the current state only goes to history
	if prev := m[runner]; prev == nil || tr.At >= prev.At {
		r := &taskRes{TaskResult: tr, RecvAt: time.Now().Unix()}
		if !tr.OK {
			r.Fails = 1
			if prev != nil {
				r.Fails = prev.Fails + 1
			}
		}
		if r.CertExpiry == 0 && prev != nil {
			r.CertExpiry = prev.CertExpiry
		}
		m[runner] = r
	}
	s.mu.Unlock()
	k := "s:" + svcID + ":" + runner + ":"
	up := 0.0
	if tr.OK {
		up = 100
		s.hist.Add(k+"ms", tr.At, tr.Ms)
	}
	s.hist.Add(k+"up", tr.At, up)
}

// agentConfig builds the desired config for one node.
func (s *Server) agentConfig(id string) proto.AgentConfig {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	cfg := proto.AgentConfig{ReportInterval: s.store.D.Settings.ReportInterval}
	n := s.store.node(id)
	if n == nil {
		return cfg
	}
	for _, t := range s.store.netsFor(n) {
		cfg.Nets = append(cfg.Nets, t.proto())
	}
	for _, sv := range s.store.D.Services {
		if contains(sv.Runners, id) {
			cfg.Services = append(cfg.Services, proto.ServiceCheck{ID: sv.ID, Type: sv.Type, Target: sv.Target,
				Interval: sv.Interval, Timeout: sv.Timeout, Keyword: sv.Keyword, Insecure: sv.Insecure, NoFollow: sv.NoFollow})
		}
	}
	for _, pt := range s.store.D.PingTasks {
		if !contains(pt.Sources, id) {
			continue
		}
		host := pt.Host
		if pt.TargetNode != "" {
			tn := s.store.node(pt.TargetNode)
			if tn == nil || pt.TargetNode == id {
				continue
			}
			host = firstNonEmpty(tn.Info.IPv4, tn.Info.IPv6)
		}
		if host == "" {
			continue
		}
		cfg.PingTasks = append(cfg.PingTasks, proto.PingTask{ID: pt.ID, Target: proto.Target{Key: pt.ID, Name: pt.Name,
			Host: host, Port: pt.Port, Method: pt.Method, Interval: pt.Interval}})
	}
	return cfg
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// pushConfigAll sends fresh config to every connected agent (live apply).
func (s *Server) pushConfigAll() {
	s.mu.Lock()
	var conns []*agentConn
	for _, r := range s.rt {
		if r.conn != nil {
			conns = append(conns, r.conn)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.push(proto.TypeConfig, s.agentConfig(c.nodeID))
	}
}

func (s *Server) conn(id string) *agentConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.rt[id]; r != nil {
		return r.conn
	}
	return nil
}

func itoa(i int) string { return strconv.Itoa(i) }

// normIPs parses, canonicalises and de-duplicates public IP strings.
func normIPs(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range list {
		for _, p := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' || r == '，' }) {
			p = strings.Trim(strings.TrimSpace(p), "[]")
			if i := strings.IndexByte(p, '/'); i > 0 {
				p = p[:i]
			}
			ip := net.ParseIP(p)
			if ip == nil {
				continue
			}
			k := ip.String()
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// Task-result frames are rate limited per connection by a token bucket: a
// reconnecting agent replays its backlog as a burst of batches (up to
// batchesPerReport back to back, then ~4/s), which a fixed minimum gap would
// silently drop, while a flood is still capped at the sustained rate.
const (
	resultFramesPerSec = 5.0
	resultFrameBurst   = 12.0
)

type tokenBucket struct {
	rate, burst, tokens float64
	last                time.Time
}

func newTokenBucket(rate, burst float64) *tokenBucket {
	return &tokenBucket{rate: rate, burst: burst, tokens: burst}
}

func (b *tokenBucket) allow(now time.Time) bool {
	if !b.last.IsZero() {
		if el := now.Sub(b.last).Seconds(); el > 0 {
			b.tokens += el * b.rate
			if b.tokens > b.burst {
				b.tokens = b.burst
			}
		}
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
