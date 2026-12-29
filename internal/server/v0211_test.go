package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// /download/SHA256SUMS lists the agent binaries the panel serves, in
// sha256sum format, so install.sh can verify a panel download.
func TestDownloadSHA256SUMS(t *testing.T) {
	s, ts := newTestServer(t)
	dist := t.TempDir()
	s.opt.DistDir = dist
	bin := []byte("fake-arm64-binary")
	if err := os.WriteFile(filepath.Join(dist, "liteprobe-linux-arm64"), bin, 0755); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(ts.URL + "/download/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	h := sha256.Sum256(bin)
	want := hex.EncodeToString(h[:]) + "  liteprobe-linux-arm64\n"
	if resp.StatusCode != 200 || !strings.Contains(string(b), want) {
		t.Fatalf("status %d body %q want %q", resp.StatusCode, b, want)
	}
	// the binary itself is still served with the same checksum header
	resp, err = http.Get(ts.URL + "/download/agent-linux-arm64")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("X-Checksum-Sha256") != hex.EncodeToString(h[:]) {
		t.Fatal("checksum header")
	}
}

// The embedded install.sh must keep its "not a concrete version" guard after the
// panel substitutes its own version for the placeholder.
func TestInstallScriptPlaceholderGuard(t *testing.T) {
	raw, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "__LP_DEFAULT_VERSION__") != 1 {
		t.Fatal("install.sh must contain the placeholder exactly once (DEFAULT_VERSION=); write other uses split, e.g. \"__LP_DEFAULT\"\"_VERSION__\"")
	}
	s, ts := newTestServer(t)
	s.opt.Install = raw
	resp, err := http.Get(ts.URL + "/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), `DEFAULT_VERSION="0.1.0"`) || !strings.Contains(string(b), `"__LP_DEFAULT""_VERSION__"`) {
		t.Fatal("served script lost its version guard")
	}
}
