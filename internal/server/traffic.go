package server

import "time"

// Traffic is the persisted monthly traffic counter of one node.
// The agent reports raw interface counters (since boot); the server adds
// positive deltas so agent restarts, reboots and counter wraps lose nothing.
type Traffic struct {
	PeriodStart int64  `json:"period_start"` // unix seconds of the current billing period start
	In          uint64 `json:"in"`
	Out         uint64 `json:"out"`
	LastRawIn   uint64 `json:"last_raw_in"`
	LastRawOut  uint64 `json:"last_raw_out"`
	HasLast     bool   `json:"has_last"`
}

// PeriodStart returns the start (00:00 local) of the billing period that
// contains now, for a monthly reset on resetDay (clamped to month length).
func PeriodStart(now time.Time, resetDay int) time.Time {
	if resetDay < 1 {
		resetDay = 1
	}
	y, m, _ := now.Date()
	start := resetDate(y, m, resetDay, now.Location())
	if now.Before(start) {
		start = resetDate(y, m-1, resetDay, now.Location())
	}
	return start
}

// NextReset returns the start of the next period.
func NextReset(now time.Time, resetDay int) time.Time {
	ps := PeriodStart(now, resetDay)
	if resetDay < 1 {
		resetDay = 1
	}
	return resetDate(ps.Year(), ps.Month()+1, resetDay, now.Location())
}

func resetDate(y int, m time.Month, day int, loc *time.Location) time.Time {
	first := time.Date(y, m, 1, 0, 0, 0, 0, loc)
	last := first.AddDate(0, 1, -1).Day()
	if day > last {
		day = last
	}
	return time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, loc)
}

// Update applies a new raw counter reading.
func (t *Traffic) Update(rawIn, rawOut uint64, now time.Time, resetDay int) {
	ps := PeriodStart(now, resetDay).Unix()
	if t.PeriodStart != ps {
		if t.PeriodStart != 0 && ps > t.PeriodStart {
			t.In, t.Out = 0, 0
		}
		t.PeriodStart = ps
	}
	if t.HasLast {
		t.In += delta(rawIn, t.LastRawIn)
		t.Out += delta(rawOut, t.LastRawOut)
	}
	t.LastRawIn, t.LastRawOut, t.HasLast = rawIn, rawOut, true
}

// delta: if the counter went backwards the host rebooted (or the counter
// wrapped) — count the new value from zero.
func delta(cur, last uint64) uint64 {
	if cur >= last {
		return cur - last
	}
	return cur
}

// Used returns counted bytes according to mode.
func (t *Traffic) Used(mode string) uint64 {
	switch mode {
	case "in":
		return t.In
	case "out":
		return t.Out
	case "max":
		if t.In > t.Out {
			return t.In
		}
		return t.Out
	default: // sum
		return t.In + t.Out
	}
}
