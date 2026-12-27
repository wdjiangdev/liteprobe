package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/wdjiangdev/liteprobe/internal/probe"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// ---------- auth ----------

const cookieName = "lp_session"

func HashPassword(p string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	return string(b), err
}

func (s *Server) sign(msg string) string {
	s.store.mu.RLock()
	key := s.store.D.Settings.SessionSecret + s.store.D.Settings.AdminHash // password change invalidates sessions
	s.store.mu.RUnlock()
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) newSession() string {
	exp := strconv.FormatInt(time.Now().Add(7*24*time.Hour).Unix(), 10)
	return exp + "." + s.sign(exp)
}

func (s *Server) isAdmin(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	exp, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(exp))) {
		return false
	}
	t, _ := strconv.ParseInt(exp, 10, 64)
	return time.Now().Unix() < t
}

// loginAllowed implements a small per-IP brute-force limit: 5 failures / 10 min.
func (s *Server) loginAllowed(ip string, failed bool) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	now := time.Now()
	var keep []time.Time
	for _, t := range s.loginFails[ip] {
		if now.Sub(t) < 10*time.Minute {
			keep = append(keep, t)
		}
	}
	if failed {
		keep = append(keep, now)
	}
	s.loginFails[ip] = keep
	return len(keep) < 5
}

// ---------- notifications ----------

var httpClient = &http.Client{Timeout: 15 * time.Second}

func (s *Server) notify(as AlertSettings, e Event) error {
	text := e.Title + "\n" + e.Message + "\n" + time.Unix(e.Time, 0).In(s.loc).Format("2006-01-02 15:04:05")
	var errs []string
	if as.TelegramToken != "" && as.TelegramChat != "" {
		form := url.Values{"chat_id": {as.TelegramChat}, "text": {text}, "disable_web_page_preview": {"true"}}
		resp, err := httpClient.PostForm("https://api.telegram.org/bot"+as.TelegramToken+"/sendMessage", form)
		if err != nil {
			errs = append(errs, "telegram: "+strings.ReplaceAll(err.Error(), as.TelegramToken, "***"))
		} else {
			if resp.StatusCode != 200 {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
				errs = append(errs, fmt.Sprintf("telegram: %d %s", resp.StatusCode, b))
			}
			resp.Body.Close()
		}
	}
	if as.WebhookURL != "" {
		body, _ := json.Marshal(map[string]any{"event": e, "text": text})
		resp, err := httpClient.Post(as.WebhookURL, "application/json", bytes.NewReader(body))
		if err != nil {
			errs = append(errs, "webhook: "+err.Error())
		} else {
			if resp.StatusCode >= 300 {
				errs = append(errs, fmt.Sprintf("webhook: HTTP %d", resp.StatusCode))
			}
			resp.Body.Close()
		}
	}
	if as.TelegramToken == "" && as.WebhookURL == "" {
		errs = append(errs, "未配置任何通知渠道")
	}
	if len(errs) > 0 {
		log.Printf("notify %s: %s", e.Key, strings.Join(errs, "; "))
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// ---------- geo lookup ----------

// lookupCountry resolves a public IP to an ISO country code using free
// public endpoints (ip-api.com, then ipinfo.io). Disable in settings if unwanted.
func (s *Server) lookupCountry(nodeID, ip string) {
	cc := ""
	if resp, err := httpClient.Get("http://ip-api.com/json/" + url.PathEscape(ip) + "?fields=status,countryCode"); err == nil {
		var v struct{ Status, CountryCode string }
		json.NewDecoder(resp.Body).Decode(&v)
		resp.Body.Close()
		if v.Status == "success" {
			cc = v.CountryCode
		}
	}
	if cc == "" {
		if resp, err := httpClient.Get("https://ipinfo.io/" + url.PathEscape(ip) + "/country"); err == nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 16))
			resp.Body.Close()
			if t := strings.TrimSpace(string(b)); resp.StatusCode == 200 && len(t) == 2 {
				cc = t
			}
		}
	}
	if cc == "" {
		return
	}
	s.store.mu.Lock()
	if n := s.store.node(nodeID); n != nil {
		n.Info.Country = strings.ToUpper(cc)
	}
	s.store.mu.Unlock()
}

