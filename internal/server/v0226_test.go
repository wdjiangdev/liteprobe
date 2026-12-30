package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// A reconnecting agent replays its backlog as back-to-back frames; none may
// be dropped by the per-connection result limiter.
func TestBackToBackResultFramesAllStored(t *testing.T) {
	s, ts := newTestServer(t)
	reg := s.store.D.Groups[0].RegToken
	c, w := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "n", MachineID: "m-b2b", Version: "0.1.0"})
	readEnv(t, c) // initial config
	s.store.mu.Lock()
	s.store.D.Services = []*Service{{ID: "sv", Name: "web", Type: "http", Interval: 60, Runners: []string{w.NodeID}}}
	s.store.mu.Unlock()
	now := time.Now().Unix()
	for i := 0; i < 5; i++ {
		b, _ := proto.Encode(proto.TypeTaskResult, []proto.TaskResult{{Kind: "svc", ID: "sv", OK: false, Err: "x", At: now - 10 + int64(i)}})
		if err := c.WriteMessage(websocket.TextMessage, b); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		r := s.svcRes["sv"][w.NodeID]
		fails := 0
		if r != nil {
			fails = r.Fails
		}
		s.mu.Unlock()
		if fails == 5 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of 5 back-to-back frames stored", fails)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTokenBucket(t *testing.T) {
	b := newTokenBucket(5, 12)
	t0 := time.Unix(1000, 0)
	for i := 0; i < 12; i++ {
		if !b.allow(t0) {
			t.Fatalf("burst frame %d dropped", i)
		}
	}
	if b.allow(t0) {
		t.Fatal("13th instant frame allowed")
	}
	if !b.allow(t0.Add(200 * time.Millisecond)) {
		t.Fatal("refill at 5/s not applied")
	}
	if b.allow(t0.Add(250 * time.Millisecond)) {
		t.Fatal("sustained rate exceeded")
	}
	// 10s idle refills to burst, not beyond
	n := 0
	for b.allow(t0.Add(10 * time.Second)) {
		n++
	}
	if n != 12 {
		t.Fatalf("refill capped at burst: got %d", n)
	}
}

func TestTruncateBytesUTF8Safe(t *testing.T) {
	for _, s := range []string{strings.Repeat("题", 1000), strings.Repeat("a", 3000), strings.Repeat("a题😀", 500)} {
		for _, max := range []int{2040, 2041, 2042, 10, 4} {
			got := truncateBytes(s, max)
			if len(got) > max || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
				t.Fatalf("max %d: %d bytes valid=%v", max, len(got), utf8.ValidString(got))
			}
		}
	}
	if truncateBytes("短", 2040) != "短" {
		t.Fatal("short string mangled")
	}
	if truncateBytes(strings.Repeat("x", 10), 2) != "" {
		t.Fatal("max below ellipsis size must yield empty")
	}
}

func TestNotifyRetryOnlyFailedChannels(t *testing.T) {
	s := alertServer(t)
	oldWaits, oldSend := notifyRetryWaits, sendChannelFn
	t.Cleanup(func() { notifyRetryWaits, sendChannelFn = oldWaits, oldSend })
	notifyRetryWaits = []time.Duration{0, time.Millisecond, time.Millisecond}
	var mu sync.Mutex
	calls := map[string]int{}
	failLeft := 1
	sendChannelFn = func(ch *Channel, e Event, title, body string) error {
		mu.Lock()
		defer mu.Unlock()
		calls[ch.ID]++
		if ch.ID == "b" && failLeft > 0 {
			failLeft--
			return errors.New("boom")
		}
		return nil
	}
	as := AlertSettings{Channels: []*Channel{{ID: "a", Name: "A", Type: "webhook", Enabled: true}, {ID: "b", Name: "B", Type: "webhook", Enabled: true}}}
	s.alert.Step("k", true, 0, 0, time.Now()) // firing
	s.notifyRetry(as, Event{Key: "k", State: "firing"})
	if calls["a"] != 1 || calls["b"] != 2 {
		t.Fatalf("retry resent working channels: %v", calls)
	}

	// no channel configured: one attempt, no retry loop
	calls = map[string]int{}
	start := time.Now()
	notifyRetryWaits = []time.Duration{0, 200 * time.Millisecond, 200 * time.Millisecond}
	s.notifyRetry(AlertSettings{}, Event{Key: "k", State: "firing"})
	if time.Since(start) > 150*time.Millisecond {
		t.Fatal("retried with no channel configured")
	}

	// alert recovered before the retry: the firing notice is not re-sent
	notifyRetryWaits = []time.Duration{0, time.Millisecond, time.Millisecond}
	calls, failLeft = map[string]int{}, 5
	s.alert.Step("k", false, 0, 0, time.Now()) // resolved
	s.notifyRetry(as, Event{Key: "k", State: "firing"})
	if calls["b"] != 1 {
		t.Fatalf("firing re-sent after recovery: %v", calls)
	}
	// a resolved notice is still retried
	calls, failLeft = map[string]int{}, 1
	s.notifyRetry(as, Event{Key: "k", State: "resolved"})
	if calls["b"] != 2 || calls["a"] != 1 {
		t.Fatalf("resolved retry: %v", calls)
	}
}

func TestBackupErrorCodes(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i := 0; i < 17; i++ {
		tw.WriteHeader(&tar.Header{Name: "x" + itoa(i), Mode: 0600, Size: 1, Typeflag: tar.TypeReg})
		tw.Write([]byte("x"))
	}
	tw.Close()
	gz.Close()
	_, err := ReadBackup(&buf)
	if err == nil {
		t.Fatal("too many entries accepted")
	}
	if c, _ := errCode(err.Error()); c != "backup_too_many_entries" {
		t.Fatalf("too many entries: %v → %q", err, c)
	}
	// a decompressed stream over the cap is "too large", not "corrupt: unexpected EOF"
	cr := &capReader{r: strings.NewReader(strings.Repeat("a", 100)), n: 10}
	_, err = io.ReadAll(cr)
	if c, _ := errCode(backupReadErr(err).Error()); c != "backup_too_large" {
		t.Fatalf("cap overrun: %v → %q", err, c)
	}
	if b, err := io.ReadAll(&capReader{r: strings.NewReader("abc"), n: 3}); err != nil || string(b) != "abc" {
		t.Fatalf("exact-size stream: %q %v", b, err)
	}
	if c, d := errCode("备份文件过大：data.json"); c != "backup_too_large" || d != "data.json" {
		t.Fatalf("entry too large: %q %q", c, d)
	}
	if c, _ := errCode(backupReadErr(io.ErrUnexpectedEOF).Error()); c != "backup_corrupt" {
		t.Fatal("other read errors stay corrupt")
	}
}
