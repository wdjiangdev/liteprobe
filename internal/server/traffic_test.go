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
	tr.Update(1000, 500, d, 1) // first reading: baseline only
	if tr.In != 0 || tr.Out != 0 {
		t.Fatalf("baseline counted: %+v", tr)
	}
	tr.Update(3000, 1500, d.Add(time.Minute), 1)
	if tr.In != 2000 || tr.Out != 1000 {
		t.Fatalf("delta: %+v", tr)
	}
	// host reboot: counters restart from small values
	tr.Update(400, 100, d.Add(2*time.Minute), 1)
	if tr.In != 2400 || tr.Out != 1100 {
		t.Fatalf("after reboot: %+v", tr)
	}
	if tr.Used("sum") != 3500 || tr.Used("max") != 2400 || tr.Used("in") != 2400 || tr.Used("out") != 1100 {
		t.Fatalf("modes wrong")
	}
	// next billing period: counters zeroed, delta from last raw still counted into new period
	tr.Update(1400, 600, time.Date(2026, 6, 1, 0, 0, 30, 0, loc), 1)
	if tr.In != 1000 || tr.Out != 500 {
		t.Fatalf("rollover: %+v", tr)
	}
	if tr.PeriodStart != time.Date(2026, 6, 1, 0, 0, 0, 0, loc).Unix() {
		t.Fatalf("period start not moved")
	}
}
