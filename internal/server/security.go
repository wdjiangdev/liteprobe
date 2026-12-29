package server

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"rsc.io/qr"
)

// ---------- sessions ----------

const (
	sessionTTL  = 7 * 24 * time.Hour
	maxSessions = 50
)

func sessionKey(token string) string {
	h := sha256.Sum256([]byte("lp-session:" + token))
	return hex.EncodeToString(h[:])
}

// newSession records a login and returns the cookie value.
func (s *Server) newSession(r *http.Request) string {
	tok := RandHex(32)
	now := time.Now().Unix()
	ss := &Session{ID: sessionKey(tok), Created: now, LastSeen: now, Expires: now + int64(sessionTTL.Seconds()),
		IP: s.clientIP(r), UA: clip(r.UserAgent(), 200)}
	s.store.mu.Lock()
	keep := s.store.D.Sessions[:0]
	for _, x := range s.store.D.Sessions {
		if x.Expires > now {
			keep = append(keep, x)
		}
	}
	keep = append(keep, ss)
	if len(keep) > maxSessions {
		keep = keep[len(keep)-maxSessions:]
	}
	s.store.D.Sessions = keep
	s.store.mu.Unlock()
	s.saveLogged()
	return tok
}

func (s *Server) sessionID(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) < 32 {
		return ""
	}
	return sessionKey(c.Value)
}

// isAdmin reports whether the request carries a live session (and touches it).
func (s *Server) isAdmin(r *http.Request) bool {
	id := s.sessionID(r)
	if id == "" {
		return false
	}
	now := time.Now().Unix()
	s.store.mu.RLock()
	var found *Session
	var exp, last int64
	for _, x := range s.store.D.Sessions {
		if x.ID == id {
			found, exp, last = x, x.Expires, x.LastSeen
			break
		}
	}
	s.store.mu.RUnlock()
	if found == nil || exp <= now {
		return false
	}
	if now-last > 60 {
		s.store.mu.Lock()
		found.LastSeen, found.IP = now, s.clientIP(r)
		s.store.mu.Unlock()
	}
	return true
}

// revokeSessions removes sessions; keep (session id) survives when non-empty.
func (s *Server) revokeSessions(match func(*Session) bool) int {
	s.store.mu.Lock()
	n := 0
	keep := s.store.D.Sessions[:0]
	for _, x := range s.store.D.Sessions {
		if match(x) {
			n++
			continue
		}
		keep = append(keep, x)
	}
	s.store.D.Sessions = keep
	s.store.mu.Unlock()
	s.saveLogged()
	return n
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, v string, maxAge int) {
	secure := s.requestHTTPS(r)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: v, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	// reserve an attempt slot before any password work: check and count are one step
	if !s.login.reserve(ip, time.Now()) {
		s.auditLoginFail(ip, "尝试次数过多")
		httpErr(w, 429, "尝试次数过多，请 10 分钟后再试")
		return
	}
	failed := false
	defer func() { s.login.release(ip, failed, time.Now()) }()
	var req struct{ Password, Code string }
	decode(r, &req)
	s.store.mu.RLock()
	hash, secret, last := s.store.D.Settings.AdminHash, s.store.D.Settings.TOTPSecret, s.store.D.Settings.TOTPLastUse
	s.store.mu.RUnlock()
	if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		failed = true
		s.auditLoginFail(ip, "密码错误")
		time.Sleep(500 * time.Millisecond)
		httpErr(w, 401, "密码错误")
		return
	}
	if secret != "" {
		if strings.TrimSpace(req.Code) == "" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "need_totp": true, "error": "请输入两步验证码", "code": "totp_required"})
			return
		}
		if !s.checkSecondFactor(secret, last, req.Code) {
			failed = true
			s.auditLoginFail(ip, "两步验证码错误")
			time.Sleep(500 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "need_totp": true, "error": "验证码错误", "code": "totp_wrong"})
			return
		}
	}
	s.setSessionCookie(w, r, s.newSession(r), int(sessionTTL.Seconds()))
	s.audit(r, "login", "", true)
	writeJSON(w, ok())
}

