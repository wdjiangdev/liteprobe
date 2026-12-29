// Package history keeps compact time series in fixed-size rings:
// 24h at 1-minute resolution and 30d at 15-minute resolution.
// Raw samples are averaged into the minute bucket, minute averages into the
// 15-minute bucket. Everything lives in memory and is snapshotted to one gob file.
package history

import (
	"compress/gzip"
	"encoding/gob"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/wdjiangdev/liteprobe/internal/fsutil"
)

const (
	FineStep   = 60
	CoarseStep = 900
)

// Ring sizes follow the retention settings (default 1 day fine / 30 days coarse).
// Change them with SetRetention and then Store.Resize.
var (
	FineSlots   = 1440 // 24h
	CoarseSlots = 2880 // 30d
)

// SetRetention sets how many days of 1-minute and 15-minute points to keep.
func SetRetention(fineDays, coarseDays int) {
	if fineDays < 1 {
		fineDays = 1
	}
	if coarseDays < 1 {
		coarseDays = 1
	}
	FineSlots = fineDays * 86400 / FineStep
	CoarseSlots = coarseDays * 86400 / CoarseStep
}

// FineSpan is the time span (seconds) covered by the fine ring.
func FineSpan() int64 { return int64(FineStep * FineSlots) }

// resize returns a ring of n slots holding the newest data of r.
func (r *Ring) resize(n int) *Ring {
	if len(r.Vals) == n {
		return r
	}
	nr := NewRing(r.Step, n)
	if r.Head == 0 {
		return nr
	}
	nr.Head = r.Head
	old := int64(len(r.Vals))
	keep := old
	if int64(n) < keep {
		keep = int64(n)
	}
	for s := r.Head - keep + 1; s <= r.Head; s++ {
		if s >= 0 {
			nr.Vals[s%int64(n)] = r.Vals[s%old]
		}
	}
	return nr
}

var NaN = float32(math.NaN())

// Ring is a circular buffer addressed by absolute slot number (ts/Step).
type Ring struct {
	Step int64
	Head int64 // absolute slot of the most recent write, 0 = empty
	Vals []float32
}

func NewRing(step int64, n int) *Ring {
	r := &Ring{Step: step, Vals: make([]float32, n)}
	for i := range r.Vals {
		r.Vals[i] = NaN
	}
	return r
}

func (r *Ring) Put(ts int64, v float32) {
	slot := ts / r.Step
	n := int64(len(r.Vals))
	if r.Head == 0 {
		r.Head = slot
	}
	if slot > r.Head {
		gap := slot - r.Head
		if gap > n {
			gap = n
		}
		for i := int64(1); i <= gap; i++ {
			r.Vals[(slot-gap+i)%n] = NaN
		}
		r.Head = slot
	} else if slot <= r.Head-n {
		return // too old
	}
	r.Vals[slot%n] = v
}

// fillGap writes v at ts only when that slot is inside the ring, not newer
// than the head, and holds no data yet.
func (r *Ring) fillGap(ts int64, v float32) {
	slot := ts / r.Step
	n := int64(len(r.Vals))
	if r.Head == 0 || slot > r.Head || slot <= r.Head-n || slot < 0 {
		return
	}
	if x := r.Vals[slot%n]; x == x { // not NaN: keep the existing value
		return
	}
	r.Vals[slot%n] = v
}

// Point is a [unix ts, value] pair; value NaN means no data.
type Point struct {
	T int64
	V float32
}

// Range returns the points with timestamps in [from, to].
func (r *Ring) Range(from, to int64) []Point {
	if r.Head == 0 {
		return nil
	}
	n := int64(len(r.Vals))
	lo, hi := from/r.Step, to/r.Step
	if hi > r.Head {
		hi = r.Head
	}
	if lo <= r.Head-n {
		lo = r.Head - n + 1
	}
	var out []Point
	for s := lo; s <= hi; s++ {
		out = append(out, Point{T: s * r.Step, V: r.Vals[s%n]})
	}
	return out
}

type bucket struct {
	Slot  int64
	Sum   float64
	Count int
}

func (b *bucket) add(slot int64, v float64) (flushSlot int64, avg float64, flushed bool) {
	if b.Count > 0 && slot != b.Slot {
		flushSlot, avg, flushed = b.Slot, b.Sum/float64(b.Count), true
		b.Sum, b.Count = 0, 0
	}
	b.Slot = slot
	b.Sum += v
	b.Count++
	return
}

