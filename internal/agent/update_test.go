package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

func script(ver string) []byte { return []byte("#!/bin/sh\necho " + ver + "\n") }

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func setupExe(t *testing.T, content []byte) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "liteprobe")
	if err := os.WriteFile(exe, content, 0755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func serve(t *testing.T, body []byte) *httptest.Server {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	t.Cleanup(ts.Close)
	return ts
}

func mustRead(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestInstallUpdateOK(t *testing.T) {
	old, nw := script("0.2.10"), script("0.2.11")
	exe := setupExe(t, old)
	a := &Agent{opt: Options{Server: serve(t, nw).URL}}
	if err := a.installUpdate(exe, proto.UpdateInfo{Version: "0.2.11", URL: "/download/agent-linux-arm64", SHA256: sum(nw)}); err != nil {
		t.Fatal(err)
	}
	if mustRead(t, exe) != string(nw) || mustRead(t, exe+".prev") != string(old) {
		t.Fatal("binary not replaced / previous not kept")
	}
	var p pendingUpdate
	if !readJSON(exe+".pending", &p) || p.Version != "0.2.11" || p.SHA256 != sum(nw) || p.Attempts != 0 {
		t.Fatalf("pending %+v", p)
	}
	if exists(exe + ".new") {
		t.Fatal("temp left behind")
	}
	// a second update while this one is on trial is refused
	if err := a.installUpdate(exe, proto.UpdateInfo{Version: "0.2.12", URL: "/x", SHA256: sum(nw)}); !errors.Is(err, errSkip) {
		t.Fatalf("stacked update: %v", err)
	}
}

func TestInstallUpdateRejects(t *testing.T) {
	old := script("0.2.10")
	t.Run("checksum", func(t *testing.T) {
		exe := setupExe(t, old)
		a := &Agent{opt: Options{Server: serve(t, script("0.2.11")).URL}}
		if err := a.installUpdate(exe, proto.UpdateInfo{Version: "0.2.11", URL: "/", SHA256: sum([]byte("other"))}); err == nil {
			t.Fatal("bad checksum accepted")
		}
		if mustRead(t, exe) != string(old) || exists(exe+".pending") || exists(exe+".new") {
			t.Fatal("state changed")
		}
	})
	t.Run("version-check", func(t *testing.T) {
		exe := setupExe(t, old)
		bad := []byte("#!/bin/sh\nexit 3\n")
		a := &Agent{opt: Options{Server: serve(t, bad).URL}}
		up := proto.UpdateInfo{Version: "0.2.11", URL: "/", SHA256: sum(bad)}
		if err := a.installUpdate(exe, up); err == nil {
			t.Fatal("broken binary accepted")
		}
		if mustRead(t, exe) != string(old) || exists(exe+".pending") {
			t.Fatal("state changed")
		}
		// remembered: not downloaded again for a while
		if err := a.installUpdate(exe, up); !errors.Is(err, errSkip) {
			t.Fatalf("failed build retried: %v", err)
		}
	})
	t.Run("wrong-version", func(t *testing.T) {
		exe := setupExe(t, old)
		b := script("0.2.99")
		a := &Agent{opt: Options{Server: serve(t, b).URL}}
		if err := a.installUpdate(exe, proto.UpdateInfo{Version: "0.2.11", URL: "/", SHA256: sum(b)}); err == nil {
			t.Fatal("wrong version accepted")
		}
	})
	t.Run("lock", func(t *testing.T) {
		exe := setupExe(t, old)
		f, _ := os.OpenFile(exe+".update.lock", os.O_CREATE|os.O_RDWR, 0600)
		defer f.Close()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		a := &Agent{opt: Options{Server: "http://127.0.0.1:1"}}
		if err := a.installUpdate(exe, proto.UpdateInfo{Version: "0.2.11", URL: "/", SHA256: sum(old)}); !errors.Is(err, errSkip) {
			t.Fatalf("lock ignored: %v", err)
		}
	})
}

func TestSelfUpdateSingleFlight(t *testing.T) {
	var exits int32
	exitFn = func(int) { atomic.AddInt32(&exits, 1) }
	defer func() { exitFn = os.Exit }()
	updMu.Lock()
	(&Agent{}).selfUpdate(proto.UpdateInfo{Version: "0.2.11"}) // returns at once: another update runs
	updMu.Unlock()
	if atomic.LoadInt32(&exits) != 0 {
		t.Fatal("concurrent update proceeded")
	}
}

type execRec struct{ n int32 }

func stubExec(t *testing.T) *execRec {
	r := &execRec{}
	execFn = func(string, []string, []string) error { atomic.AddInt32(&r.n, 1); return nil }
	t.Cleanup(func() { execFn = syscall.Exec })
	return r
}

func resetTrial() {
	trial.Lock()
	trial.active = false
	trial.Unlock()
}

func pendingAt(t *testing.T, exe, ver string, started time.Time, attempts int) {
	os.WriteFile(exe+".prev", script("0.2.10"), 0755)
	writeJSON(exe+".pending", pendingUpdate{Version: ver, SHA256: sum(script(ver)), Started: started.Unix(), Attempts: attempts})
}

func TestBootstrapCrashLoopRollsBack(t *testing.T) {
	ex := stubExec(t)
	defer resetTrial()
	exe := setupExe(t, script("0.2.11"))
	pendingAt(t, exe, "0.2.11", time.Now(), maxTrialStarts) // this start is one too many
	bootstrapAt(exe, "0.2.11", time.Now())
	if mustRead(t, exe) != string(script("0.2.10")) || exists(exe+".pending") || atomic.LoadInt32(&ex.n) != 1 {
		t.Fatal("no rollback on crash loop")
	}
	var f failedUpdate
	if !readJSON(exe+".failed", &f) || f.SHA256 != sum(script("0.2.11")) {
		t.Fatalf("failed not recorded: %+v", f)
	}
}

func TestBootstrapWindowOverRollsBack(t *testing.T) {
	ex := stubExec(t)
	defer resetTrial()
	exe := setupExe(t, script("0.2.11"))
	pendingAt(t, exe, "0.2.11", time.Now().Add(-10*time.Minute), 0)
	bootstrapAt(exe, "0.2.11", time.Now())
	if mustRead(t, exe) != string(script("0.2.10")) || atomic.LoadInt32(&ex.n) != 1 {
		t.Fatal("no rollback after window")
	}
}

func TestBootstrapTimerRollsBack(t *testing.T) {
	ex := stubExec(t)
	defer resetTrial()
	trialOverride = 2 * time.Second
	defer func() { trialOverride = 0 }()
	exe := setupExe(t, script("0.2.11"))
	pendingAt(t, exe, "0.2.11", time.Now(), 0)
	bootstrapAt(exe, "0.2.11", time.Now())
	var p pendingUpdate
	if !readJSON(exe+".pending", &p) || p.Attempts != 1 || atomic.LoadInt32(&ex.n) != 0 {
		t.Fatalf("trial not armed: %+v", p)
	}
	time.Sleep(3 * time.Second)
	if atomic.LoadInt32(&ex.n) != 1 || mustRead(t, exe) != string(script("0.2.10")) {
		t.Fatal("timer did not roll back")
	}
}

func TestBootstrapCommit(t *testing.T) {
	ex := stubExec(t)
	defer resetTrial()
	trialOverride = 2 * time.Second
	defer func() { trialOverride = 0 }()
	exe := setupExe(t, script("0.2.11"))
	pendingAt(t, exe, "0.2.11", time.Now(), 0)
	bootstrapAt(exe, "0.2.11", time.Now())
	CommitUpdate()
	time.Sleep(3 * time.Second)
	if exists(exe+".pending") || atomic.LoadInt32(&ex.n) != 0 || mustRead(t, exe) != string(script("0.2.11")) || !exists(exe+".prev") {
		t.Fatal("commit did not end the trial")
	}
}

func TestBootstrapStaleMarker(t *testing.T) {
	ex := stubExec(t)
	defer resetTrial()
	exe := setupExe(t, script("0.2.10"))
	pendingAt(t, exe, "0.2.11", time.Now(), 0) // we are still the old binary
	bootstrapAt(exe, "0.2.10", time.Now())
	if exists(exe+".pending") || atomic.LoadInt32(&ex.n) != 0 {
		t.Fatal("stale marker not cleared")
	}
}

// v0.2.22: self-update downgrade guard.
func TestVersionLessGuard(t *testing.T) {
	if !versionLess("0.2.20", "v0.2.21") || versionLess("0.2.21", "0.2.21") ||
		versionLess("0.2.21", "0.2.20") || versionLess("dev", "9.9.9") || versionLess("0.2.21", "dev") {
		t.Fatal("versionLess wrong")
	}
}
