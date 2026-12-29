package agent

// Self-update with automatic rollback.
//
//   - one update at a time (in-process mutex + flock on <exe>.update.lock)
//   - the new binary is downloaded next to the executable, its SHA-256
//     checked, fsynced, and run once with `version` (must print the target
//     version) before it replaces anything
//   - the running binary is kept as <exe>.prev; a marker <exe>.pending
//     records the trial
//   - the new binary must reach the server (welcome) within the trial window
//     (LP_UPDATE_TRIAL seconds, default 120). If it does not, or it is
//     restarted more than maxTrialStarts times during the trial (crash loop),
//     it puts <exe>.prev back, remembers the failed checksum in <exe>.failed
//     (not retried for failedRetry) and re-executes the previous binary.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/fsutil"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

const (
	defaultTrialWindow = 120 * time.Second
	maxTrialStarts     = 3
	failedRetry        = 6 * time.Hour
)

// test seams
var (
	executable = os.Executable
	exitFn     = os.Exit
	execFn     = syscall.Exec
	// trialOverride replaces the trial window in tests
	trialOverride time.Duration
)

var (
	updMu    sync.Mutex // one self-update at a time in this process
	markerMu sync.Mutex // pending marker: commit vs. rollback
)

type pendingUpdate struct {
	Version  string `json:"version"`
	SHA256   string `json:"sha256"`
	Started  int64  `json:"started"`  // unix seconds when the new binary was put in place
	Attempts int    `json:"attempts"` // starts of the new binary during the trial
}

type failedUpdate struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	At      int64  `json:"at"`
	Reason  string `json:"reason"`
}

func trialWindow() time.Duration {
	if trialOverride > 0 {
		return trialOverride
	}
	if n, err := strconv.Atoi(os.Getenv("LP_UPDATE_TRIAL")); err == nil && n >= 10 {
		return time.Duration(n) * time.Second
	}
	return defaultTrialWindow
}

func normVer(v string) string { return strings.TrimPrefix(strings.TrimSpace(v), "v") }

func writeSync(path string, b []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	fsutil.SyncDir(filepath.Dir(path))
	return nil
}

func readJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, v) == nil
}

func writeJSON(path string, v any) error {
	b, _ := json.Marshal(v)
	return writeSync(path, b, 0600)
}

// copyFileSync copies src to dst atomically (tmp + fsync + rename).
func copyFileSync(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	fsutil.SyncDir(filepath.Dir(dst))
	return nil
}

// trial state of this process (set by Bootstrap)
var trial struct {
	sync.Mutex
	exe     string
	version string
	active  bool
}

// Bootstrap runs at agent start, before anything else. When the previous
// process installed this binary as an update, it counts the start and
// either rolls back right away (crash loop / window already over) or arms
// the trial timer; CommitUpdate (on the first welcome) ends the trial.
func Bootstrap(version string) {
	exe, err := executable()
	if err != nil {
		return
	}
	bootstrapAt(exe, version, time.Now())
}

func bootstrapAt(exe, version string, now time.Time) {
	markerMu.Lock()
	defer markerMu.Unlock()
	var p pendingUpdate
	if !readJSON(exe+".pending", &p) {
		return
	}
	if normVer(p.Version) != normVer(version) {
		// the update never took effect (or was already rolled back): stale marker
		os.Remove(exe + ".pending")
		return
	}
	p.Attempts++
	writeJSON(exe+".pending", p)
	win := trialWindow()
	elapsed := now.Sub(time.Unix(p.Started, 0))
	switch {
	case p.Attempts > maxTrialStarts:
		rollbackLocked(exe, p, fmt.Sprintf("restarted %d times during the trial", p.Attempts-1))
		return
	case elapsed > win:
		rollbackLocked(exe, p, fmt.Sprintf("not connected within %s", win))
		return
	}
	trial.Lock()
	trial.exe, trial.version, trial.active = exe, version, true
	trial.Unlock()
	log.Printf("update trial: %s must connect within %s (start %d/%d)", version, (win - elapsed).Round(time.Second), p.Attempts, maxTrialStarts)
	go func() {
		time.Sleep(win - elapsed)
		markerMu.Lock()
		defer markerMu.Unlock()
		var q pendingUpdate
		if readJSON(exe+".pending", &q) && normVer(q.Version) == normVer(version) {
			rollbackLocked(exe, q, fmt.Sprintf("not connected within %s", win))
		}
	}()
}

// CommitUpdate ends a running update trial: the new binary reached the server.
func CommitUpdate() {
	trial.Lock()
	exe, active := trial.exe, trial.active
	trial.active = false
	trial.Unlock()
	if !active {
		return
	}
	markerMu.Lock()
	defer markerMu.Unlock()
	if err := os.Remove(exe + ".pending"); err == nil {
		fsutil.SyncDir(filepath.Dir(exe))
		os.Remove(exe + ".failed")
		log.Printf("update confirmed (previous binary kept as %s.prev)", filepath.Base(exe))
	}
}

