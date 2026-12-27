package server

import (
	"fmt"
	"sync"
	"time"
)

// Alert rule engine. Every condition is identified by a key such as
// "n:<id>:cpu". A condition must hold continuously for its duration before
// it fires; once firing it repeats only after the cooldown and sends exactly
// one recovery message when it clears.

type ruleState struct {
	since    time.Time // when the condition started holding (zero = not holding)
	firing   bool
	lastSent time.Time
}

type Event struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`  // offline | cpu | mem | disk | net | traffic | renew | service | ssl | test
	State    string `json:"state"` // firing | resolved | repeat
	NodeID   string `json:"node_id,omitempty"`
	NodeName string `json:"node_name,omitempty"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Time     int64  `json:"time"`
}

type Alerter struct {
	mu     sync.Mutex
	states map[string]*ruleState
	recent []Event // last events, for the admin UI
}

func NewAlerter() *Alerter { return &Alerter{states: map[string]*ruleState{}} }

// Step evaluates one condition and reports what should be sent.
// It returns "" (nothing), "firing", "repeat" or "resolved".
func (a *Alerter) Step(key string, cond bool, dur, cooldown time.Duration, now time.Time) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.states[key]
	if st == nil {
		if !cond {
			return ""
		}
		st = &ruleState{}
		a.states[key] = st
	}
	if !cond {
		wasFiring := st.firing
		delete(a.states, key)
		if wasFiring {
			return "resolved"
		}
		return ""
	}
	if st.since.IsZero() {
		st.since = now
	}
	if !st.firing {
		if now.Sub(st.since) >= dur {
			st.firing, st.lastSent = true, now
			return "firing"
		}
		return ""
	}
	if cooldown > 0 && now.Sub(st.lastSent) >= cooldown {
		st.lastSent = now
		return "repeat"
	}
	return ""
}

// Forget drops state for keys with the given prefix (node deleted/muted).
func (a *Alerter) Forget(prefix string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k := range a.states {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			delete(a.states, k)
		}
	}
}

func (a *Alerter) record(e Event) {
	a.mu.Lock()
	a.recent = append(a.recent, e)
	if len(a.recent) > 100 {
		a.recent = a.recent[len(a.recent)-100:]
	}
	a.mu.Unlock()
}

func (a *Alerter) Recent() []Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Event, len(a.recent))
	copy(out, a.recent)
	return out
}

// Check is one evaluated condition produced by the rule collector.
type Check struct {
	Key, Kind, NodeID, NodeName string
	Cond                        bool
	Dur                         time.Duration
	Cooldown                    time.Duration // overrides the global cooldown when > 0
	FireMsg, OkMsg              string
}

// Evaluate runs all checks and returns events to deliver.
func (a *Alerter) Evaluate(checks []Check, globalCooldown time.Duration, now time.Time) []Event {
	var out []Event
	for _, c := range checks {
		cd := globalCooldown
		if c.Cooldown > 0 {
			cd = c.Cooldown
		}
		res := a.Step(c.Key, c.Cond, c.Dur, cd, now)
		if res == "" {
			continue
		}
		e := Event{Key: c.Key, Kind: c.Kind, State: res, NodeID: c.NodeID, NodeName: c.NodeName, Time: now.Unix()}
		switch res {
		case "firing":
			e.Title, e.Message = "🔴 告警", c.FireMsg
		case "repeat":
			e.Title, e.Message = "🔁 持续告警", c.FireMsg
		case "resolved":
			e.Title, e.Message = "🟢 恢复", c.OkMsg
		}
		a.record(e)
		out = append(out, e)
	}
	return out
}

// RuleInput is a snapshot of one node used to build checks (kept free of
// server internals so the rules are unit-testable).
type RuleInput struct {
	ID, Name                  string
	Muted                     bool
	Online                    bool
	EverSeen                  bool
	OfflineFor                time.Duration
	CPU, Mem, Disk            float64 // percent
	Nets                      []NetRule
	TrafficUsed, TrafficQuota uint64
	DaysLeft                  int // renewal days left, -9999 = unknown
}

type NetRule struct {
	Key, Name string
	Avg, Loss float64
}

// NodeChecks builds alert checks for one node from the settings.
func NodeChecks(s AlertSettings, n RuleInput) []Check {
	if n.Muted {
		return nil
	}
	p := "n:" + n.ID + ":"
	name := n.Name
	var cs []Check
	add := func(kind string, cond bool, dur time.Duration, fire, ok string) {
		cs = append(cs, Check{Key: p + kind, Kind: kindOf(kind), NodeID: n.ID, NodeName: name, Cond: cond, Dur: dur,
			FireMsg: fmt.Sprintf("[%s] %s", name, fire), OkMsg: fmt.Sprintf("[%s] %s", name, ok)})
	}
	off := time.Duration(s.OfflineSec) * time.Second
	add("offline", n.EverSeen && !n.Online && n.OfflineFor >= off, 0, "节点离线", "节点恢复上线")
	if n.Online {
		rd := time.Duration(s.ResMinutes) * time.Minute
		if s.CPU > 0 {
			add("cpu", n.CPU >= s.CPU, rd, fmt.Sprintf("CPU 使用率 %.0f%% ≥ %.0f%% 持续 %d 分钟", n.CPU, s.CPU, s.ResMinutes), "CPU 使用率恢复正常")
		}
		if s.Mem > 0 {
			add("mem", n.Mem >= s.Mem, rd, fmt.Sprintf("内存使用率 %.0f%% ≥ %.0f%% 持续 %d 分钟", n.Mem, s.Mem, s.ResMinutes), "内存使用率恢复正常")
		}
		if s.Disk > 0 {
			add("disk", n.Disk >= s.Disk, rd, fmt.Sprintf("硬盘使用率 %.0f%% ≥ %.0f%%", n.Disk, s.Disk), "硬盘使用率恢复正常")
		}
		nd := time.Duration(s.NetMinutes) * time.Minute
		for _, nt := range n.Nets {
			bad := (s.Loss > 0 && nt.Loss >= s.Loss) || (s.Latency > 0 && nt.Avg >= s.Latency)
			add("net:"+nt.Key, bad, nd, fmt.Sprintf("%s 线路异常：延迟 %.0fms 丢包 %.0f%%", nt.Name, nt.Avg, nt.Loss), nt.Name+" 线路恢复正常")
		}
	}
	if n.TrafficQuota > 0 && s.TrafficPct > 0 {
		pct := float64(n.TrafficUsed) * 100 / float64(n.TrafficQuota)
		add("traffic", pct >= s.TrafficPct, 0, fmt.Sprintf("本月流量已用 %.1f%%（%s / %s）", pct, fmtBytes(n.TrafficUsed), fmtBytes(n.TrafficQuota)), "流量已重置")
	}
	if s.RenewDays > 0 && n.DaysLeft != -9999 {
		cs = append(cs, Check{Key: p + "renew", Kind: "renew", NodeID: n.ID, NodeName: name,
			Cond: n.DaysLeft <= s.RenewDays, Cooldown: 24 * time.Hour,
			FireMsg: fmt.Sprintf("[%s] 距续费到期还有 %d 天", name, n.DaysLeft), OkMsg: fmt.Sprintf("[%s] 已续费", name)})
	}
	return cs
}

func kindOf(k string) string {
	if len(k) > 4 && k[:4] == "net:" {
		return "net"
	}
	return k
}

func fmtBytes(b uint64) string {
	f := float64(b)
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return fmt.Sprintf("%.2f%s", f, units[i])
}
