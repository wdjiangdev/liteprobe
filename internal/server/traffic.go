package server

import (
	"strconv"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/history"
)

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
	// LastUptime is the host uptime (seconds) at the last reading; it
	// distinguishes a reboot (counters restart from zero) from an
	// interface being removed/recreated (summed counter drops).
	LastUptime uint64 `json:"last_uptime,omitempty"`
	// LastAt is when the last reading arrived (server time); an increment
	// whose interval spans a period boundary is split by time.
	LastAt int64 `json:"last_at,omitempty"`
	// Cfg identifies the period settings (reset day + timezone) PeriodStart
	// was computed with; when they change the period is recomputed, not zeroed.
	Cfg string `json:"cfg,omitempty"`
}

// Integrator returns the bytes transferred in [from, to) according to the
// rate history (used to move a period boundary after a settings change).
type Integrator func(from, to int64) (in, out uint64)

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

// Update applies a new raw counter reading. uptime is the host uptime in
// seconds from the same report (0 = unknown).
func (t *Traffic) Update(rawIn, rawOut, uptime uint64, now time.Time, resetDay int) {
	t.UpdateCfg(rawIn, rawOut, uptime, now, resetDay, "", nil)
}

// UpdateCfg is Update with the period settings key (see Align).
func (t *Traffic) UpdateCfg(rawIn, rawOut, uptime uint64, now time.Time, resetDay int, cfg string, integ Integrator) {
	t.Align(now, resetDay, cfg, integ)
	// A 0,0 reading with a non-zero baseline is the agent failing to read
	// /proc, not a counter reset: ignore it entirely. Moving the baseline
	// to zero would count the whole counter again when readings recover.
	if rawIn == 0 && rawOut == 0 && t.HasLast && (t.LastRawIn > 0 || t.LastRawOut > 0) &&
		!(uptime > 0 && t.LastUptime > 0 && uptime < t.LastUptime) {
		return
	}
	if t.HasLast {
		rebooted := uptime > 0 && t.LastUptime > 0 && uptime < t.LastUptime
		dIn := delta(rawIn, t.LastRawIn, rebooted)
		dOut := delta(rawOut, t.LastRawOut, rebooted)
		// the increment covers [LastAt, now]; only the part after the period
		// start belongs to this period (the rest went to the one that ended)
		if ts := now.Unix(); t.LastAt > 0 && t.LastAt < t.PeriodStart && ts > t.LastAt {
			f := float64(ts-t.PeriodStart) / float64(ts-t.LastAt)
			if f < 0 {
				f = 0
			}
			dIn, dOut = uint64(float64(dIn)*f), uint64(float64(dOut)*f)
		}
		t.In += dIn
		t.Out += dOut
	}
	// On a large non-reboot drop (>50%: transient partial read, counter
	// source briefly gone) keep the old baseline per direction: if the
	// counter comes back, only the excess over the old baseline counts,
	// never the whole recovered amount again. Small drops (an interface
	// removed for good) move the baseline so later growth counts.
	rebooted := uptime > 0 && t.LastUptime > 0 && uptime < t.LastUptime
	if !t.HasLast || rebooted || rawIn*2 >= t.LastRawIn {
		t.LastRawIn = rawIn
	}
	if !t.HasLast || rebooted || rawOut*2 >= t.LastRawOut {
		t.LastRawOut = rawOut
	}
	t.HasLast = true
	t.LastAt = now.Unix()
	if uptime > 0 {
		t.LastUptime = uptime
	}
}

// Align moves the counter to the period containing now. A natural rollover
// (same settings, later period) starts from zero. When the period settings
// changed (cfg differs from the stored one — reset day or timezone edited)
// the boundary moved instead: the counter is recomputed by taking off the
// traffic between the old and the new start (new start later) or adding it
// (new start earlier), from the rate history — it is not zeroed. An empty cfg
// means "unknown" and never triggers a recompute.
func (t *Traffic) Align(now time.Time, resetDay int, cfg string, integ Integrator) {
	ps := PeriodStart(now, resetDay).Unix()
	// Legacy data has no Cfg: treat the first known cfg as a settings
	// change (recompute via history) instead of zeroing the period.
	changed := cfg != "" && cfg != t.Cfg
	if t.PeriodStart != ps {
		switch {
		case t.PeriodStart <= 0:
		case changed:
			if integ != nil {
				if ps > t.PeriodStart {
					in, out := integ(t.PeriodStart, ps)
					t.In, t.Out = satSub(t.In, in), satSub(t.Out, out)
				} else {
					in, out := integ(ps, t.PeriodStart)
					t.In, t.Out = t.In+in, t.Out+out
				}
			}
		case ps > t.PeriodStart:
			t.In, t.Out = 0, 0
		}
		t.PeriodStart = ps
	}
	if cfg != "" {
		t.Cfg = cfg
	}
}

func satSub(a, b uint64) uint64 {
	if b >= a {
		return 0
	}
	return a - b
}

// delta: a counter going backwards after a reboot restarted from zero, so
// the new value counts in full. Without a reboot the drop means an
// interface was removed or recreated (the agent sums interfaces); counting
// the remaining total again would inflate the period by that whole amount
// on every such event, so it counts as zero and the baseline moves.
func delta(cur, last uint64, rebooted bool) uint64 {
	if cur >= last {
		return cur - last
	}
	if rebooted {
		return cur
	}
	return 0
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

// trafficCfg is the period settings key of a node (reset day + timezone).
func (s *Server) trafficCfg(n *Node) string {
	d := n.ResetDay
	if d < 1 {
		d = 1
	}
	return strconv.Itoa(d) + "|" + s.tz().String()
}

// trafficInteg integrates a node's in/out rate history (bytes/s averages).
func (s *Server) trafficInteg(id string) Integrator {
	return func(from, to int64) (uint64, uint64) {
		sum := func(key string) uint64 {
			pts := s.hist.Query(key, from, to)
			var total float64
			for i, p := range pts {
				if p.T < from || p.T >= to || p.V != p.V || p.V < 0 {
					continue
				}
				step := int64(history.FineStep)
				if i+1 < len(pts) {
					step = pts[i+1].T - p.T
				} else if i > 0 {
					step = p.T - pts[i-1].T
				}
				if p.T+step > to {
					step = to - p.T
				}
				total += float64(p.V) * float64(step)
			}
			return uint64(total)
		}
		p := "n:" + id + ":"
		return sum(p + "in"), sum(p + "out")
	}
}

// realignTraffic applies changed period settings (reset day / timezone) to
// every node right away, so the admin sees the recomputed numbers at once.
func (s *Server) realignTraffic() {
	now := time.Now().In(s.tz())
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for _, n := range s.store.D.Nodes {
		n.Traffic.Align(now, n.ResetDay, s.trafficCfg(n), s.trafficInteg(n.ID))
	}
}