// rollbackLocked puts <exe>.prev back and re-executes it. markerMu held.
func rollbackLocked(exe string, p pendingUpdate, reason string) {
	log.Printf("update to %s failed: %s; rolling back", p.Version, reason)
	writeJSON(exe+".failed", failedUpdate{Version: p.Version, SHA256: p.SHA256, At: time.Now().Unix(), Reason: reason})
	if _, err := os.Stat(exe + ".prev"); err != nil {
		os.Remove(exe + ".pending")
		log.Printf("rollback: no previous binary (%v); staying on %s", err, p.Version)
		return
	}
	if err := copyFileSync(exe+".prev", exe); err != nil {
		log.Printf("rollback: %v", err)
		return // keep the marker: the next start retries the rollback
	}
	os.Remove(exe + ".pending")
	fsutil.SyncDir(filepath.Dir(exe))
	log.Printf("rolled back; restarting previous binary")
	if err := execFn(exe, os.Args, os.Environ()); err != nil {
		log.Printf("rollback exec: %v; exiting for the supervisor to restart", err)
		exitFn(1)
	}
}

// selfUpdate downloads the new binary from the server and installs it as a trial.
// versionLess compares dotted versions ("v0.1.2"); non-numeric ("dev")
// never counts as less, so dev builds are not auto-updated either way.
func versionLess(a, b string) bool {
	parse := func(v string) ([]int, bool) {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if v == "" {
			return nil, false
		}
		var out []int
		for _, p := range strings.Split(v, ".") {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil, false
			}
			out = append(out, n)
		}
		return out, true
	}
	av, ok1 := parse(a)
	bv, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < len(av) || i < len(bv); i++ {
		var x, y int
		if i < len(av) {
			x = av[i]
		}
		if i < len(bv) {
			y = bv[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func (a *Agent) selfUpdate(up proto.UpdateInfo) {
	// Downgrade/replay guard: only ever move forward. A compromised or
	// misconfigured server must not loop-install an older binary.
	if !versionLess(a.opt.Version, up.Version) {
		log.Printf("update to %s refused: not newer than current %s", up.Version, a.opt.Version)
		return
	}
	if !updMu.TryLock() {
		log.Printf("update to %s: another update is in progress", up.Version)
		return
	}
	defer updMu.Unlock()
	exe, err := executable()
	if err != nil {
		return
	}
	if err := a.installUpdate(exe, up); err != nil {
		log.Printf("update to %s: %v", up.Version, err)
		return
	}
	log.Printf("updated to %s, restarting", up.Version)
	exitFn(0)
}

var errSkip = errors.New("skipped")

func (a *Agent) installUpdate(exe string, up proto.UpdateInfo) error {
	lock, err := os.OpenFile(exe+".update.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("another update holds the lock: %w", errSkip)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	markerMu.Lock()
	_, perr := os.Stat(exe + ".pending")
	markerMu.Unlock()
	if perr == nil {
		return fmt.Errorf("a previous update is still on trial: %w", errSkip)
	}
	want := strings.ToLower(up.SHA256)
	if len(want) != 64 {
		return errors.New("missing checksum")
	}
	var f failedUpdate
	if readJSON(exe+".failed", &f) && f.SHA256 == want && time.Since(time.Unix(f.At, 0)) < failedRetry {
		return fmt.Errorf("this build failed its trial at %s (%s): %w", time.Unix(f.At, 0).Format(time.RFC3339), f.Reason, errSkip)
	}

	u := strings.TrimRight(a.opt.Server, "/") + up.URL
	log.Printf("self-update to %s from %s", up.Version, u)
	cl := &http.Client{Timeout: 5 * time.Minute}
	if a.opt.Insecure {
		cl.Transport = &http.Transport{TLSClientConfig: insecureTLS()}
	}
	resp, err := cl.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp := exe + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, 100<<20))
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("download: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		os.Remove(tmp)
		return fmt.Errorf("checksum mismatch (got %s)", got)
	}
	// the new binary must run and report the expected version
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	vout, err := exec.CommandContext(ctx, tmp, "version").Output()
	cancel()
	if err != nil || normVer(string(vout)) != normVer(up.Version) {
		os.Remove(tmp)
		writeJSON(exe+".failed", failedUpdate{Version: up.Version, SHA256: want, At: time.Now().Unix(), Reason: fmt.Sprintf("version check: %q %v", strings.TrimSpace(string(vout)), err)})
		return fmt.Errorf("new binary failed its version check (%q, %v)", strings.TrimSpace(string(vout)), err)
	}
	if err := copyFileSync(exe, exe+".prev"); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("keep previous binary: %w", err)
	}
	markerMu.Lock()
	defer markerMu.Unlock()
	if err := writeJSON(exe+".pending", pendingUpdate{Version: up.Version, SHA256: want, Started: time.Now().Unix()}); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		os.Remove(tmp)
		os.Remove(exe + ".pending")
		return err
	}
	fsutil.SyncDir(filepath.Dir(exe))
	return nil
}
