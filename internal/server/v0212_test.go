package server

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// alertServer is a test server with alerts on and one claimed node "n1".
func alertServer(t *testing.T) *Server {
	s, _ := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Settings.Alert.Enabled = true
	MigrateAlert(&s.store.D.Settings.Alert)
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "n1", Name: "node-1", Token: "tok1", GroupID: s.store.D.Groups[0].ID, ResetDay: 1})
	s.store.mu.Unlock()
	return s
}

func TestConnectedButSilentNodeGoesOffline(t *testing.T) {
	s := alertServer(t)
	now := time.Now()
	s.started = now.Add(-time.Hour)
	s.mu.Lock()
	s.rt["n1"] = &nodeRT{conn: &agentConn{}, rep: &proto.Report{CPU: 1}, repAt: now.Unix(), recent: map[string]*recentRing{}, lastSeq: map[string]uint64{}}
	s.mu.Unlock()
	s.store.D.Nodes[0].Info.LastSeen = now.Unix()
	if !s.nodeOnline("n1") {
		t.Fatal("fresh report must be online")
	}
	// connection still open, but no report for 10 minutes
	old := now.Add(-10 * time.Minute).Unix()
	s.mu.Lock()
	s.rt["n1"].repAt = old
	s.mu.Unlock()
	s.store.D.Nodes[0].Info.LastSeen = old
	if s.nodeOnline("n1") {
		t.Fatal("stale report must count as offline")
	}
	if st := s.publicState(false); st.Nodes[0].Online || st.Nodes[0].Report != nil {
		t.Fatalf("public state still online: %+v", st.Nodes[0])
	}
	s.evalAlerts(now)
	firing := strings.Join(s.alert.Firing(), ",")
	if !strings.Contains(firing, "n:n1:offline") {
		t.Fatalf("offline alert not firing for a silent agent: %q", firing)
	}
}

func TestStaleServiceResultResolvesAsUnknown(t *testing.T) {
	s := alertServer(t)
	now := time.Now()
	s.store.D.Services = []*Service{{ID: "sv", Name: "web", Type: "http", Target: "https://example.com", Interval: 60, Runners: []string{"n1"}}}
	s.mu.Lock()
	s.svcRes["sv"] = map[string]*taskRes{"n1": {TaskResult: proto.TaskResult{Kind: "svc", ID: "sv", OK: false, Err: "timeout", At: now.Unix()}, Fails: 5}}
	s.mu.Unlock()
	s.evalAlerts(now)
	if !strings.Contains(strings.Join(s.alert.Firing(), ","), "s:sv:n1:down") {
		t.Fatal("service down alert should fire")
	}
	// the runner stopped: last result is 10 minutes old
	later := now.Add(10 * time.Minute)
	s.evalAlerts(later)
	if len(s.alert.Firing()) != 0 {
		t.Fatalf("stale result kept the alert frozen: %v", s.alert.Firing())
	}
	ev := s.alert.Recent()
	last := ev[len(ev)-1]
	if last.State != "resolved" || !strings.Contains(last.Message, "状态未知") {
		t.Fatalf("want an 'unknown' resolution, got %+v", last)
	}
	st := s.publicStateAt(true, later)
	if st.Services[0].Status != "unknown" || !st.Services[0].Runners[0].Stale {
		t.Fatalf("stale service view: %+v", st.Services[0])
	}
}

func TestDeleteNodeClearsAlertsAndTaskState(t *testing.T) {
	s, ts := newTestServer(t)
	s.store.mu.Lock()
	s.store.D.Settings.Alert.Enabled = true
	MigrateAlert(&s.store.D.Settings.Alert)
	s.store.D.Nodes = append(s.store.D.Nodes, &Node{ID: "n1", Name: "node-1", Token: "tok1", GroupID: s.store.D.Groups[0].ID, ResetDay: 1, Info: NodeInfo{LastSeen: 1}})
	s.store.D.Services = []*Service{{ID: "sv", Name: "web", Type: "http", Interval: 60, Runners: []string{"server", "n1"}}}
	s.store.D.PingTasks = []*PingTask{{ID: "pt", Name: "p", Host: "example.com", Sources: []string{"n1"}}}
	s.store.mu.Unlock()
	now := time.Now()
	s.started = now.Add(-time.Hour)
	s.mu.Lock()
	s.svcRes["sv"] = map[string]*taskRes{"n1": {TaskResult: proto.TaskResult{OK: false, At: now.Unix()}, Fails: 9}}
	s.pingRes["pt"] = map[string]*taskRes{"n1": {}}
	s.mu.Unlock()
	s.hist.Add("s:sv:n1:up", now.Unix(), 0)
	s.evalAlerts(now)
	if len(s.alert.Firing()) < 2 {
		t.Fatalf("want offline + service alerts firing, got %v", s.alert.Firing())
	}
	c, _, _ := login(t, ts, "x", "secret-pass", "")
	if st, _ := c.do("POST", "/api/admin/node/delete", map[string]string{"id": "n1"}); st != 200 {
		t.Fatal("delete failed")
	}
	if f := s.alert.Firing(); len(f) != 0 {
		t.Fatalf("alert state of deleted node left: %v", f)
	}
	for _, e := range s.alert.Recent() {
		if e.NodeID == "n1" || strings.Contains(e.Key, ":n1:") {
			t.Fatalf("residual event: %+v", e)
		}
	}
	if contains(s.store.D.Services[0].Runners, "n1") || len(s.store.D.PingTasks[0].Sources) != 0 {
		t.Fatal("deleted node still a runner / source")
	}
	if _, ok := s.svcRes["sv"]["n1"]; ok || len(s.hist.Keys("s:sv:n1:")) != 0 {
		t.Fatal("task results / history of deleted node left")
	}
	s.evalAlerts(now.Add(time.Minute))
	if f := s.alert.Firing(); len(f) != 0 {
		t.Fatalf("alerts came back: %v", f)
	}
}