func (b *bucket) take() (int64, float64, bool) {
	if b.Count == 0 {
		return 0, 0, false
	}
	s, a := b.Slot, b.Sum/float64(b.Count)
	b.Sum, b.Count = 0, 0
	return s, a, true
}

// Series aggregates samples into fine and coarse rings.
type Series struct {
	Fine, Coarse *Ring
	FB, CB       bucket
}

func NewSeries() *Series {
	return &Series{Fine: NewRing(FineStep, FineSlots), Coarse: NewRing(CoarseStep, CoarseSlots)}
}

// Add records a raw sample at unix time ts.
func (s *Series) Add(ts int64, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	slot := ts / FineStep
	if (s.FB.Count > 0 && slot < s.FB.Slot) || (s.Fine.Head > 0 && slot <= s.Fine.Head) {
		// a late (out-of-order) sample, e.g. a replayed backlog: it must not
		// flush or restart the minute in progress nor overwrite existing data,
		// so it only fills a minute that has no data yet
		s.Fine.fillGap(slot*FineStep, float32(v))
		return
	}
	if fs, avg, ok := s.FB.add(slot, v); ok {
		s.commitFine(fs, avg)
	}
}

func (s *Series) commitFine(slot int64, avg float64) {
	ts := slot * FineStep
	s.Fine.Put(ts, float32(avg))
	if cs, cavg, ok := s.CB.add(ts/CoarseStep, avg); ok {
		s.Coarse.Put(cs*CoarseStep, float32(cavg))
	}
}

// Tick flushes buckets whose period has ended by now.
func (s *Series) Tick(now int64) {
	if s.FB.Count > 0 && s.FB.Slot < now/FineStep {
		if fs, avg, ok := s.FB.take(); ok {
			s.commitFine(fs, avg)
		}
	}
	if s.CB.Count > 0 && s.CB.Slot < now/CoarseStep {
		if cs, avg, ok := s.CB.take(); ok {
			s.Coarse.Put(cs*CoarseStep, float32(avg))
		}
	}
}

// Query picks the ring by span: <= 24h uses fine, otherwise coarse.
// One extra step of slack: callers round "from" down to the step, so a 24h
// query spans slightly more than 24h and must still use the fine ring.
func (s *Series) Query(from, to int64) []Point {
	if to-from <= FineStep*int64(len(s.Fine.Vals)+1) {
		return s.Fine.Range(from, to)
	}
	return s.Coarse.Range(from, to)
}

func (s *Series) lastSlot() int64 {
	h := s.Fine.Head * FineStep
	if c := s.Coarse.Head * CoarseStep; c > h {
		h = c
	}
	if f := s.FB.Slot * FineStep; f > h {
		h = f
	}
	return h
}

// Store is a concurrency-safe set of named series.
type Store struct {
	mu     sync.Mutex
	saveMu sync.Mutex // serializes Save so snapshots land in order
	M      map[string]*Series
}

func NewStore() *Store { return &Store{M: map[string]*Series{}} }

func (st *Store) Add(key string, ts int64, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return // never let a poisoned value into history (breaks JSON output)
	}
	st.mu.Lock()
	s := st.M[key]
	if s == nil {
		s = NewSeries()
		st.M[key] = s
	}
	s.Add(ts, v)
	st.mu.Unlock()
}

func (st *Store) Query(key string, from, to int64) []Point {
	st.mu.Lock()
	defer st.mu.Unlock()
	if s := st.M[key]; s != nil {
		return s.Query(from, to)
	}
	return nil
}

// Resize applies the current ring sizes to every series.
func (st *Store) Resize() {
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, s := range st.M {
		if s == nil || s.Fine == nil || s.Coarse == nil {
			delete(st.M, k) // never let a malformed entry panic the resize
			continue
		}
		s.Fine = s.Fine.resize(FineSlots)
		s.Coarse = s.Coarse.resize(CoarseSlots)
	}
}

// Stats returns the series count and an estimate of their memory use in bytes.
func (st *Store) Stats() (series int, bytes int64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, s := range st.M {
		if s == nil || s.Fine == nil || s.Coarse == nil {
			continue
		}
		bytes += int64(len(s.Fine.Vals)+len(s.Coarse.Vals))*4 + 96
	}
	return len(st.M), bytes
}