// checkSecondFactor accepts a TOTP code (no replay) or an unused backup code.
// The check and the update of the last used time step happen under one lock,
// so two concurrent logins can never both spend the same code.
func (s *Server) checkSecondFactor(secret string, _ int64, code string) bool {
	s.store.mu.Lock()
	ctr, ok := VerifyTOTP(secret, code, time.Now(), s.store.D.Settings.TOTPLastUse)
	if ok {
		s.store.D.Settings.TOTPLastUse = ctr
	}
	s.store.mu.Unlock()
	if ok {
		s.saveLogged() // persist before answering: a replayed code must fail even after a crash
		return true
	}
	h := hashCode(code)
	used := false
	s.store.mu.Lock()
	for i, x := range s.store.D.Settings.TOTPBackup {
		if x == h {
			b := s.store.D.Settings.TOTPBackup
			s.store.D.Settings.TOTPBackup = append(b[:i:i], b[i+1:]...)
			used = true
			break
		}
	}
	s.store.mu.Unlock()
	if used {
		s.saveLogged()
	}
	return used
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if id := s.sessionID(r); id != "" {
		s.revokeSessions(func(x *Session) bool { return x.ID == id })
		s.audit(r, "logout", "", true)
	}
	s.setSessionCookie(w, r, "", -1)
	writeJSON(w, ok())
}

// sensitiveOK rate-limits password-verifying admin operations per IP, so a
// stolen session cannot guess the old password without bound. Callers must
// report the outcome via sensitiveDone.
func (s *Server) sensitiveOK(w http.ResponseWriter, r *http.Request) bool {
	if s.sens == nil {
		s.sens = newLoginLimiter()
	}
	if !s.sens.reserve(s.clientIP(r), time.Now()) {
		httpErr(w, 429, "尝试次数过多，请 10 分钟后再试")
		return false
	}
	return true
}

func (s *Server) sensitiveDone(r *http.Request, failed bool) {
	if s.sens != nil {
		s.sens.release(s.clientIP(r), failed, time.Now())
	}
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	if !s.sensitiveOK(w, r) {
		return
	}
	failed := true
	defer func() { s.sensitiveDone(r, failed) }()
	var req struct{ Old, New string }
	decode(r, &req)
	s.store.mu.RLock()
	hash := s.store.D.Settings.AdminHash
	s.store.mu.RUnlock()
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Old)) != nil {
		time.Sleep(300 * time.Millisecond)
		httpErr(w, 400, "原密码错误")
		return
	}
	failed = false
	if len(req.New) < 8 {
		httpErr(w, 400, "新密码至少 8 位")
		return
	}
	if len(req.New) > maxPasswordBytes {
		httpErr(w, 400, errPasswordTooLong)
		return
	}
	h, err := HashPassword(req.New)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.store.mu.Lock()
	s.store.D.Settings.AdminHash = h
	s.store.mu.Unlock()
	cur := s.sessionID(r)
	n := s.revokeSessions(func(x *Session) bool { return x.ID != cur }) // sign out every other device
	writeJSON(w, map[string]any{"ok": true, "revoked": n})
}

type sessionView struct {
	Session
	Current bool `json:"current"`
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	cur := s.sessionID(r)
	now := time.Now().Unix()
	s.store.mu.RLock()
	var out []sessionView
	for _, x := range s.store.D.Sessions {
		if x.Expires > now {
			v := sessionView{Session: *x, Current: x.ID == cur}
			v.ID = x.ID[:16] // enough to address it, not the full key
			out = append(out, v)
		}
	}
	s.store.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen > out[j].LastSeen })
	writeJSON(w, map[string]any{"ok": true, "sessions": out})
}

