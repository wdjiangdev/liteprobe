package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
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
}

func (c *agentConn) push(t string, v any) {
	b, err := proto.Encode(t, v)
	if err != nil {
		return
	}
	select {
	case c.send <- b:
	default: // slow agent: drop
	}
}

func (c *agentConn) writer() {
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case b := <-c.send:
			c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.ws.WriteMessage(websocket.TextMessage, b); err != nil {
				c.ws.Close()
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

// clientIP returns the visitor address. Forwarding headers (CF-Connecting-IP,
// X-Real-IP, X-Forwarded-For) are only believed when the TCP peer is a trusted
// proxy; anyone else could put any address in them.
func (s *Server) clientIP(r *http.Request) string { return clientIPFrom(r, s.trusted) }

func clientIPFrom(r *http.Request, trusted []*net.IPNet) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	peer := net.ParseIP(h)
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

func (s *Server) handleAgentWS(w http.ResponseWriter, r *http.Request) {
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
	c := &agentConn{ws: ws, send: make(chan []byte, 64), nodeID: node.ID, arch: hello.Arch, closed: make(chan struct{})}
	go c.writer()

	s.store.mu.Lock()
	n := s.store.node(node.ID)
	oldIP := n.Info.IPv4 + n.Info.IPv6
	n.Info = proto2info(hello, n.Info)
	fillRemote(&n.Info, remote)
	n.Info.LastSeen = time.Now().Unix()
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
	rt.connectedAt = time.Now().Unix()
	s.mu.Unlock()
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
		s.store.mu.Lock()
		if n := s.store.node(node.ID); n != nil {
			n.Info.LastSeen = time.Now().Unix()
		}
		s.store.mu.Unlock()
		log.Printf("agent disconnected: %s (%s)", name, node.ID)
	}()

	ws.SetPongHandler(func(string) error { ws.SetReadDeadline(time.Now().Add(90 * time.Second)); return nil })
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
			c.push(proto.TypePong, nil)
		case proto.TypeReport:
			var rep proto.Report
			if json.Unmarshal(env.D, &rep) == nil {
				s.onReport(node.ID, &rep)
			}
		case proto.TypeTaskResult:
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
// claims pending (待接入) ones: same machine id on a pending node → claim a
// pending node by public IP → claim one by exact --name → create a new node.
// A machine id that belongs to an already claimed node is refused.
func (s *Server) authAgent(h proto.Hello, remote string) (*Node, string, string) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if h.Token == "" {
		return nil, "", ""
	}
	if n := s.store.nodeByToken(h.Token); n != nil {
		return n, "", ""
	}
	g := s.store.groupByRegToken(h.Token)
	if g == nil {
		return nil, "", ""
	}
	if h.MachineID != "" {
		for _, n := range s.store.D.Nodes {
			if n.Info.MachineID != h.MachineID {
				continue
			}
			if !n.Pending {
				log.Printf("refused registration of %s from %s: machine id belongs to node %s (%s)", h.Hostname, remote, n.Name, n.ID)
				return nil, "", errMachineTaken
			}
			if h.Token != s.store.D.Settings.RegToken && n.GroupID != g.ID {
				continue // a group token only claims pending nodes of its own group
			}
			n.Pending = false
			log.Printf("node %s (%s) claimed by agent %s via machine id", n.Name, n.ID, h.Hostname)
			return n, n.Token, ""
		}
	}
	if n := s.store.claimPending(h, remote); n != nil {
		return n, n.Token, ""
	}
	name := strings.TrimSpace(h.Name)
	if name == "" {
		name = h.Hostname
	}
	if name == "" || name == "(none)" || name == "localhost" {
		name = "node-" + RandHex(2)
	}
	n := &Node{ID: s.store.newNodeID(), Name: clip(name, 100), Token: RandHex(16), GroupID: g.ID, ResetDay: 1, Mode: "sum", Currency: "CNY", Sort: len(s.store.D.Nodes)}
	s.store.D.Nodes = append(s.store.D.Nodes, n)
	log.Printf("auto-registered node %s (%s) in group %s", name, n.ID, g.Name)
	return n, n.Token, ""
}

// claimPending binds a registering agent to a pending imported node whose known
// public IP matches the agent's (reported or connection) address, or whose name
// equals --name. Caller holds the store write lock.
func (s *Store) claimPending(h proto.Hello, remote string) *Node {
	var mine []string
	for _, ip := range normIPs([]string{h.IPv4, h.IPv6, remote}) {
		if p := net.ParseIP(ip); p != nil && !p.IsLoopback() && !p.IsPrivate() && !p.IsUnspecified() {
			mine = append(mine, ip)
		}
	}
	claim := func(n *Node, how string) *Node {
		n.Pending = false
		log.Printf("node %s (%s) claimed by agent %s via %s", n.Name, n.ID, h.Hostname, how)
		return n
	}
	// An address is only used when exactly one node lists it as a claim IP and
	// no connected node already reports it. Addresses shared by several machines
	// (NAT boxes behind one IPv4, or a sibling that was already claimed) are
	// ambiguous and never claim anything; IPv6 is tried first since it is usually unique.
	owners := map[string][]*Node{}
	taken := map[string]bool{}
	for _, n := range s.D.Nodes {
		for _, ip := range normIPs(n.ClaimIPs) {
			owners[ip] = append(owners[ip], n)
		}
		if !n.Pending {
			for _, ip := range normIPs([]string{n.Info.IPv4, n.Info.IPv6}) {
				taken[ip] = true
			}
		}
	}
	for _, v6 := range []bool{true, false} {
		for _, ip := range mine {
			if (net.ParseIP(ip).To4() == nil) != v6 || taken[ip] {
				continue
			}
			if o := owners[ip]; len(o) == 1 && o[0].Pending {
				return claim(o[0], "IP")
			}
		}
	}
	if name := strings.TrimSpace(h.Name); name != "" {
		for _, n := range s.D.Nodes {
			if n.Pending && strings.TrimSpace(n.Name) == name {
				return claim(n, "name")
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

func (s *Server) onReport(id string, rep *proto.Report) {
	now := time.Now()
	ts := now.Unix() // history uses the server's receive time, never the agent clock
	s.store.mu.RLock()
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
		tr.Err = clip(tr.Err, 300)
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
