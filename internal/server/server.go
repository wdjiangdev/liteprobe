// Package server implements the LiteProbe dashboard: HTTP UI/API, agent
// WebSocket hub, history, alerts, traffic accounting and service checks.
package server

import (
	"context"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/history"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

type Options struct {
	Listen  string
	DataDir string
	DistDir string // directory holding agent binaries liteprobe-linux-{arch}
	Version string
	Web     fs.FS  // embedded web assets
	Install []byte // install.sh
	// TrustedProxies lists the peers (IPs / CIDRs, comma separated) whose
	// forwarding headers are believed. Empty = DefaultTrustedProxies.
	TrustedProxies string
}

type recentRing struct {
	vals []float64
	pos  int
	n    int
}

func (r *recentRing) add(v float64) {
	if r.vals == nil {
		r.vals = make([]float64, 60)
	}
	r.vals[r.pos] = v
	r.pos = (r.pos + 1) % len(r.vals)
	if r.n < len(r.vals) {
		r.n++
	}
}

func (r *recentRing) list() []float64 {
	out := make([]float64, 0, r.n)
	for i := 0; i < r.n; i++ {
		out = append(out, r.vals[(r.pos-r.n+i+len(r.vals))%len(r.vals)])
	}
	return out
}

type nodeRT struct {
	conn        *agentConn
	connectedAt int64
	rep         *proto.Report
	repAt       int64
	recent      map[string]*recentRing
	lastSeq     map[string]uint64
}

type taskRes struct {
	proto.TaskResult
	Fails  int   `json:"fails"`
	RecvAt int64 `json:"-"` // server time the result arrived (staleness ignores the agent clock)
}

type traceEntry struct {
	res  proto.TraceResult
	node string
	at   time.Time
}

type Server struct {
	opt   Options
	store *Store
	hist  *history.Store
	alert *Alerter
	loc   atomic.Pointer[time.Location] // display timezone; read via tz(), replaced by setLoc on settings change
	repIv atomic.Int64                  // agent report interval in seconds (set by setLoc)

	mu      sync.Mutex
	rt      map[string]*nodeRT
	svcRes  map[string]map[string]*taskRes // service id -> runner -> last
	pingRes map[string]map[string]*taskRes // task id -> source node -> last
	traces  map[string]*traceEntry
	svcNext map[string]time.Time

	started     time.Time // offline durations are counted from here at the earliest
	alertDirty  bool      // firing set changed since the last save (guarded by mu)
	restoreMu   sync.Mutex
	totpPending string // secret being set up, not yet confirmed (guarded by mu)

	trusted []*net.IPNet      // peers allowed to set forwarding headers
	assets  map[string]string // embedded /x.css|/x.js → content hash (set by routes)

	login *loginLimiter
	sens  *loginLimiter // rate limit for password-verifying admin ops (change pw / TOTP)
	wsN   atomic.Int64  // live agent WebSocket connections (capped)
}

func New(opt Options) (*Server, error) {
	if err := os.MkdirAll(opt.DataDir, 0700); err != nil {
		return nil, err
	}
	tp := strings.TrimSpace(opt.TrustedProxies)
	if tp == "" {
		tp = DefaultTrustedProxies
	}
	trusted, err := ParseTrustedProxies(tp)
	if err != nil {
		return nil, err
	}
	st, err := LoadStore(filepath.Join(opt.DataDir, "data.json"))
	if err != nil {
		return nil, err
	}
	s := &Server{opt: opt, store: st, hist: history.NewStore(), alert: NewAlerter(),
		rt: map[string]*nodeRT{}, svcRes: map[string]map[string]*taskRes{}, pingRes: map[string]map[string]*taskRes{},
		traces: map[string]*traceEntry{}, svcNext: map[string]time.Time{}, login: newLoginLimiter(), sens: newLoginLimiter()}
	s.trusted = trusted
	s.started = time.Now()
	if err := s.alert.LoadFiring(s.alertStatePath()); err != nil && !os.IsNotExist(err) {
		log.Printf("alert state load: %v", err)
	}
	history.SetRetention(st.D.Settings.HistFineDays, st.D.Settings.HistCoarseDays)
	if err := s.hist.Load(s.histPath()); err != nil && !os.IsNotExist(err) {
		log.Printf("history load: %v (starting empty)", err)
	}
	s.setLoc()
	return s, nil
}

func (s *Server) Store() *Store { return s.store }

func (s *Server) histPath() string { return filepath.Join(s.opt.DataDir, "history.gob") }

func (s *Server) alertStatePath() string { return filepath.Join(s.opt.DataDir, "alert_state.json") }

func (s *Server) saveAlertState(force bool) {
	s.mu.Lock()
	dirty := s.alertDirty
	s.alertDirty = false
	s.mu.Unlock()
	if dirty || force {
		if err := s.alert.SaveFiring(s.alertStatePath()); err != nil {
			log.Printf("alert state save: %v", err)
		}
	}
}

func (s *Server) setLoc() {
	s.store.mu.RLock()
	tz := s.store.D.Settings.Timezone
	iv := s.store.D.Settings.ReportInterval
	s.store.mu.RUnlock()
	iv = clampRange(iv, 1, maxReportIntervalSec, 2)
	s.repIv.Store(int64(iv))
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	s.loc.Store(loc)
}

// tz returns the configured timezone (safe for concurrent use).
func (s *Server) tz() *time.Location {
	if l := s.loc.Load(); l != nil {
		return l
	}
	return time.FixedZone("CST", 8*3600)
}

func (s *Server) Run(ctx context.Context) error {
	if err := s.store.Save(); err != nil {
		return err
	}
	h := s.routes()
	var srvs []*http.Server
	for _, addr := range strings.Split(s.opt.Listen, ",") {
		if addr = strings.TrimSpace(addr); addr != "" {
			// ReadTimeout bounds a whole request read (headers+body) against slow
			// clients; the backup import route extends its own deadline. The agent
			// WebSocket is hijacked, which clears these deadlines. No WriteTimeout:
			// it would also cap legitimately long downloads/responses.
			srvs = append(srvs, &http.Server{Addr: addr, Handler: h,
				ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second})
		}
	}
	go s.loop(ctx)
	errc := make(chan error, len(srvs))
	for _, srv := range srvs {
		srv := srv
		log.Printf("LiteProbe server %s listening on %s", s.opt.Version, srv.Addr)
		go func() { errc <- srv.ListenAndServe() }()
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	sc, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, srv := range srvs {
		srv.Shutdown(sc)
	}
	s.saveLogged()
	s.hist.Save(s.histPath())
	s.saveAlertState(true)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// loop drives periodic work: history flush, alerts, service checks, persistence.
func (s *Server) loop(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var n int
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			n++
			s.runServerChecks(now)
			if n%10 == 0 {
				s.hist.Tick(now.Unix())
				s.evalAlerts(now)
				s.gcTraces(now)
			}
			if n%60 == 15 {
				s.loginHousekeeping(now)
			}
			if n%120 == 30 {
				s.retryGeo()
			}
			if n%60 == 45 {
				s.maybeAutoBackup(now)
				s.autoRenew(now)
			}
			if n%3600 == 120 {
				s.pruneAudit(now)
			}
			if n%60 == 0 {
				s.saveAlertState(false)
				if err := s.store.Save(); err != nil {
					log.Printf("save: %v", err)
				}
			}
			if n%300 == 0 {
				if err := s.hist.Save(s.histPath()); err != nil {
					log.Printf("history save: %v", err)
				}
			}
		}
	}
}

func (s *Server) gcTraces(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, t := range s.traces {
		if now.Sub(t.at) > 30*time.Minute {
			delete(s.traces, id)
		}
	}
}

// StaleFactor × the report interval (at least StaleMin) without a report
// makes a connected agent count as offline: a hung agent whose WebSocket
// stays open must not look healthy forever.
const (
	StaleFactor = 10
	StaleMin    = 30 * time.Second
)

// staleAfter is how long a node may go without a report and still be online.
func (s *Server) staleAfter() time.Duration {
	d := time.Duration(s.repIv.Load()) * time.Second * StaleFactor
	if d < StaleMin {
		d = StaleMin
	}
	return d
}

// liveRT reports whether a runtime entry has a connection and a fresh report.
func liveRT(r *nodeRT, now time.Time, stale time.Duration) bool {
	return r != nil && r.conn != nil && r.rep != nil && now.Unix()-r.repAt <= int64(stale/time.Second)
}

// nodeOnline reports whether the node is connected and reporting.
func (s *Server) nodeOnline(id string) bool {
	stale := s.staleAfter()
	s.mu.Lock()
	defer s.mu.Unlock()
	return liveRT(s.rt[id], time.Now(), stale)
}

func (s *Server) daysLeft(expire string, now time.Time) int {
	return daysLeftAt(expire, now, s.tz())
}

func (s *Server) evalAlerts(now time.Time) {
	stale := s.staleAfter()
	s.store.mu.RLock()
	as := s.store.D.Settings.Alert
	var inputs []RuleInput
	offline := map[string]bool{}
	for _, n := range s.store.D.Nodes {
		if n.Pending {
			continue
		}
		in := RuleInput{ID: n.ID, Name: n.Name, Muted: n.Mute, EverSeen: n.Info.LastSeen > 0, OfflineGrace: n.OfflineGrace,
			DaysLeft: s.daysLeft(n.Expire, now), TrafficUsed: n.Traffic.Used(n.Mode), TrafficQuota: uint64(n.QuotaGB * (1 << 30))}
		s.mu.Lock()
		r := s.rt[n.ID]
		if liveRT(r, now, stale) {
			in.Online = true
			p := r.rep
			in.CPU = p.CPU
			if p.MemTotal > 0 {
				in.Mem = float64(p.MemUsed) * 100 / float64(p.MemTotal)
			}
			if p.DiskTotal > 0 {
				in.Disk = float64(p.DiskUsed) * 100 / float64(p.DiskTotal)
			}
			names := map[string]string{}
			for _, t := range s.store.netsFor(n) {
				names[t.Key] = t.Name
			}
			for _, ns := range p.Nets {
				if n.NoNets { // until the agent applies its new config it may still report old probes
					break
				}
				avg := ns.Avg
				if avg < 0 {
					avg = 0
				}
				in.Nets = append(in.Nets, NetRule{Key: ns.Key, Name: names[ns.Key], Avg: avg, Loss: ns.Loss})
			}
		} else if n.Info.LastSeen > 0 {
			// count from server start at the earliest: after a restart or upgrade
			// agents need a few seconds to reconnect and must not all fire "offline"
			since := time.Unix(n.Info.LastSeen, 0)
			if since.Before(s.started) {
				since = s.started
			}
			in.OfflineFor = now.Sub(since)
			offline[n.ID] = true
		}
		s.mu.Unlock()
		if !in.Online {
			offline[n.ID] = true
		}
		inputs = append(inputs, in)
	}
	var checks []Check
	for _, in := range inputs {
		checks = append(checks, NodeChecks(as, in)...)
	}
	checks = append(checks, s.serviceChecks(as, now)...)
	s.store.mu.RUnlock()
	if !as.Enabled {
		return
	}
	evs := s.alert.Cycle(checks, time.Duration(clampRange(as.CooldownMin, 0, maxAlertMinutes, 0))*time.Minute, now, offline)
	if len(evs) > 0 {
		s.mu.Lock()
		s.alertDirty = true
		s.mu.Unlock()
	}
	for _, e := range evs {
		if e.NoNotify {
			continue
		}
		go s.notifyRetry(as, e)
	}
}

// serviceChecks builds down / SSL checks. Caller holds store read lock.
func (s *Server) serviceChecks(as AlertSettings, now time.Time) []Check {
	var cs []Check
	s.mu.Lock()
	defer s.mu.Unlock()
	sslR, svcR := as.Rules["ssl"], as.Rules["service"]
	lang := NormLang(as.Lang)
	for _, sv := range s.store.D.Services {
		res := s.svcRes[sv.ID]
		var cert int64
		for _, r := range res {
			if r.CertExpiry > 0 && (cert == 0 || r.CertExpiry < cert) {
				cert = r.CertExpiry
			}
		}
		if sslR != nil && sslR.Enabled && sslR.Threshold > 0 && cert > 0 {
			days := int(time.Until(time.Unix(cert, 0)).Hours() / 24)
			cs = append(cs, Check{Key: "s:" + sv.ID + ":ssl", Kind: "ssl", Cond: float64(days) <= sslR.Threshold, Cooldown: 24 * time.Hour,
				Channels: sslR.Channels, NoRecover: sslR.NoRecover, Lang: lang,
				FireMsg: L(lang, "服务 "+sv.Name+" 的 SSL 证书 "+itoa(days)+" 天后过期", "SSL certificate of service "+sv.Name+" expires in "+itoa(days)+" days"),
				OkMsg:   L(lang, "服务 "+sv.Name+" 的 SSL 证书已更新", "SSL certificate of service "+sv.Name+" renewed")})
		}
		if svcR == nil || !svcR.Enabled {
			continue
		}
		need := int(svcR.Threshold)
		if need < 1 {
			need = 2
		}
		for runner, r := range res {
			rname := runner
			if n := s.store.node(runner); n != nil {
				rname = n.Name
			}
			key := "s:" + sv.ID + ":" + runner
			if runner == "server" {
				rname = L(lang, "服务端", "server")
			}
			ok := L(lang, "服务 "+sv.Name+" 恢复（"+rname+"）", "Service "+sv.Name+" recovered ("+rname+")")
			cond := r.Fails >= need
			if !contains(sv.Runners, runner) || svcStale(sv, r, now) {
				// the runner stopped (node offline / removed from the service):
				// its last result says nothing any more — the state is unknown,
				// a firing alert resolves as "unknown" instead of staying frozen
				cond = false
				ok = L(lang, "服务 "+sv.Name+" 状态未知（"+rname+" 已停止上报检测结果）", "Service "+sv.Name+" status unknown ("+rname+" stopped reporting results)")
				if !contains(sv.Runners, runner) {
					delete(res, runner)
				}
			}
			cs = append(cs, Check{Key: key + ":down", Kind: "service", Cond: cond, Channels: svcR.Channels, NoRecover: svcR.NoRecover, Lang: lang,
				FireMsg: L(lang, "服务 "+sv.Name+" 故障（"+rname+"）："+r.Err, "Service "+sv.Name+" is down ("+rname+"): "+r.Err),
				OkMsg:   ok})
		}
	}
	return cs
}

// svcStale reports whether a runner's last result is too old to mean anything:
// no result for 3 intervals plus a minute (the runner stopped or went offline).
func svcStale(sv *Service, r *taskRes, now time.Time) bool {
	iv := clampRange(sv.Interval, 10, maxSvcIntervalSec, 60)
	at := r.RecvAt
	if at == 0 {
		at = r.At
	}
	return now.Unix()-at > int64(3*iv+60)
}

// unlinkNodeLocked removes a deleted node from the services it ran and the
// ping tasks it was a source of. Caller holds the store write lock.
func (st *Store) unlinkNodeLocked(id string) {
	for _, sv := range st.D.Services {
		out := []string{}
		for _, r := range sv.Runners {
			if r != id {
				out = append(out, r)
			}
		}
		sv.Runners = out // may end up empty: the service then runs nowhere (status unknown) until edited
	}
	for _, pt := range st.D.PingTasks {
		out := []string{}
		for _, r := range pt.Sources {
			if r != id {
				out = append(out, r)
			}
		}
		pt.Sources = out
	}
}

// purgeNode drops the runtime state, history, task results and alert state of
// a deleted node (the store entry must already be gone).
func (s *Server) purgeNode(id string) {
	if c := s.conn(id); c != nil {
		c.ws.Close()
	}
	s.mu.Lock()
	delete(s.rt, id)
	var keys []string
	for sid, m := range s.svcRes {
		if _, ok := m[id]; ok {
			delete(m, id)
			keys = append(keys, "s:"+sid+":"+id+":")
		}
	}
	for pid, m := range s.pingRes {
		if _, ok := m[id]; ok {
			delete(m, id)
			keys = append(keys, "p:"+pid+":"+id+":")
		}
	}
	s.mu.Unlock()
	s.hist.DeletePrefix("n:" + id + ":")
	for _, k := range keys {
		s.hist.DeletePrefix(k)
	}
	if s.alert.ForgetNode(id) {
		s.mu.Lock()
		s.alertDirty = true
		s.mu.Unlock()
		s.saveAlertState(false)
	}
}