// handleSessionRevoke: {"id":"<16 hex>"} revokes one; {"all":true} revokes all but the current one.
func (s *Server) handleSessionRevoke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID  string
		All bool
	}
	decode(r, &req)
	cur := s.sessionID(r)
	var n int
	if req.All {
		n = s.revokeSessions(func(x *Session) bool { return x.ID != cur })
	} else if len(req.ID) >= 16 {
		n = s.revokeSessions(func(x *Session) bool { return strings.HasPrefix(x.ID, req.ID) })
	}
	writeJSON(w, map[string]any{"ok": true, "revoked": n})
}

// ---------- TOTP setup ----------

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	sec := NewTOTPSecret()
	s.mu.Lock()
	s.totpPending = sec
	s.mu.Unlock()
	s.store.mu.RLock()
	title := s.store.D.Settings.SiteTitle
	s.store.mu.RUnlock()
	uri := TOTPURI(sec, "LiteProbe", firstNonEmpty(title, "admin"))
	writeJSON(w, map[string]any{"ok": true, "secret": sec, "uri": uri})
}

func (s *Server) handleTOTPQR(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sec := s.totpPending
	s.mu.Unlock()
	if sec == "" {
		httpErr(w, 404, "请先生成密钥")
		return
	}
	s.store.mu.RLock()
	title := s.store.D.Settings.SiteTitle
	s.store.mu.RUnlock()
	code, err := qr.Encode(TOTPURI(sec, "LiteProbe", firstNonEmpty(title, "admin")), qr.M)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	png.Encode(w, qrImage(code, 6))
}

// qrImage renders the code with a 4-module quiet zone, scale pixels per module.
func qrImage(c *qr.Code, scale int) image.Image {
	n := (c.Size + 8) * scale
	img := image.NewGray(image.Rect(0, 0, n, n))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				for dy := 0; dy < scale; dy++ {
					row := ((y+4)*scale+dy)*img.Stride + (x+4)*scale
					for dx := 0; dx < scale; dx++ {
						img.Pix[row+dx] = 0
					}
				}
			}
		}
	}
	return img
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	if !s.sensitiveOK(w, r) {
		return
	}
	failed := true
	defer func() { s.sensitiveDone(r, failed) }()
	var req struct{ Code, Password string }
	decode(r, &req)
	// binding (or rebinding) a second factor needs the password, like disabling it:
	// a stolen session alone must not be able to take over the account's 2FA
	s.store.mu.RLock()
	hash := s.store.D.Settings.AdminHash
	s.store.mu.RUnlock()
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		time.Sleep(300 * time.Millisecond)
		httpErr(w, 400, "密码错误")
		return
	}
	failed = false
	s.mu.Lock()
	sec := s.totpPending
	s.mu.Unlock()
	if sec == "" {
		httpErr(w, 400, "请先生成密钥")
		return
	}
	ctr, ok := VerifyTOTP(sec, req.Code, time.Now(), 0)
	if !ok {
		httpErr(w, 400, "验证码不正确，请检查手机时间后重试")
		return
	}
	plain, hashed := NewBackupCodes(10)
	s.store.mu.Lock()
	s.store.D.Settings.TOTPSecret, s.store.D.Settings.TOTPBackup, s.store.D.Settings.TOTPLastUse = sec, hashed, ctr
	s.store.mu.Unlock()
	s.mu.Lock()
	s.totpPending = ""
	s.mu.Unlock()
	s.saveLogged()
	writeJSON(w, map[string]any{"ok": true, "backup_codes": plain})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if !s.sensitiveOK(w, r) {
		return
	}
	failed := true
	defer func() { s.sensitiveDone(r, failed) }()
	var req struct{ Password string }
	decode(r, &req)
	s.store.mu.RLock()
	hash := s.store.D.Settings.AdminHash
	s.store.mu.RUnlock()
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		time.Sleep(300 * time.Millisecond)
		httpErr(w, 400, "密码错误")
		return
	}
	failed = false
	s.store.mu.Lock()
	s.store.D.Settings.TOTPSecret, s.store.D.Settings.TOTPBackup, s.store.D.Settings.TOTPLastUse = "", nil, 0
	s.store.mu.Unlock()
	s.saveLogged()
	writeJSON(w, ok())
}

