package history

import (
	"math"
	"path/filepath"
	"testing"
)

func TestMinuteAveraging(t *testing.T) {
	s := NewSeries()
	base := int64(1_700_000_040) // minute aligned (divisible by 60)
	for i := 0; i < 60; i += 2 {
		s.Add(base+int64(i), float64(i)) // 0..58 → avg 29
	}
	s.Tick(base + 61)
	pts := s.Fine.Range(base, base)
	if len(pts) != 1 || pts[0].V != 29 {
		t.Fatalf("fine avg = %+v", pts)
	}
}

func TestDownsampleTo15Min(t *testing.T) {
	s := NewSeries()
	base := int64(1_700_000_100) - int64(1_700_000_100)%CoarseStep
	// one sample per minute for 30 minutes, value = minute index
	for m := 0; m < 30; m++ {
		s.Add(base+int64(m*60), float64(m))
	}
	s.Tick(base + 31*60)
	c := s.Coarse.Range(base, base+CoarseStep)
	if len(c) != 2 {
		t.Fatalf("want 2 coarse points, got %d", len(c))
	}
	if c[0].V != 7 || c[1].V != 22 { // avg(0..14)=7, avg(15..29)=22
		t.Fatalf("coarse = %+v", c)
	}
	// Query over 7 days uses coarse ring
	if q := s.Query(base-86400*7, base+CoarseStep); len(q) == 0 || q[len(q)-1].V != 22 {
		t.Fatalf("query coarse = %v", q[len(q)-1])
	}
}

func TestRingGapAndWrap(t *testing.T) {
	r := NewRing(60, 10)
	r.Put(600, 1)
	r.Put(660, 2)
	r.Put(600+60*5, 6) // gap of 3 slots → NaN
	pts := r.Range(600, 900)
	if len(pts) != 6 || !math.IsNaN(float64(pts[2].V)) || pts[5].V != 6 {
		t.Fatalf("gap: %+v", pts)
	}
	r.Put(600+60*30, 9) // jump past capacity clears all
	pts = r.Range(0, 600+60*30)
	if len(pts) != 10 || pts[9].V != 9 || !math.IsNaN(float64(pts[0].V)) {
		t.Fatalf("wrap: %+v", pts)
	}
	r.Put(600, 5) // too old, ignored
	if p := r.Range(600, 600); len(p) != 0 {
		t.Fatalf("old point visible: %v", p)
	}
}

func TestPruneAndPersist(t *testing.T) {
	st := NewStore()
	st.Add("n:a:cpu", 1000, 10)
	st.Add("n:b:cpu", 1_700_000_000, 10)
	st.Tick(1_700_000_100)
	if len(st.M) != 1 {
		t.Fatalf("prune failed: %v", st.Keys(""))
	}
	p := filepath.Join(t.TempDir(), "h.gob")
	if err := st.Save(p); err != nil {
		t.Fatal(err)
	}
	st2 := NewStore()
	if err := st2.Load(p); err != nil {
		t.Fatal(err)
	}
	if pts := st2.Query("n:b:cpu", 1_700_000_000-60, 1_700_000_100); len(pts) == 0 {
		t.Fatal("no points after load")
	}
}

// A 24h query whose start was rounded down to the minute must still be served
// from the 1-minute ring, not the 15-minute one.
func TestQuery24hUsesFineRing(t *testing.T) {
	s := NewSeries()
	now := int64(1_800_000_030)
	for ts := now - 2*86400; ts <= now; ts += 60 {
		s.Add(ts, 1)
	}
	s.Tick(now + 120)
	from := (now - 86400) / FineStep * FineStep
	pts := s.Query(from, now)
	n := 0
	for _, p := range pts {
		if p.V == p.V {
			n++
		}
	}
	if n < FineSlots-2 {
		t.Fatalf("24h query returned %d fine points, want ~%d", n, FineSlots)
	}
}

func TestResizeKeepsNewest(t *testing.T) {
	defer SetRetention(1, 30)
	s := NewSeries()
	base := int64(1_700_000_000) / 60 * 60
	for i := int64(0); i < 1440; i++ {
		s.Add(base+i*60, float64(i))
	}
	s.Tick(base + 1441*60)
	SetRetention(2, 30)
	st := &Store{M: map[string]*Series{"k": s}}
	st.Resize()
	if len(s.Fine.Vals) != 2880 && len(st.M["k"].Fine.Vals) != 2880 {
		t.Fatalf("not resized")
	}
	pts := st.Query("k", base, base+1440*60)
	last := pts[len(pts)-1]
	if last.V != 1439 {
		t.Fatalf("newest value lost: %+v", last)
	}
	SetRetention(1, 30)
	st.Resize()
	if n := len(st.M["k"].Fine.Vals); n != 1440 {
		t.Fatalf("shrink: %d", n)
	}
}

func TestLateSamplesDoNotPolluteHistory(t *testing.T) {
	s := NewSeries()
	base := int64(1_800_000_000) / FineStep * FineStep
	s.Add(base, 10)
	s.Add(base+60, 20)
	s.Add(base+125, 30) // minute 2 in progress
	s.Add(base+5, 99)   // late sample for minute 0 (has data): ignored
	s.Add(base+130, 40) // minute 2 continues normally
	s.Tick(base + 200)
	pts := s.Fine.Range(base, base+120)
	if len(pts) != 3 || pts[0].V != 10 || pts[1].V != 20 || pts[2].V != 35 {
		t.Fatalf("history polluted by a late sample: %+v", pts)
	}
	// a late sample for an empty minute fills the gap
	s.Add(base+300, 1)
	s.Add(base+400, 2)
	s.Add(base+250, 7) // minute 4 had no data
	s.Tick(base + 500)
	if p := s.Fine.Range(base+240, base+240); len(p) != 1 || p[0].V != 7 {
		t.Fatalf("gap not filled: %+v", p)
	}
}