func TestAgentDataLimits(t *testing.T) {
	s := alertServer(t)
	s.store.D.Services = []*Service{{ID: "sv", Name: "web", Type: "http", Interval: 60, Runners: []string{"n1"}}, {ID: "other", Name: "x", Type: "http", Interval: 60, Runners: []string{"server"}}}
	s.store.D.PingTasks = []*PingTask{{ID: "pt", Name: "p", Host: "example.com", Sources: []string{"n1"}}}
	s.mu.Lock()
	s.rt["n1"] = &nodeRT{conn: &agentConn{}, recent: map[string]*recentRing{}, lastSeq: map[string]uint64{}}
	s.mu.Unlock()

	// latency keys: only configured ones (ct/cu/cm by default), each once
	nets := []proto.NetStat{{Key: "ct", Avg: 1, Seq: 1}, {Key: "ct", Avg: 2, Seq: 2}}
	for i := 0; i < 50; i++ {
		nets = append(nets, proto.NetStat{Key: "junk" + itoa(i), Avg: 1, Seq: 1})
	}
	s.onReport("n1", &proto.Report{Nets: nets})
	if len(s.rt["n1"].rep.Nets) != 1 || len(s.rt["n1"].recent) != 1 || len(s.hist.Keys("n:n1:lat_junk")) != 0 {
		t.Fatalf("unconfigured latency keys accepted: %+v", s.rt["n1"].rep.Nets)
	}

	now := time.Now().Unix()
	s.onTaskResults("n1", []proto.TaskResult{
		{Kind: "svc", ID: "sv", OK: true, At: now + 86400*365},       // future → clamped to now
		{Kind: "svc", ID: "other", OK: false, At: now},               // not a runner of it
		{Kind: "svc", ID: "nope", OK: false, At: now},                // no such service
		{Kind: "ping", ID: "pt", OK: true, Ms: 5, At: now - 3*86400}, // too old
		{Kind: "ping", ID: "ghost", OK: true, At: now},
	})
	if r := s.svcRes["sv"]["n1"]; r == nil || r.At > now+5 {
		t.Fatalf("future timestamp not clamped: %+v", r)
	}
	if s.svcRes["other"] != nil || s.svcRes["nope"] != nil || s.pingRes["ghost"] != nil || s.pingRes["pt"] != nil {
		t.Fatal("results for unknown / unassigned / too old tasks accepted")
	}
	// a replayed older result never replaces the current state
	s.onTaskResults("n1", []proto.TaskResult{{Kind: "svc", ID: "sv", OK: false, Err: "old", At: now - 600}})
	if r := s.svcRes["sv"]["n1"]; !r.OK || r.Fails != 0 {
		t.Fatalf("older replay replaced newer state: %+v", r)
	}
}

func TestTOTPCodeCannotBeSpentTwiceConcurrently(t *testing.T) {
	s, _ := newTestServer(t)
	sec := NewTOTPSecret()
	s.store.mu.Lock()
	s.store.D.Settings.TOTPSecret = sec
	s.store.mu.Unlock()
	code, _ := TOTPCode(sec, time.Now().Unix()/30)
	var wg sync.WaitGroup
	var okN atomic.Int32
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.checkSecondFactor(sec, 0, code) { // stale "last" from before the race
				okN.Add(1)
			}
		}()
	}
	wg.Wait()
	if okN.Load() != 1 {
		t.Fatalf("one TOTP code accepted %d times", okN.Load())
	}
	// an older step than the one just used is refused too
	prev, _ := TOTPCode(sec, time.Now().Unix()/30-1)
	if s.checkSecondFactor(sec, 0, prev) {
		t.Fatal("older time step accepted after a newer one")
	}
}