// ---------- audit log ----------

const auditKeepDays = 90

type AuditEntry struct {
	Time   int64  `json:"time"`
	IP     string `json:"ip"`
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
	OK     bool   `json:"ok"`
}

var auditMu sync.Mutex

func (s *Server) auditPath() string { return filepath.Join(s.opt.DataDir, "audit.log") }

// audit appends one entry to <data>/audit.log (JSON lines).
func (s *Server) audit(r *http.Request, action, detail string, ok bool) {
	ip := ""
	if r != nil {
		ip = s.clientIP(r)
	}
	s.auditIP(ip, action, detail, ok)
}

func (s *Server) auditIP(ip, action, detail string, ok bool) {
	e := AuditEntry{Time: time.Now().Unix(), IP: ip, Action: action, Detail: clip(detail, 300), OK: ok}
	b, _ := json.Marshal(e)
	auditMu.Lock()
	defer auditMu.Unlock()
	f, err := os.OpenFile(s.auditPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		log.Printf("audit: %v", err)
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
}

// readAudit returns entries newest first, filtered.
func (s *Server) readAudit(action, q string, since int64, limit int) []AuditEntry {
	auditMu.Lock()
	b, _ := os.ReadFile(s.auditPath())
	auditMu.Unlock()
	var all []AuditEntry
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e AuditEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Time < since {
			continue
		}
		if action != "" && !strings.HasPrefix(e.Action, action) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Detail+" "+e.IP+" "+e.Action), strings.ToLower(q)) {
			continue
		}
		all = append(all, e)
	}
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all
}

// pruneAudit drops entries older than auditKeepDays.
func (s *Server) pruneAudit(now time.Time) {
	s.dropAuditBefore(now.Add(-auditKeepDays * 24 * time.Hour).Unix())
}

// dropAuditBefore removes entries older than cut (unix seconds; a cut in the
// future removes everything) and returns how many were removed.
func (s *Server) dropAuditBefore(cut int64) int {
	auditMu.Lock()
	defer auditMu.Unlock()
	f, err := os.Open(s.auditPath())
	if err != nil {
		return 0
	}
	var keep bytes.Buffer
	dropped := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e AuditEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Time < cut {
			dropped++
			continue
		}
		keep.Write(sc.Bytes())
		keep.WriteByte('\n')
	}
	f.Close()
	if dropped > 0 {
		tmp := s.auditPath() + ".tmp"
		if os.WriteFile(tmp, keep.Bytes(), 0600) == nil {
			os.Rename(tmp, s.auditPath())
		}
	}
	return dropped
}

// handleAuditClear removes all entries ({"days":0}) or those older than 7, 30
// or 90 days, then records the clearing itself as a new entry.
func (s *Server) handleAuditClear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Days int `json:"days"`
	}
	if err := decode(r, &req); err != nil || (req.Days != 0 && req.Days != 7 && req.Days != 30 && req.Days != 90) {
		httpErr(w, 400, "参数错误")
		return
	}
	cut := time.Now().Add(time.Hour).Unix()
	if req.Days > 0 {
		cut = time.Now().Add(-time.Duration(req.Days) * 24 * time.Hour).Unix()
	}
	n := s.dropAuditBefore(cut)
	s.audit(r, "audit_clear", fmt.Sprintf("清除了操作日志（%d 条）", n), true)
	writeJSON(w, map[string]any{"ok": true, "removed": n})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days, _ := strconv.Atoi(q.Get("days"))
	if days <= 0 || days > auditKeepDays {
		days = auditKeepDays
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	writeJSON(w, map[string]any{"ok": true, "entries": s.readAudit(q.Get("action"), q.Get("q"), since, 1000)})
}

