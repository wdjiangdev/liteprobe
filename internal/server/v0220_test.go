package server

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// v0.2.20 (review batch 3, data safety): transient 0,0 readings and
// non-reboot counter drops must not recount the whole counter on recovery.
func TestTrafficTransientZeroAndDrop(t *testing.T) {
	loc := time.UTC
	d := time.Date(2026, 5, 20, 0, 0, 0, 0, loc)
	var tr Traffic
	tr.Update(100000, 50000, 10000, d, 1)
	tr.Update(101000, 50500, 10060, d.Add(time.Minute), 1)
	if tr.In != 1000 || tr.Out != 500 {
		t.Fatalf("delta: %+v", tr)
	}
	tr.Update(0, 0, 10120, d.Add(2*time.Minute), 1) // /proc read failure
	tr.Update(102000, 51000, 10180, d.Add(3*time.Minute), 1)
	if tr.In != 2000 || tr.Out != 1000 {
		t.Fatalf("transient zero recounted: %+v", tr)
	}
	// interface removed then re-added: drop, then counter returns
	tr.Update(2000, 1000, 10240, d.Add(4*time.Minute), 1)
	tr.Update(103000, 51500, 10300, d.Add(5*time.Minute), 1)
	if tr.In != 3000 || tr.Out != 1500 {
		t.Fatalf("drop recovery recounted: %+v", tr)
	}
}

// Legacy data without Cfg: first known cfg recomputes via history instead
// of zeroing the period when the boundary moved.
func TestTrafficLegacyCfgRecomputes(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, loc)
	tr := Traffic{PeriodStart: time.Date(2026, 5, 1, 0, 0, 0, 0, loc).Unix(), In: 1000, Out: 500}
	integ := func(from, to int64) (uint64, uint64) { return 300, 100 }
	tr.Align(now, 10, "10|UTC", integ) // reset day 10: new start May 10
	if tr.In != 700 || tr.Out != 400 {
		t.Fatalf("legacy cfg zeroed instead of recompute: %+v", tr)
	}
}

// data.json = "null" must fall back to .bak, and the first Save after
// recovery must not rotate the corrupt file over the good .bak.
func TestStoreNullFallsBackAndPreservesBak(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "data.json")
	s, err := LoadStore(p)
	if err != nil {
		t.Fatal(err)
	}
	s.D.Settings.SiteTitle = "v1"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s.D.Settings.SiteTitle = "v2"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(p, []byte("null"), 0600)
	s2, err := LoadStore(p)
	if err != nil {
		t.Fatal(err)
	}
	if s2.D.Settings.SiteTitle != "v1" {
		t.Fatalf("null not treated as corrupt, got %q", s2.D.Settings.SiteTitle)
	}
	if err := s2.Save(); err != nil {
		t.Fatal(err)
	}
	bak, err := os.ReadFile(p + ".bak")
	if err != nil {
		t.Fatal(err)
	}
	if string(bytes.TrimSpace(bak)) == "null" || !bytes.Contains(bak, []byte(`"v1"`)) {
		t.Fatalf(".bak destroyed by first save after recovery: %s", bak)
	}
}

func TestSanitizeReport(t *testing.T) {
	rep := &proto.Report{CPU: math.Inf(1), Load1: math.NaN(), TCPConns: -5,
		Nets: []proto.NetStat{{Key: "ct", Ms: 1e12, Avg: -50, Loss: 999}}}
	sanitizeReport(rep)
	if rep.CPU != 10000 || rep.Load1 != 0 || rep.TCPConns != 0 ||
		rep.Nets[0].Ms != 600000 || rep.Nets[0].Avg != -1 || rep.Nets[0].Loss != 100 {
		t.Fatalf("not sanitized: %+v", rep)
	}
}
