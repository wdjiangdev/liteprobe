package server

import (
	"testing"
	"time"
)

func TestPeriodStart(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	cases := []struct {
		now  time.Time
		day  int
		want time.Time
	}{
		{time.Date(2026, 3, 15, 10, 0, 0, 0, loc), 10, time.Date(2026, 3, 10, 0, 0, 0, 0, loc)},
		{time.Date(2026, 3, 5, 10, 0, 0, 0, loc), 10, time.Date(2026, 2, 10, 0, 0, 0, 0, loc)},
		{time.Date(2026, 3, 1, 0, 0, 0, 0, loc), 31, time.Date(2026, 2, 28, 0, 0, 0, 0, loc)}, // clamp
		{time.Date(2026, 1, 3, 0, 0, 0, 0, loc), 5, time.Date(2025, 12, 5, 0, 0, 0, 0, loc)},
		{time.Date(2026, 4, 30, 23, 0, 0, 0, loc), 31, time.Date(2026, 4, 30, 0, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		if got := PeriodStart(c.now, c.day); !got.Equal(c.want) {
			t.Errorf("PeriodStart(%v,%d)=%v want %v", c.now, c.day, got, c.want)
		}
	}
	if nr := NextReset(time.Date(2026, 1, 31, 12, 0, 0, 0, loc), 31); !nr.Equal(time.Date(2026, 2, 28, 0, 0, 0, 0, loc)) {
		t.Errorf("NextReset = %v", nr)
	}
}

func TestTrafficCounterResetAndRollover(t *testing.T) {
	loc := time.UTC
	var tr Traffic
	d := time.Date(2026, 5, 20, 0, 0, 0, 0, loc)
	tr.Update(1000, 500, 10000, d, 1) // first reading: baseline only
	if tr.In != 0 || tr.Out != 0 {
		t.Fatalf("baseline counted: %+v", tr)
	}
	tr.Update(3000, 1500, 10060, d.Add(time.Minute), 1)
	if tr.In != 2000 || tr.Out != 1000 {
		t.Fatalf("delta: %+v", tr)
	}
	// host reboot: counters restart from small values
	tr.Update(400, 100, 120, d.Add(2*time.Minute), 1) // uptime dropped: reboot
	if tr.In != 2400 || tr.Out != 1100 {
		t.Fatalf("after reboot: %+v", tr)
	}
	if tr.Used("sum") != 3500 || tr.Used("max") != 2400 || tr.Used("in") != 2400 || tr.Used("out") != 1100 {
		t.Fatalf("modes wrong")
	}
	// next billing period: counters zeroed; an increment spanning the boundary
	// is split by time (last reading 30s before, this one 30s after → half)
	tr.Update(400, 100, 99940, time.Date(2026, 5, 31, 23, 59, 30, 0, loc), 1)
	tr.Update(1400, 600, 100000, time.Date(2026, 6, 1, 0, 0, 30, 0, loc), 1)
	if tr.In != 500 || tr.Out != 250 {
		t.Fatalf("rollover: %+v", tr)
	}
	if tr.PeriodStart != time.Date(2026, 6, 1, 0, 0, 0, 0, loc).Unix() {
		t.Fatalf("period start not moved")
	}
}

// A summed counter dropping without a reboot (virtual interface removed or
// recreated, e.g. fanout fov* veth pairs) must not re-add the remaining
// total; that used to inflate a node's monthly traffic to terabytes.
func TestTrafficInterfaceChurnDoesNotInflate(t *testing.T) {
	loc := time.UTC
	var tr Traffic
	d := time.Date(2026, 5, 20, 0, 0, 0, 0, loc)
	tr.Update(18_000_000_000, 8_000_000_000, 100000, d, 1) // baseline
	tr.Update(18_100_000_000, 8_100_000_000, 100060, d.Add(time.Minute), 1)
	if tr.In != 100_000_000 || tr.Out != 100_000_000 {
		t.Fatalf("delta: %+v", tr)
	}
	// fov interface recreated: summed counters drop, uptime keeps rising
	tr.Update(17_900_000_000, 5_700_000_000, 100120, d.Add(2*time.Minute), 1)
	if tr.In != 100_000_000 || tr.Out != 100_000_000 {
		t.Fatalf("churn inflated traffic: %+v", tr)
	}
	// normal growth from the new baseline counts again
	tr.Update(17_950_000_000, 5_750_000_000, 100180, d.Add(3*time.Minute), 1)
	if tr.In != 150_000_000 || tr.Out != 150_000_000 {
		t.Fatalf("after churn: %+v", tr)
	}
	// unknown uptime (0) must not look like a reboot either
	tr.Update(1_000_000, 1_000_000, 0, d.Add(4*time.Minute), 1)
	if tr.In != 150_000_000 || tr.Out != 150_000_000 {
		t.Fatalf("zero uptime inflated traffic: %+v", tr)
	}
}

func TestTrafficSplitAcrossBoundaryAfterGap(t *testing.T) {
	loc := time.UTC
	var tr Traffic
	tr.Update(0, 0, 1000, time.Date(2026, 5, 31, 18, 0, 0, 0, loc), 1)
	// agent was away for 12 hours, 6 of them in the new period
	tr.Update(1200, 2400, 44200, time.Date(2026, 6, 1, 6, 0, 0, 0, loc), 1)
	if tr.In != 600 || tr.Out != 1200 {
		t.Fatalf("split: %+v", tr)
	}
}

func TestTrafficSettingsChangeRecomputes(t *testing.T) {
	loc := time.UTC
	// 1 GB/day steady traffic history
	perDay := uint64(1 << 30)
	integ := func(from, to int64) (uint64, uint64) {
		d := uint64(to-from) * perDay / 86400
		return d, d / 2
	}
	var tr Traffic
	day := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, loc) }
	tr.UpdateCfg(0, 0, 1000, day(1), 1, "1|UTC", integ)
	tr.UpdateCfg(28*perDay, 14*perDay, 2000, day(29), 1, "1|UTC", integ) // 28 days counted
	if tr.In != 28*perDay {
		t.Fatalf("setup: %+v", tr)
	}
	// reset day moved 1 → 15 on the 29th: the period now starts Dec 15 00:00,
	// so the 14 days before it come off — the counter is not zeroed
	tr.Align(day(29), 15, "15|UTC", integ)
	want := 14 * perDay
	if tr.In != want || tr.PeriodStart != time.Date(2026, 12, 15, 0, 0, 0, 0, loc).Unix() {
		t.Fatalf("reset day change: in=%d want %d (%+v)", tr.In, want, tr)
	}
	// and back to 1: the days in between are added again from history
	tr.Align(day(29), 1, "1|UTC", integ)
	if tr.In != 28*perDay || tr.PeriodStart != time.Date(2026, 12, 1, 0, 0, 0, 0, loc).Unix() {
		t.Fatalf("back to day 1: %d", tr.In)
	}
	// timezone change moves the start a few hours, never zeroes
	east := time.FixedZone("UTC+8", 8*3600)
	before := tr.In
	tr.Align(day(29).In(east), 1, "1|UTC+8", integ)
	if tr.In == 0 || tr.In > before+perDay {
		t.Fatalf("tz change: %d (before %d)", tr.In, before)
	}
	// a natural rollover with unchanged settings still starts from zero
	tr.UpdateCfg(29*perDay, 15*perDay, 3000, time.Date(2027, 1, 1, 0, 0, 1, 0, east), 1, "1|UTC+8", integ)
	if tr.PeriodStart != time.Date(2027, 1, 1, 0, 0, 0, 0, east).Unix() || tr.In > perDay {
		t.Fatalf("rollover after tz change: %+v", tr)
	}
	// legacy data without a settings key adopts the key without recomputing
	old := Traffic{PeriodStart: time.Date(2026, 12, 1, 0, 0, 0, 0, loc).Unix(), In: 5, Out: 6, HasLast: true}
	old.Align(day(29), 1, "1|UTC", integ)
	if old.In != 5 || old.Out != 6 || old.Cfg != "1|UTC" {
		t.Fatalf("legacy: %+v", old)
	}
}