// Retain keeps only series whose key satisfies keep; returns how many were removed.
func (st *Store) Retain(keep func(key string) bool) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	n := 0
	for k := range st.M {
		if !keep(k) {
			delete(st.M, k)
			n++
		}
	}
	return n
}

func (st *Store) Keys(prefix string) []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []string
	for k := range st.M {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Tick flushes all series and prunes those idle for more than 30 days.
func (st *Store) Tick(now int64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, s := range st.M {
		if s == nil || s.Fine == nil || s.Coarse == nil {
			delete(st.M, k)
			continue
		}
		s.Tick(now)
		if now-s.lastSlot() > int64(CoarseStep*CoarseSlots) {
			delete(st.M, k)
		}
	}
}

func (st *Store) DeletePrefix(prefix string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for k := range st.M {
		if strings.HasPrefix(k, prefix) {
			delete(st.M, k)
		}
	}
}

// Encode writes the whole store as gzip-compressed gob (the history.gob format).
func (st *Store) Encode(w io.Writer) error {
	// Deep-copy under the lock, encode unlocked: gob+gzip of the whole
	// history must not stall Add/Query for its whole duration.
	st.mu.Lock()
	m := make(map[string]*Series, len(st.M))
	for k, s := range st.M {
		if s == nil {
			m[k] = nil // keep: gob rejects it, same as before
			continue
		}
		cp := *s
		if s.Fine != nil {
			f := *s.Fine
			f.Vals = append([]float32(nil), s.Fine.Vals...)
			cp.Fine = &f
		}
		if s.Coarse != nil {
			c := *s.Coarse
			c.Vals = append([]float32(nil), s.Coarse.Vals...)
			cp.Coarse = &c
		}
		m[k] = &cp
	}
	st.mu.Unlock()
	zw := gzip.NewWriter(w)
	if err := gob.NewEncoder(zw).Encode(m); err != nil {
		return err
	}
	return zw.Close()
}

// maxRingVals bounds a decoded ring: retention settings keep rings far
// below this, so anything bigger is a crafted file, not real history.
const maxRingVals = 1 << 20

func validRing(r *Ring, step int64) bool {
	return r != nil && r.Step == step && r.Head >= 0 &&
		len(r.Vals) > 0 && len(r.Vals) <= maxRingVals
}

func validBucket(b bucket) bool {
	return b.Count >= 0 && b.Slot >= 0 && !math.IsNaN(b.Sum) && !math.IsInf(b.Sum, 0)
}

// Decode reads data written by Encode/Save without touching any store.
// The decoded map is validated entry by entry: a crafted history.gob with
// nil series/rings, a zero step or an empty ring would otherwise panic on
// Load (Resize) or on the first Put/Range, and since the file is already on
// disk that panic repeats on every start — a crash loop. Rejecting it here
// makes backup import refuse the file and startup fall back to empty.
func Decode(r io.Reader) (map[string]*Series, error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	m := map[string]*Series{}
	// Cap decompressed size so a crafted gzip cannot expand unboundedly.
	if err := gob.NewDecoder(io.LimitReader(zr, 1<<30)).Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]*Series{}
	}
	for k, s := range m {
		if s == nil || !validRing(s.Fine, FineStep) || !validRing(s.Coarse, CoarseStep) ||
			!validBucket(s.FB) || !validBucket(s.CB) {
			return nil, &DecodeError{Key: k}
		}
	}
	return m, nil
}

// DecodeError reports a structurally invalid series in a history file.
type DecodeError struct{ Key string }

func (e *DecodeError) Error() string {
	return "history series " + e.Key + " is malformed"
}

// Replace swaps in a decoded series map (live restore).
func (st *Store) Replace(m map[string]*Series) {
	if m == nil {
		m = map[string]*Series{}
	}
	st.mu.Lock()
	st.M = m
	st.mu.Unlock()
}

func (st *Store) Save(path string) error {
	st.saveMu.Lock()
	defer st.saveMu.Unlock()
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(0600); err != nil {
		return fail(err)
	}
	if err := st.Encode(f); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	fsutil.SyncDir(filepath.Dir(path))
	return nil
}

func (st *Store) Load(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	m, err := Decode(f)
	if err != nil {
		return err
	}
	st.Replace(m)
	st.Resize()
	return nil
}
