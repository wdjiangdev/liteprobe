package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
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
