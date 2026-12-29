package server

import (
	"strconv"
	"sync"
	"time"
)

// Login brute-force protection: at most loginMaxFails failed (or in-flight)
// attempts per client IP per loginWindow. A slot is reserved before the
// password is checked, so concurrent requests cannot all pass the check and
// run bcrypt in parallel. Failed-login audit entries are aggregated: one entry
// per IP per window, the rest are counted and summarised when the window ends,
// and a global hourly cap keeps a distributed attack from flooding audit.log.
const (
	loginMaxFails   = 5
	loginWindow     = 10 * time.Minute
	loginMaxIPs     = 10000 // tracked IPs (fail records and audit aggregation)
	loginAuditPerHr = 60    // individually logged failed-login entries per hour, all IPs
)

type loginIP struct {
	fails    []time.Time
	inflight int
	// audit aggregation
	logged     time.Time // last individually written login_fail entry
	suppressed int       // failures not written since logged
}

type loginLimiter struct {
	mu       sync.Mutex
	ips      map[string]*loginIP
	hour     time.Time // start of the current global audit hour
	hourN    int       // entries written this hour
	hourDrop int       // entries dropped this hour (IPs over the global cap)
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{ips: map[string]*loginIP{}} }

func (l *loginLimiter) prune(e *loginIP, now time.Time) {
	keep := e.fails[:0]
	for _, t := range e.fails {
		if now.Sub(t) < loginWindow {
			keep = append(keep, t)
		}
	}
	e.fails = keep
}

// get returns the record for ip, creating it; nil when the table is full of
// live records (then the caller refuses, which is the safe side).
func (l *loginLimiter) get(ip string, now time.Time) *loginIP {
	if e := l.ips[ip]; e != nil {
		return e
	}
	if len(l.ips) >= loginMaxIPs {
		l.cleanupLocked(now)
	}
	if len(l.ips) >= loginMaxIPs {
		return nil
	}
	e := &loginIP{}
	l.ips[ip] = e
	return e
}

// reserve takes an attempt slot for ip; false means the client must wait.
func (l *loginLimiter) reserve(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.get(ip, now)
	if e == nil {
		return false
	}
	l.prune(e, now)
	if len(e.fails)+e.inflight >= loginMaxFails {
		return false
	}
	e.inflight++
	return true
}

// release returns a slot taken by reserve, recording a failure when failed.
func (l *loginLimiter) release(ip string, failed bool, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.ips[ip]
	if e == nil {
		return
	}
	if e.inflight > 0 {
		e.inflight--
	}
	if failed {
		e.fails = append(e.fails, now)
	}
}

// auditFail decides whether a failed login is written to the audit log now.
// It returns the extra text for the entry (count of merged earlier failures).
func (l *loginLimiter) auditFail(ip string, now time.Time) (write bool, merged int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.hour) >= time.Hour {
		l.hour, l.hourN = now, 0
	}
	e := l.get(ip, now)
	if e != nil && !e.logged.IsZero() && now.Sub(e.logged) < loginWindow {
		e.suppressed++
		return false, 0
	}
	if l.hourN >= loginAuditPerHr || e == nil {
		l.hourDrop++
		return false, 0
	}
	l.hourN++
	merged = e.suppressed
	e.logged, e.suppressed = now, 0
	return true, merged
}

type loginSummary struct {
	ip string
	n  int
}

// cleanup drops expired records and returns the aggregated failures that are
// due to be written (per IP, and the global overflow under ip "").
func (l *loginLimiter) cleanup(now time.Time) []loginSummary {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cleanupLocked(now)
}

func (l *loginLimiter) cleanupLocked(now time.Time) []loginSummary {
	var out []loginSummary
	for ip, e := range l.ips {
		l.prune(e, now)
		if e.suppressed > 0 && now.Sub(e.logged) >= loginWindow {
			out = append(out, loginSummary{ip, e.suppressed})
			e.suppressed = 0
		}
		if len(e.fails) == 0 && e.inflight == 0 && e.suppressed == 0 && now.Sub(e.logged) >= loginWindow {
			delete(l.ips, ip)
		}
	}
	if l.hourDrop > 0 && now.Sub(l.hour) >= time.Hour {
		out = append(out, loginSummary{"", l.hourDrop})
		l.hourDrop = 0
	}
	return out
}

// auditLoginFail writes (or merges) one failed-login audit entry.
func (s *Server) auditLoginFail(ip, detail string) {
	if write, merged := s.login.auditFail(ip, time.Now()); write {
		s.auditIP(ip, "login_fail", detail+mergedText(merged), false)
	}
}

// loginHousekeeping prunes the limiter and writes the merged failure summaries.
func (s *Server) loginHousekeeping(now time.Time) {
	for _, x := range s.login.cleanup(now) {
		if x.ip == "" {
			s.auditIP("", "login_fail", "过去一小时另有 "+strconv.Itoa(x.n)+" 次失败登录超出记录上限，未逐条记录", false)
		} else {
			s.auditIP(x.ip, "login_fail", "10 分钟内另有 "+strconv.Itoa(x.n)+" 次失败登录（已合并）", false)
		}
	}
}

func mergedText(n int) string {
	if n <= 0 {
		return ""
	}
	return "（另有 " + strconv.Itoa(n) + " 次已合并）"
}
