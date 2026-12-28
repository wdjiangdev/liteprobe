package server

import (
	"path/filepath"
	"strings"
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

func testRules() AlertSettings {
	a := AlertSettings{OfflineSec: 60, CPU: 90, Mem: 90, Disk: 90, ResMinutes: 5, Loss: 30, Latency: 300, NetMinutes: 5, TrafficPct: 80, RenewDays: 7, SSLDays: 14}
	MigrateAlert(&a)
	return a
}

func TestNodeChecks(t *testing.T) {
	s := testRules()
	in := RuleInput{ID: "a", Name: "hk", Online: true, EverSeen: true, CPU: 95, Mem: 10, Disk: 10,
		Nets: []NetRule{{Key: "ct", Name: "电信", Avg: 50, Loss: 40}}, TrafficUsed: 85, TrafficQuota: 100, DaysLeft: 3}
	got := map[string]bool{}
	for _, c := range NodeChecks(s, in) {
		got[c.Key] = c.Cond
	}
	want := map[string]bool{"n:a:offline": false, "n:a:cpu": true, "n:a:mem": false, "n:a:disk": false, "n:a:loss:ct": true, "n:a:lat:ct": false, "n:a:traffic": true, "n:a:renew": true}
	for k, v := range want {
		if c, ok := got[k]; !ok || c != v {
			t.Errorf("%s = %v (present %v) want %v", k, c, ok, v)
		}
	}
	in.Muted = true
	if len(NodeChecks(s, in)) != 0 {
		t.Error("muted node produced checks")
	}
	// a disabled rule produces no check; channels and thresholds come from the rule
	s.Rules["cpu"].Enabled = false
	s.Rules["mem"].Threshold, s.Rules["mem"].Channels = 5, []string{"bark1"}
	in.Muted = false
	for _, c := range NodeChecks(s, in) {
		if c.Kind == "cpu" {
			t.Error("disabled cpu rule still checked")
		}
		if c.Kind == "mem" && (!c.Cond || len(c.Channels) != 1) {
			t.Errorf("mem rule: %+v", c)
		}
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

func TestPerNodeOfflineGrace(t *testing.T) {
	s := testRules()
	in := RuleInput{ID: "g", Name: "g", EverSeen: true, OfflineFor: 2 * time.Minute, OfflineGrace: 300, DaysLeft: -9999}
	for _, c := range NodeChecks(s, in) {
		if c.Kind == "offline" && c.Cond {
			t.Fatal("grace 300s ignored")
		}
	}
	in.OfflineFor = 6 * time.Minute
	fired := false
	for _, c := range NodeChecks(s, in) {
		fired = fired || (c.Kind == "offline" && c.Cond)
	}
	if !fired {
		t.Fatal("offline not fired after per-node grace")
	}
}

func TestMigrateLegacyAlertSettings(t *testing.T) {
	a := AlertSettings{Enabled: true, TelegramToken: "123:abc", TelegramChat: "42", WebhookURL: "https://hook.example/x",
		OfflineSec: 120, CPU: 0, Mem: 85, Disk: 95, ResMinutes: 3, Loss: 20, Latency: 0, NetMinutes: 2, TrafficPct: 90, RenewDays: 5, SSLDays: 10, CooldownMin: 30}
	MigrateAlert(&a)
	r := a.Rules
	if r["offline"].Threshold != 120 || r["cpu"].Enabled || !r["mem"].Enabled || r["mem"].Threshold != 85 || r["mem"].Minutes != 3 ||
		r["loss"].Minutes != 2 || r["latency"].Enabled || r["renew"].Threshold != 5 || r["ssl"].Threshold != 10 || !r["service"].Enabled {
		t.Fatalf("rules: %+v", r)
	}
	if len(a.Channels) != 2 || a.Channels[0].Type != "telegram" || a.Channels[0].Token != "123:abc" || a.Channels[1].URL != "https://hook.example/x" {
		t.Fatalf("channels: %+v", a.Channels)
	}
	// legacy fields stay mirrored so an older binary still works after a downgrade
	if a.TelegramToken != "123:abc" || a.WebhookURL == "" || a.OfflineSec != 120 || a.Mem != 85 || a.CPU != 0 {
		t.Fatalf("legacy mirror: %+v", a)
	}
	// migrating again is a no-op; removing a channel removes the legacy copy
	a.Channels = a.Channels[1:]
	MigrateAlert(&a)
	if len(a.Channels) != 1 || a.TelegramToken != "" {
		t.Fatalf("second migrate: %+v", a)
	}
}

// A node whose CPU alert is firing goes offline and comes back healthy:
// exactly one notification ("恢复上线" incl. the CPU recovery), nothing repeated
// while it was offline, nothing afterwards.
func TestRecoveryAfterOffline(t *testing.T) {
	s := testRules()
	a := NewAlerter()
	t0 := time.Unix(1_700_000_000, 0)
	step := func(in RuleInput, at time.Duration) []Event {
		off := map[string]bool{}
		if !in.Online {
			off[in.ID] = true
		}
		var out []Event
		for _, e := range a.Cycle(NodeChecks(s, in), time.Hour, t0.Add(at), off) {
			if !e.NoNotify {
				out = append(out, e)
			}
		}
		return out
	}
	hot := RuleInput{ID: "n1", Name: "box", Online: true, EverSeen: true, CPU: 99, DaysLeft: -9999}
	step(hot, 0)
	if ev := step(hot, 5*time.Minute); len(ev) != 1 || ev[0].Kind != "cpu" || ev[0].State != "firing" {
		t.Fatalf("cpu should fire: %+v", ev)
	}
	down := RuleInput{ID: "n1", Name: "box", EverSeen: true, DaysLeft: -9999}
	for i := 0; i < 30; i++ { // 5 minutes offline, every 10s
		down.OfflineFor = time.Duration(i*10) * time.Second
		ev := step(down, 6*time.Minute+time.Duration(i*10)*time.Second)
		for _, e := range ev {
			if e.Kind != "offline" || e.State != "firing" {
				t.Fatalf("unexpected while offline: %+v", e)
			}
		}
	}
	if len(a.Firing()) != 2 {
		t.Fatalf("cpu state dropped while offline: %v", a.Firing())
	}
	ok := RuleInput{ID: "n1", Name: "box", Online: true, EverSeen: true, CPU: 10, DaysLeft: -9999}
	ev := step(ok, 12*time.Minute)
	if len(ev) != 1 || ev[0].Kind != "offline" || ev[0].State != "resolved" || !strings.Contains(ev[0].Message, "CPU 使用率恢复正常") {
		t.Fatalf("want one merged recovery, got %+v", ev)
	}
	for i := 1; i < 10; i++ {
		if ev := step(ok, 12*time.Minute+time.Duration(i*10)*time.Second); len(ev) != 0 {
			t.Fatalf("spam after recovery: %+v", ev)
		}
	}
}

func TestFiringStateSurvivesRestart(t *testing.T) {
	s := testRules()
	path := filepath.Join(t.TempDir(), "alert_state.json")
	t0 := time.Unix(1_700_000_000, 0)
	down := RuleInput{ID: "n1", Name: "box", EverSeen: true, OfflineFor: 2 * time.Minute, DaysLeft: -9999}
	a := NewAlerter()
	if ev := a.Cycle(NodeChecks(s, down), time.Hour, t0, map[string]bool{"n1": true}); len(ev) != 1 {
		t.Fatalf("fire: %+v", ev)
	}
	if err := a.SaveFiring(path); err != nil {
		t.Fatal(err)
	}
	b := NewAlerter() // restarted server
	if err := b.LoadFiring(path); err != nil {
		t.Fatal(err)
	}
	if ev := b.Cycle(NodeChecks(s, down), time.Hour, t0.Add(time.Minute), map[string]bool{"n1": true}); len(ev) != 0 {
		t.Fatalf("re-fired after restart: %+v", ev)
	}
	up := RuleInput{ID: "n1", Name: "box", Online: true, EverSeen: true, DaysLeft: -9999}
	if ev := b.Cycle(NodeChecks(s, up), time.Hour, t0.Add(2*time.Minute), nil); len(ev) != 1 || ev[0].State != "resolved" {
		t.Fatalf("no recovery after restart: %+v", ev)
	}
}

func TestPruneDropsDisabledRules(t *testing.T) {
	s := testRules()
	a := NewAlerter()
	t0 := time.Unix(1_700_000_000, 0)
	hot := RuleInput{ID: "n1", Name: "box", Online: true, EverSeen: true, CPU: 99, DaysLeft: -9999}
	a.Cycle(NodeChecks(s, hot), 0, t0, nil)
	a.Cycle(NodeChecks(s, hot), 0, t0.Add(6*time.Minute), nil)
	s.Rules["cpu"].Enabled = false
	if ev := a.Cycle(NodeChecks(s, hot), 0, t0.Add(7*time.Minute), nil); len(ev) != 0 || len(a.Firing()) != 0 {
		t.Fatalf("disabled rule: ev %+v firing %v", ev, a.Firing())
	}
}

func TestRenderTemplate(t *testing.T) {
	e := Event{Kind: "cpu", State: "firing", NodeName: "hk", Title: "🔴 告警", Message: "CPU 高", Time: 1_700_000_000}
	got := RenderTemplate("{{state}}|{{kind}}|{{node}}|{{site}}|{{message}}|{{time}}", e, "我的探针", time.UTC)
	if got != "告警|CPU|hk|我的探针|CPU 高|2023-11-14 22:13:20" {
		t.Fatal(got)
	}
}
