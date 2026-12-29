package agent

import (
	"context"
	"crypto/tls"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func insecureTLS() *tls.Config { return &tls.Config{InsecureSkipVerify: true} }

var safeTarget = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-:]{0,252}$`)

// trace runs a traceroute. Only a validated host/IP is accepted; no shell
// is involved and the target is passed after "--" to block option injection.
func (a *Agent) trace(req proto.TraceRequest, conn *websocket.Conn) {
	res := proto.TraceResult{ID: req.ID, Target: req.Target}
	if !safeTarget.MatchString(req.Target) {
		res.Err, res.Done = "invalid target", true
		a.sendOn(conn, proto.TypeTraceRes, res)
		return
	}
	select {
	case a.traceSem <- struct{}{}:
		defer func() { <-a.traceSem }()
	default:
		res.Err, res.Done = "too many concurrent traces", true
		a.sendOn(conn, proto.TypeTraceRes, res)
		return
	}
	max := req.MaxHop
	if max <= 0 || max > 64 {
		max = 30
	}
	err := a.icmpTrace(&res, max, conn)
	if err != nil {
		res.Hops = nil
		a.systemTrace(&res, max, err)
	}
	res.Done = true
	a.sendOn(conn, proto.TypeTraceRes, res)
}

func (a *Agent) icmpTrace(res *proto.TraceResult, max int, conn *websocket.Conn) error {
	ipa, err := net.ResolveIPAddr("ip4", res.Target)
	if err != nil {
		return err
	}
	c, err := icmp.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return err
	}
	defer c.Close()
	pc := c.IPv4PacketConn()
	res.Method = "icmp"
	id := os.Getpid() & 0xffff
	buf := make([]byte, 1500)
	for ttl := 1; ttl <= max; ttl++ {
		pc.SetTTL(ttl)
		msg := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: id, Seq: ttl, Data: []byte("liteprobe-trace")}}
		b, _ := msg.Marshal(nil)
		start := time.Now()
		if _, err := c.WriteTo(b, ipa); err != nil {
			return err
		}
		hop := proto.Hop{TTL: ttl, Addr: "*"}
		deadline := start.Add(2 * time.Second)
		c.SetReadDeadline(deadline)
		reached := false
		for {
			n, peer, err := c.ReadFrom(buf)
			if err != nil {
				break
			}
			rm, err := icmp.ParseMessage(1, buf[:n])
			if err != nil {
				continue
			}
			match := false
			switch body := rm.Body.(type) {
			case *icmp.Echo:
				match = rm.Type == ipv4.ICMPTypeEchoReply && body.ID == id && body.Seq == ttl
				reached = match
			case *icmp.TimeExceeded:
				match = innerSeq(body.Data, id) == ttl
			case *icmp.DstUnreach:
				match = innerSeq(body.Data, id) == ttl
				reached = match
			}
			if match {
				hop.Addr = peer.String()
				hop.Ms = float64(time.Since(start).Microseconds()) / 1000
				break
			}
			if time.Now().After(deadline) {
				break
			}
		}
		res.Hops = append(res.Hops, hop)
		a.sendOn(conn, proto.TypeTraceRes, *res) // progressive update
		if reached {
			break
		}
	}
	return nil
}

// innerSeq extracts the echo seq from the original datagram quoted in an ICMP error.
func innerSeq(data []byte, id int) int {
	if len(data) < 28 {
		return -1
	}
	ihl := int(data[0]&0x0f) * 4
	if len(data) < ihl+8 || data[9] != 1 {
		return -1
	}
	e := data[ihl:]
	if int(e[4])<<8|int(e[5]) != id {
		return -1
	}
	return int(e[6])<<8 | int(e[7])
}

var hopLine = regexp.MustCompile(`^\s*(\d+)\.?\|?-*\s+(\S+)\s*(.*)$`)
var msRe = regexp.MustCompile(`([\d.]+)\s*ms`)

// systemTrace falls back to traceroute / mtr from PATH (fixed arguments).
func (a *Agent) systemTrace(res *proto.TraceResult, max int, icmpErr error) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if p, err := exec.LookPath("traceroute"); err == nil {
		res.Method = "traceroute"
		cmd = exec.CommandContext(ctx, p, "-n", "-q", "1", "-w", "2", "-m", itoa(max), "--", res.Target)
	} else if p, err := exec.LookPath("mtr"); err == nil {
		res.Method = "mtr"
		cmd = exec.CommandContext(ctx, p, "-r", "-n", "-c", "1", "-m", itoa(max), "--", res.Target)
	} else {
		res.Err = "内置 ICMP 追踪失败（" + icmpErr.Error() + "），且系统未安装 traceroute/mtr"
		return
	}
	out, err := cmd.CombinedOutput()
	res.Raw = string(out)
	if len(res.Raw) > 8000 {
		res.Raw = res.Raw[:8000]
	}
	if err != nil && len(out) == 0 {
		res.Err = err.Error()
		return
	}
	for _, l := range strings.Split(res.Raw, "\n") {
		m := hopLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		h := proto.Hop{TTL: atoi(m[1]), Addr: m[2]}
		if h.Addr == "???" {
			h.Addr = "*"
		}
		if mm := msRe.FindStringSubmatch(m[3]); mm != nil {
			h.Ms = atof(mm[1])
		} else if f := strings.Fields(m[3]); res.Method == "mtr" && len(f) >= 4 {
			h.Ms = atof(f[3])
		}
		if h.TTL > 0 {
			res.Hops = append(res.Hops, h)
		}
	}
}
