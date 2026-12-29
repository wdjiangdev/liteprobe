package agent

import (
	"math"
	"testing"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func TestJitterBackoffBounds(t *testing.T) {
	d := time.Minute
	if got := jitterBackoff(d, 0); got != 45*time.Second {
		t.Fatalf("frac=0: %s, want 45s (-25%%)", got)
	}
	if got := jitterBackoff(d, 0.5); got != d {
		t.Fatalf("frac=0.5: %s, want %s", got, d)
	}
	if got := jitterBackoff(d, 0.999999); got <= d || got > 75*time.Second {
		t.Fatalf("frac~1: %s, want within (60s,75s]", got)
	}
	// out-of-range fractions are clamped, never negative or >= +25%
	if got := jitterBackoff(d, -3); got != 45*time.Second {
		t.Fatalf("frac<0: %s", got)
	}
	if got := jitterBackoff(d, 7); got > 75*time.Second {
		t.Fatalf("frac>1: %s", got)
	}
}

func TestSanitizeAgentConfigClamps(t *testing.T) {
	big := proto.AgentConfig{ReportInterval: math.MaxInt32}
	for i := 0; i < maxTasksPerKind+50; i++ {
		big.Nets = append(big.Nets, proto.Target{Key: "k", Host: "h", Port: 99999, Interval: math.MaxInt32})
		big.PingTasks = append(big.PingTasks, proto.PingTask{ID: "p", Target: proto.Target{Host: "h", Port: -1, Interval: math.MaxInt32}})
		big.Services = append(big.Services, proto.ServiceCheck{ID: "s", Interval: math.MaxInt32, Timeout: math.MaxInt32})
	}
	c, truncated := sanitizeAgentConfig(big)
	if !truncated {
		t.Fatal("want truncated=true")
	}
	if c.ReportInterval != maxReportInterval {
		t.Fatalf("report interval %d", c.ReportInterval)
	}
	if len(c.Nets) != maxTasksPerKind || len(c.PingTasks) != maxTasksPerKind || len(c.Services) != maxTasksPerKind {
		t.Fatalf("counts %d/%d/%d", len(c.Nets), len(c.PingTasks), len(c.Services))
	}
	if c.Nets[0].Interval != maxNetInterval || c.Nets[0].Port != 80 {
		t.Fatalf("net %+v", c.Nets[0])
	}
	if c.PingTasks[0].Target.Interval != maxPingInterval || c.PingTasks[0].Target.Port != 80 {
		t.Fatalf("ping %+v", c.PingTasks[0].Target)
	}
	if c.Services[0].Interval != maxSvcInterval || c.Services[0].Timeout != 10 {
		t.Fatalf("svc %+v", c.Services[0])
	}
	// normal values pass through untouched
	ok, truncated := sanitizeAgentConfig(proto.AgentConfig{
		ReportInterval: 2,
		Nets:           []proto.Target{{Key: "ct", Host: "h", Port: 80, Interval: 3}},
		Services:       []proto.ServiceCheck{{ID: "s", Interval: 60, Timeout: 10}},
	})
	if truncated || ok.ReportInterval != 2 || ok.Nets[0].Interval != 3 || ok.Services[0].Timeout != 10 {
		t.Fatalf("normal config mangled: %+v truncated=%v", ok, truncated)
	}
}

func TestMergeIPsKeepsKnownOnFailure(t *testing.T) {
	v4, v6, changed := mergeIPs("1.2.3.4", "2001:db8::1", "", "")
	if v4 != "1.2.3.4" || v6 != "2001:db8::1" || changed {
		t.Fatalf("failure cleared known IPs: %q %q changed=%v", v4, v6, changed)
	}
	v4, v6, changed = mergeIPs("1.2.3.4", "", "5.6.7.8", "")
	if v4 != "5.6.7.8" || v6 != "" || !changed {
		t.Fatalf("new v4: %q %q changed=%v", v4, v6, changed)
	}
	v4, v6, changed = mergeIPs("", "", "", "2001:db8::2")
	if v4 != "" || v6 != "2001:db8::2" || !changed {
		t.Fatalf("first v6: %q %q changed=%v", v4, v6, changed)
	}
}

func TestCPUPctCounterWrap(t *testing.T) {
	if got := cpuPctFromCounters(1000, 800, 1200, 900); got != 50 {
		t.Fatalf("normal: %v, want 50", got)
	}
	// total went backwards (wrap/reset): frame is 0, not a huge/negative value
	if got := cpuPctFromCounters(1000, 800, 10, 5); got != 0 {
		t.Fatalf("total wrap: %v", got)
	}
	// idle went backwards while total advanced (unsigned underflow before)
	if got := cpuPctFromCounters(1000, 800, 1200, 100); got != 0 {
		t.Fatalf("idle wrap: %v", got)
	}
	// idle advanced more than total
	if got := cpuPctFromCounters(1000, 800, 1100, 950); got != 0 {
		t.Fatalf("idle>total delta: %v", got)
	}
	if got := cpuPctFromCounters(0, 0, 1200, 900); got != 0 {
		t.Fatalf("first frame: %v", got)
	}
}