// ---------- agent binary distribution & self-update ----------

type binInfo struct {
	path, sum string
	mod       time.Time
}

var binCache sync.Map

// agentBinary locates the agent binary for arch: <dist>/liteprobe-linux-<arch>,
// falling back to the running executable when the arch matches.
func (s *Server) agentBinary(arch string) (string, string) {
	if arch != "amd64" && arch != "arm64" {
		return "", ""
	}
	var cands []string
	if s.opt.DistDir != "" {
		cands = append(cands, filepath.Join(s.opt.DistDir, "liteprobe-linux-"+arch))
	}
	if runtime.GOOS == "linux" && runtime.GOARCH == arch {
		if exe, err := os.Executable(); err == nil {
			cands = append(cands, exe)
		}
	}
	for _, p := range cands {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			continue
		}
		if v, ok := binCache.Load(p); ok && v.(binInfo).mod.Equal(st.ModTime()) {
			return p, v.(binInfo).sum
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		h := sha256.New()
		io.Copy(h, f)
		f.Close()
		sum := hex.EncodeToString(h.Sum(nil))
		binCache.Store(p, binInfo{p, sum, st.ModTime()})
		return p, sum
	}
	return "", ""
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	arch := strings.TrimPrefix(r.PathValue("file"), "agent-linux-")
	p, sum := s.agentBinary(arch)
	if p == "" {
		http.Error(w, "binary not available for "+arch, 404)
		return
	}
	w.Header().Set("X-Checksum-Sha256", sum)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, p)
}

func (s *Server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	b := bytes.ReplaceAll(s.opt.Install, []byte("__LP_DEFAULT_VERSION__"), []byte(s.opt.Version))
	w.Write(b)
}

// maybeUpdate tells an outdated agent to update itself.
func (s *Server) maybeUpdate(c *agentConn, agentVer string) {
	s.store.mu.RLock()
	on := s.store.D.Settings.AutoUpdate
	if n := s.store.node(c.nodeID); n != nil && n.NoUpdate {
		on = false
	}
	s.store.mu.RUnlock()
	if !on || !VersionLess(agentVer, s.opt.Version) {
		return
	}
	if _, sum := s.agentBinary(c.arch); sum != "" {
		c.push(proto.TypeUpdate, proto.UpdateInfo{Version: s.opt.Version, URL: "/download/agent-linux-" + c.arch, SHA256: sum})
	}
}

// VersionLess compares dotted versions ("v0.1.2"); non-numeric versions ("dev") never update.
func VersionLess(a, b string) bool {
	pa, oka := parseVer(a)
	pb, okb := parseVer(b)
	if !oka || !okb {
		return false
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func parseVer(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// ---------- server-side service checks ----------

var svcSem = make(chan struct{}, 8)

func (s *Server) runServerChecks(now time.Time) {
	s.store.mu.RLock()
	var due []Service
	s.mu.Lock()
	for _, sv := range s.store.D.Services {
		if !contains(sv.Runners, "server") {
			continue
		}
		if next, ok := s.svcNext[sv.ID]; ok && now.Before(next) {
			continue
		}
		iv := sv.Interval
		if iv < 10 {
			iv = 60
		}
		s.svcNext[sv.ID] = now.Add(time.Duration(iv) * time.Second)
		due = append(due, *sv)
	}
	s.mu.Unlock()
	s.store.mu.RUnlock()
	for _, sv := range due {
		sv := sv
		go func() {
			svcSem <- struct{}{}
			defer func() { <-svcSem }()
			r := probe.Check(sv.Type, sv.Target, sv.Keyword, time.Duration(sv.Timeout)*time.Second, sv.Insecure)
			s.recordSvc(sv.ID, "server", proto.TaskResult{Kind: "svc", ID: sv.ID, OK: r.OK, Ms: r.Ms, Code: r.Code, Err: r.Err, CertExpiry: r.CertExpiry, At: time.Now().Unix()})
		}()
	}
}
