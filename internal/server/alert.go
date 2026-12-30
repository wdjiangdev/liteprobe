package server

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/fsutil"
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
	Kind     string `json:"kind"`  // offline | cpu | mem | disk | loss | latency | traffic | renew | service | ssl | test
	State    string `json:"state"` // firing | resolved | repeat
	NodeID   string `json:"node_id,omitempty"`
	NodeName string `json:"node_name,omitempty"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Time     int64  `json:"time"`
	// Channels the event goes to (channel ids); empty = every enabled channel.
	Channels []string `json:"-"`
	NoNotify bool     `json:"-"`              // recorded only (e.g. recovery messages switched off)
	Lang     string   `json:"lang,omitempty"` // notification language of the texts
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

// ForgetNode drops every alert state that belongs to a deleted node — its own
// conditions and the service checks it ran — and its events from the recent
// list, so nothing of it stays "firing" on the dashboard or in alert_state.json.
// It reports whether anything was removed.
func (a *Alerter) ForgetNode(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	changed := false
	for k := range a.states {
		if strings.HasPrefix(k, "n:"+id+":") || (strings.HasPrefix(k, "s:") && strings.HasSuffix(k, ":"+id+":down")) {
			delete(a.states, k)
			changed = true
		}
	}
	keep := a.recent[:0]
	for _, e := range a.recent {
		if e.NodeID == id || (strings.HasPrefix(e.Key, "s:") && strings.HasSuffix(e.Key, ":"+id+":down")) {
			changed = true
			continue
		}
		keep = append(keep, e)
	}
	a.recent = keep
	return changed
}

// Prune silently drops the state of conditions that are no longer evaluated
// (rule switched off, service removed) unless keep says to hold on to them —
// e.g. the resource alerts of a node that is offline right now, so a recovery
// is still sent once it comes back.
func (a *Alerter) Prune(seen map[string]bool, keep func(key string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k := range a.states {
		if !seen[k] && (keep == nil || !keep(k)) {
			delete(a.states, k)
		}
	}
}

// IsFiring reports whether key is currently firing.
func (a *Alerter) IsFiring(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.states[key]
	return st != nil && st.firing
}

// Firing lists the keys that are currently firing.
func (a *Alerter) Firing() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for k, st := range a.states {
		if st.firing {
			out = append(out, k)
		}
	}
	return out
}

type savedState struct {
	Since    int64 `json:"since"`
	LastSent int64 `json:"last_sent"`
}

// SaveFiring persists the firing conditions, so a restart neither re-sends
// alerts that are still active nor forgets to send their recovery.
func (a *Alerter) SaveFiring(path string) error {
	a.mu.Lock()
	m := map[string]savedState{}
	for k, st := range a.states {
		if st.firing {
			m[k] = savedState{st.since.Unix(), st.lastSent.Unix()}
		}
	}
	a.mu.Unlock()
	b, _ := json.Marshal(m)
	return fsutil.WriteAtomic(path, b, 0600)
}

// LoadFiring restores conditions saved by SaveFiring.
func (a *Alerter) LoadFiring(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var m map[string]savedState
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, v := range m {
		a.states[k] = &ruleState{since: time.Unix(v.Since, 0), firing: true, lastSent: time.Unix(v.LastSent, 0)}
	}
	return nil
}

// nodeOfKey returns the node id of a "n:<id>:..." key.
func nodeOfKey(k string) string {
	if !strings.HasPrefix(k, "n:") {
		return ""
	}
	id, _, _ := strings.Cut(k[2:], ":")
	return id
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
	Lang                        string // notification language (zh | en)
	Cond                        bool
	Dur                         time.Duration
	Cooldown                    time.Duration // overrides the global cooldown when > 0
	FireMsg, OkMsg              string
	Channels                    []string
	NoRecover                   bool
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
		e := Event{Key: c.Key, Kind: c.Kind, State: res, NodeID: c.NodeID, NodeName: c.NodeName, Time: now.Unix(), Channels: c.Channels, Lang: c.Lang}
		if res == "resolved" && c.NoRecover {
			e.NoNotify = true
		}
		e.Title, e.Message = eventTitle(c.Lang, res), c.FireMsg
		if res == "resolved" {
			e.Message = c.OkMsg
		}
		a.record(e)
		out = append(out, e)
	}
	return out
}

// Cycle is one evaluation round: run the checks, drop state of conditions no
// longer evaluated (except for nodes that are offline right now, whose
// resource/line alerts must still resolve when they return) and fold a
// returning node's recoveries into one message.
func (a *Alerter) Cycle(checks []Check, cooldown time.Duration, now time.Time, offline map[string]bool) []Event {
	evs := a.Evaluate(checks, cooldown, now)
	seen := make(map[string]bool, len(checks))
	for _, c := range checks {
		seen[c.Key] = true
	}
	a.Prune(seen, func(k string) bool { return offline[nodeOfKey(k)] })
	return MergeRecoveries(evs)
}

// MergeRecoveries folds the recoveries a node sends when it comes back online
// (its resource/line alerts that were firing before it went offline) into the
// single "恢复上线" message, so a returning node produces one notification.
// Events for other channels are left alone.
func MergeRecoveries(evs []Event) []Event {
	back := map[string]int{} // node id → index of its offline recovery
	for i, e := range evs {
		if e.Kind == "offline" && e.State == "resolved" && !e.NoNotify {
			back[e.NodeID] = i
		}
	}
	if len(back) == 0 {
		return evs
	}
	out := make([]Event, len(evs))
	copy(out, evs)
	for i, e := range out {
		j, ok := back[e.NodeID]
		if !ok || i == j || e.State != "resolved" || e.NoNotify || strings.Join(e.Channels, ",") != strings.Join(out[j].Channels, ",") {
			continue
		}
		out[j].Message += L(out[j].Lang, "；", "; ") + strings.TrimPrefix(e.Message, "["+e.NodeName+"] ")
		out[i].NoNotify = true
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
	OfflineGrace              int     // per-node override in seconds, 0 = rule threshold
	CPU, Mem, Disk            float64 // percent
	Nets                      []NetRule
	TrafficUsed, TrafficQuota uint64
	DaysLeft                  int // renewal days left, -9999 = unknown
}

type NetRule struct {
	Key, Name string
	Avg, Loss float64
}

// AlertRule is one per-event notification rule. Threshold means, by kind:
// offline = seconds offline, cpu/mem/disk/loss/traffic = percent, latency = ms,
// renew/ssl = days before expiry, service = consecutive failures.
// Minutes is how long the condition must hold (cpu/mem/disk/loss/latency).
type AlertRule struct {
	Enabled   bool     `json:"enabled"`
	Threshold float64  `json:"threshold"`
	Minutes   int      `json:"minutes"`
	Channels  []string `json:"channels"` // channel ids; empty = all enabled channels
	NoRecover bool     `json:"no_recover"`
}

// RuleKinds lists every rule kind in display order.
var RuleKinds = []string{"offline", "cpu", "mem", "disk", "loss", "latency", "traffic", "renew", "service", "ssl"}

// DefaultRules mirrors the pre-0.2.1 defaults.
func DefaultRules() map[string]*AlertRule {
	return map[string]*AlertRule{
		"offline": {Enabled: true, Threshold: 60}, "cpu": {Enabled: true, Threshold: 90, Minutes: 5},
		"mem": {Enabled: true, Threshold: 90, Minutes: 5}, "disk": {Enabled: true, Threshold: 90, Minutes: 5},
		"loss": {Enabled: true, Threshold: 30, Minutes: 5}, "latency": {Enabled: true, Threshold: 300, Minutes: 5},
		"traffic": {Enabled: true, Threshold: 90}, "renew": {Enabled: true, Threshold: 7},
		"service": {Enabled: true, Threshold: 2}, "ssl": {Enabled: true, Threshold: 14},
	}
}

// MigrateAlert fills Rules/Channels from the legacy flat settings once.
func MigrateAlert(a *AlertSettings) {
	if a.Rules == nil {
		r := DefaultRules()
		if a.OfflineSec > 0 {
			set := func(k string, v float64, min int) {
				r[k].Enabled, r[k].Threshold = v > 0, v
				if v <= 0 {
					r[k].Threshold = DefaultRules()[k].Threshold
				}
				if min > 0 {
					r[k].Minutes = min
				}
			}
			r["offline"].Threshold = float64(a.OfflineSec)
			set("cpu", a.CPU, a.ResMinutes)
			set("mem", a.Mem, a.ResMinutes)
			set("disk", a.Disk, a.ResMinutes)
			set("loss", a.Loss, a.NetMinutes)
			set("latency", a.Latency, a.NetMinutes)
			set("traffic", a.TrafficPct, 0)
			set("renew", float64(a.RenewDays), 0)
			set("ssl", float64(a.SSLDays), 0)
		}
		a.Rules = r
	}
	for _, k := range RuleKinds {
		if a.Rules[k] == nil {
			a.Rules[k] = DefaultRules()[k]
		}
	}
	if a.Channels == nil {
		a.Channels = []*Channel{}
		if a.TelegramToken != "" && a.TelegramChat != "" {
			a.Channels = append(a.Channels, &Channel{ID: "tg", Name: "Telegram", Type: "telegram", Enabled: true, Token: a.TelegramToken, Chat: a.TelegramChat})
		}
		if a.WebhookURL != "" {
			a.Channels = append(a.Channels, &Channel{ID: "wh", Name: "Webhook", Type: "webhook", Enabled: true, URL: a.WebhookURL})
		}
	}
	syncLegacy(a)
	if a.TitleTpl == "" {
		a.TitleTpl = DefaultTitleTpl
	}
	if a.BodyTpl == "" {
		a.BodyTpl = DefaultBodyTpl
	}
}

// syncLegacy mirrors the rules into the pre-0.2.1 flat fields, so data.json
// stays readable by an older binary after a downgrade.
func syncLegacy(a *AlertSettings) {
	val := func(k string) float64 {
		if r := a.Rules[k]; r != nil && r.Enabled {
			return r.Threshold
		}
		return 0
	}
	a.OfflineSec = int(a.Rules["offline"].Threshold)
	if a.OfflineSec <= 0 {
		a.OfflineSec = 60
	}
	a.CPU, a.Mem, a.Disk, a.Loss, a.Latency, a.TrafficPct = val("cpu"), val("mem"), val("disk"), val("loss"), val("latency"), val("traffic")
	a.ResMinutes, a.NetMinutes = a.Rules["cpu"].Minutes, a.Rules["loss"].Minutes
	a.RenewDays, a.SSLDays = int(val("renew")), int(val("ssl"))
	a.TelegramToken, a.TelegramChat, a.WebhookURL = "", "", ""
	for _, c := range a.Channels {
		if !c.Enabled {
			continue
		}
		if c.Type == "telegram" && a.TelegramToken == "" {
			a.TelegramToken, a.TelegramChat = c.Token, c.Chat
		}
		if c.Type == "webhook" && a.WebhookURL == "" {
			a.WebhookURL = c.URL
		}
	}
}

// NodeChecks builds alert checks for one node from the rules.
func NodeChecks(s AlertSettings, n RuleInput) []Check {
	if n.Muted {
		return nil
	}
	rule := func(k string) *AlertRule {
		if r := s.Rules[k]; r != nil && r.Enabled {
			return r
		}
		return nil
	}
	p := "n:" + n.ID + ":"
	name := n.Name
	lang := NormLang(s.Lang)
	var cs []Check
	add := func(key, kind string, r *AlertRule, cond bool, dur time.Duration, fire, ok string) {
		cs = append(cs, Check{Key: p + key, Kind: kind, NodeID: n.ID, NodeName: name, Cond: cond, Dur: dur, Lang: lang,
			FireMsg: fmt.Sprintf("[%s] %s", name, fire), OkMsg: fmt.Sprintf("[%s] %s", name, ok), Channels: r.Channels, NoRecover: r.NoRecover})
	}
	if r := rule("offline"); r != nil {
		graceSec := r.Threshold
		if graceSec < 0 || graceSec > maxOfflineGraceSec {
			graceSec = maxOfflineGraceSec
		}
		grace := time.Duration(graceSec) * time.Second
		if n.OfflineGrace > 0 {
			grace = time.Duration(clampRange(n.OfflineGrace, 0, maxOfflineGraceSec, 0)) * time.Second
		}
		add("offline", "offline", r, n.EverSeen && !n.Online && n.OfflineFor >= grace, 0, L(lang, "节点离线", "Node offline"), L(lang, "节点恢复上线", "Node back online"))
	}
	mins := func(r *AlertRule) time.Duration {
		return time.Duration(clampRange(r.Minutes, 0, maxAlertMinutes, 0)) * time.Minute
	}
	if n.Online {
		res := []struct {
			k, label string
			v        float64
		}{{"cpu", "CPU", n.CPU}, {"mem", L(lang, "内存", "Memory"), n.Mem}, {"disk", L(lang, "硬盘", "Disk"), n.Disk}}
		for _, x := range res {
			if r := rule(x.k); r != nil && r.Threshold > 0 {
				add(x.k, x.k, r, x.v >= r.Threshold, mins(r), fmt.Sprintf(L(lang, "%s 使用率 %.0f%% ≥ %.0f%%（持续 %d 分钟）", "%s usage %.0f%% ≥ %.0f%% (for %d min)"), x.label, x.v, r.Threshold, r.Minutes), x.label+L(lang, " 使用率恢复正常", " usage back to normal"))
			}
		}
		for _, nt := range n.Nets {
			if r := rule("loss"); r != nil && r.Threshold > 0 {
				add("loss:"+nt.Key, "loss", r, nt.Loss >= r.Threshold, mins(r), fmt.Sprintf(L(lang, "%s 丢包 %.0f%% ≥ %.0f%%", "%s packet loss %.0f%% ≥ %.0f%%"), nt.Name, nt.Loss, r.Threshold), nt.Name+L(lang, " 丢包恢复正常", " packet loss back to normal"))
			}
			if r := rule("latency"); r != nil && r.Threshold > 0 {
				add("lat:"+nt.Key, "latency", r, nt.Avg >= r.Threshold, mins(r), fmt.Sprintf(L(lang, "%s 延迟 %.0fms ≥ %.0fms", "%s latency %.0fms ≥ %.0fms"), nt.Name, nt.Avg, r.Threshold), nt.Name+L(lang, " 延迟恢复正常", " latency back to normal"))
			}
		}
	}
	if r := rule("traffic"); r != nil && n.TrafficQuota > 0 && r.Threshold > 0 {
		pct := float64(n.TrafficUsed) * 100 / float64(n.TrafficQuota)
		add("traffic", "traffic", r, pct >= r.Threshold, 0, fmt.Sprintf(L(lang, "本月流量已用 %.1f%%（%s / %s）", "Traffic used this period %.1f%% (%s / %s)"), pct, fmtBytes(n.TrafficUsed), fmtBytes(n.TrafficQuota)), L(lang, "流量已重置", "Traffic has been reset"))
	}
	if r := rule("renew"); r != nil && n.DaysLeft != -9999 {
		cs = append(cs, Check{Key: p + "renew", Kind: "renew", NodeID: n.ID, NodeName: name, Lang: lang,
			Cond: float64(n.DaysLeft) <= r.Threshold, Cooldown: 24 * time.Hour, Channels: r.Channels, NoRecover: r.NoRecover,
			FireMsg: fmt.Sprintf(L(lang, "[%s] 距续费到期还有 %d 天", "[%s] renewal due in %d days"), name, n.DaysLeft), OkMsg: fmt.Sprintf(L(lang, "[%s] 已续费", "[%s] renewed"), name)})
	}
	return cs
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
