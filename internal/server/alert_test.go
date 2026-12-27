package server

import (
	"testing"
	"time"
)

func TestStepDurationCooldownRecovery(t *testing.T) {
	a := NewAlerter()
	t0 := time.Unix(1_700_000_000, 0)
	dur, cd := 5*time.Minute, 30*time.Minute
	if r := a.Step("k", true, dur, cd, t0); r != "" {
		t.Fatalf("fired immediately: %q", r)
	}
	if r := a.Step("k", true, dur, cd, t0.Add(4*time.Minute)); r != "" {
		t.Fatalf("fired before duration: %q", r)
	}
	if r := a.Step("k", true, dur, cd, t0.Add(5*time.Minute)); r != "firing" {
		t.Fatalf("want firing, got %q", r)
	}
	if r := a.Step("k", true, dur, cd, t0.Add(10*time.Minute)); r != "" {
		t.Fatalf("dedupe failed: %q", r)
	}
	if r := a.Step("k", true, dur, cd, t0.Add(36*time.Minute)); r != "repeat" {
		t.Fatalf("want repeat after cooldown, got %q", r)
	}
	if r := a.Step("k", false, dur, cd, t0.Add(37*time.Minute)); r != "resolved" {
		t.Fatalf("want resolved, got %q", r)
	}
	if r := a.Step("k", false, dur, cd, t0.Add(38*time.Minute)); r != "" {
		t.Fatalf("double resolve: %q", r)
	}
}

func TestFlappingDoesNotFire(t *testing.T) {
	a := NewAlerter()
	t0 := time.Unix(1_700_000_000, 0)
	for i := 0; i < 20; i++ {
		cond := i%2 == 0
		if r := a.Step("k", cond, 2*time.Minute, 0, t0.Add(time.Duration(i)*time.Minute)); r != "" {
			t.Fatalf("flapping fired at %d: %q", i, r)
		}
	}
}

func TestNodeChecks(t *testing.T) {
	s := AlertSettings{OfflineSec: 60, CPU: 90, Mem: 90, Disk: 90, ResMinutes: 5, Loss: 30, Latency: 300, NetMinutes: 5, TrafficPct: 80, RenewDays: 7}
	in := RuleInput{ID: "a", Name: "hk", Online: true, EverSeen: true, CPU: 95, Mem: 10, Disk: 10,
		Nets: []NetRule{{Key: "ct", Name: "电信", Avg: 50, Loss: 40}}, TrafficUsed: 85, TrafficQuota: 100, DaysLeft: 3}
	got := map[string]bool{}
	for _, c := range NodeChecks(s, in) {
		got[c.Key] = c.Cond
	}
	want := map[string]bool{"n:a:offline": false, "n:a:cpu": true, "n:a:mem": false, "n:a:disk": false, "n:a:net:ct": true, "n:a:traffic": true, "n:a:renew": true}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v want %v", k, got[k], v)
		}
	}
	in.Muted = true
	if len(NodeChecks(s, in)) != 0 {
		t.Error("muted node produced checks")
	}
	// offline: resource checks skipped, offline fires once threshold passed
	in = RuleInput{ID: "b", Name: "x", EverSeen: true, Online: false, OfflineFor: 2 * time.Minute, DaysLeft: -9999}
	a := NewAlerter()
	ev := a.Evaluate(NodeChecks(s, in), time.Hour, time.Unix(1_700_000_000, 0))
	if len(ev) != 1 || ev[0].Kind != "offline" || ev[0].State != "firing" {
		t.Fatalf("offline events: %+v", ev)
	}
	in.Online, in.OfflineFor = true, 0
	ev = a.Evaluate(NodeChecks(s, in), time.Hour, time.Unix(1_700_000_030, 0))
	if len(ev) != 1 || ev[0].State != "resolved" {
		t.Fatalf("online events: %+v", ev)
	}
}