// adminActions labels admin write endpoints for the audit log.
var adminActions = map[string]string{
	"/api/admin/settings": "settings", "/api/admin/password": "password", "/api/admin/node": "node_save",
	"/api/admin/node/delete": "node_delete", "/api/admin/nodes/batch": "node_batch", "/api/admin/group": "group_save",
	"/api/admin/group/delete": "group_delete", "/api/admin/service": "service_save", "/api/admin/service/delete": "service_delete",
	"/api/admin/pingtask": "ping_save", "/api/admin/pingtask/delete": "ping_delete", "/api/admin/alert/test": "alert_test",
	"/api/admin/restore": "backup_restore", "/api/admin/backups": "backup_local",
	"/api/admin/backup":          "backup_export",
	"/api/admin/sessions/revoke": "session_revoke", "/api/admin/totp/enable": "totp_enable", "/api/admin/totp/disable": "totp_disable",
	"/api/admin/share": "share_create", "/api/admin/share/delete": "share_delete", "/api/admin/data/cleanup": "data_cleanup",
	"/api/admin/order": "order_save",
}

// auditDetail extracts a short description from a JSON request body.
func auditDetail(path string, body []byte) string {
	if path == "/api/admin/password" || path == "/api/admin/totp/disable" || path == "/api/admin/totp/enable" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return ""
	}
	var parts []string
	for _, k := range []string{"name", "id", "op", "ids", "dup"} {
		if v, ok := m[k]; ok && v != nil && v != "" {
			b, _ := json.Marshal(v)
			parts = append(parts, k+"="+clip(strings.Trim(string(b), `"`), 120))
		}
	}
	if path == "/api/admin/settings" {
		var keys []string
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts = append(parts, "keys="+strings.Join(keys, ","))
	}
	for _, k := range []string{"groups", "nodes", "pings"} {
		if l, ok := m[k].([]any); ok && path == "/api/admin/order" {
			parts = append(parts, k+"="+strconv.Itoa(len(l)))
		}
	}
	if items, ok := m["items"].([]any); ok {
		parts = append(parts, "items="+strconv.Itoa(len(items)))
	}
	return strings.Join(parts, " ")
}

// auditWrite wraps an admin handler: records action + outcome for writes,
// plus backup export/download reads (they hand out the full data file,
// tokens included, so they belong in the audit log too).
func (s *Server) auditWrite(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		action, ok := adminActions[r.URL.Path]
		detail := ""
		if !ok && strings.HasPrefix(r.URL.Path, "/api/admin/backups/") {
			action, ok = "backup_download", true
			detail = "name=" + strings.TrimPrefix(r.URL.Path, "/api/admin/backups/")
		}
		if r.URL.Path == "/api/admin/backup" {
			detail = "history=" + map[bool]string{true: "1", false: "0"}[r.URL.Query().Get("history") != "0"]
		}
		auditedRead := action == "backup_export" || action == "backup_download"
		if !ok || (r.Method == "GET" && !auditedRead) {
			h(w, r)
			return
		}
		if r.Method != "GET" && r.URL.Path != "/api/admin/restore" && r.Body != nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
			r.Body = io.NopCloser(bytes.NewReader(b))
			detail = auditDetail(r.URL.Path, b)
		}
		if r.URL.Path == "/api/admin/restore" && r.URL.Query().Get("dry") == "1" {
			h(w, r)
			return
		}
		rec := &statusRec{ResponseWriter: w, code: 200}
		h(rec, r)
		s.audit(r, action, detail, rec.code < 400)
	}
}

type statusRec struct {
	http.ResponseWriter
	code int
}

func (r *statusRec) WriteHeader(c int) { r.code = c; r.ResponseWriter.WriteHeader(c) }
