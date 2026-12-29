package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// An old data.json has no "dash" on its ping tasks: it loads as off, and a
// task saved without it stays off.
func TestPingTaskDashDefaultsOff(t *testing.T) {
	var d Data
	if err := json.Unmarshal([]byte(`{"ping_tasks":[{"id":"p1","name":"x","sources":["a"],"host":"1.1.1.1","port":80,"interval":30}]}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.PingTasks[0].Dash {
		t.Fatal("old task should load with dash off")
	}
	b, _ := json.Marshal(d.PingTasks[0])
	if strings.Contains(string(b), `"dash"`) {
		t.Fatalf("off is omitted: %s", b)
	}
}

func TestWorstLines(t *testing.T) {
	order := []NetTarget{{Key: "ct", Name: "电信"}, {Key: "p:x", Name: "自定义"}}
	c := []dashNet{
		{"a", "", "", "ct", "", 80, 0}, {"b", "", "", "ct", "", 20, 3}, {"c", "", "", "ct", "", -1, 3},
		{"d", "", "", "ct", "", -1, 0}, // no data: ignored
	}
	got := WorstLines(c, order, 5)
	if len(got) != 2 || got[1].Key != "p:x" || len(got[1].Nodes) != 0 {
		t.Fatalf("lines: %+v", got)
	}
	if all, _ := ids(got[0].Nodes); all != "c,b,a" {
		t.Fatalf("worst order: %s", all)
	}
}

// Opted-in latency tasks become extra dashboard tabs after the carriers, in
// task order; only online sources with a fresh result count; the node's
// "no carrier probes" switch keeps it out of the carrier tabs only.
func TestDashboardCustomLines(t *testing.T) {
	s, ts := newTestServer(t)
	reg := s.store.D.Groups[0].RegToken
	_, w1 := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "n1", MachineID: "m-1", Version: "0.2.14"})
	_, w2 := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "n2", MachineID: "m-2", Version: "0.2.14"})
	_, w3 := dialAgent(t, ts, proto.Hello{Token: reg, Hostname: "n3", MachineID: "m-3", Version: "0.2.14"})
	for _, id := range []string{w1.NodeID, w2.NodeID, w3.NodeID} {
		s.onReport(id, &proto.Report{CPU: 1, Nets: []proto.NetStat{{Key: "ct", Ms: 30, Avg: 30}}})
	}
	adm, _, _ := login(t, ts, "x", "secret-pass", "")
	srcs := []string{w1.NodeID, w2.NodeID, w3.NodeID}
	for _, name := range []string{"任务A", "任务B", "任务C"} {
		body := map[string]any{"name": name, "host": "example.com", "port": 80, "interval": 30, "sources": srcs}
		if name != "任务B" {
			body["dash"] = true
		}
		if st, m := adm.do("POST", "/api/admin/pingtask", body); st != 200 {
			t.Fatalf("save %s: %d %v", name, st, m)
		}
	}
	s.store.mu.RLock()
	var pa, pb, pc string
	for _, p := range s.store.D.PingTasks {
		switch p.Name {
		case "任务A":
			pa = p.ID
		case "任务B":
			pb = p.ID
		case "任务C":
			pc = p.ID
		}
	}
	s.store.mu.RUnlock()
	now := time.Now().Unix()
	s.onTaskResult(w1.NodeID, proto.TaskResult{Kind: "ping", ID: pa, OK: true, Ms: 50, Loss: 0, At: now})
	s.onTaskResult(w2.NodeID, proto.TaskResult{Kind: "ping", ID: pa, OK: true, Ms: 20, Loss: 40, At: now}) // over the 10% threshold
	s.onTaskResult(w3.NodeID, proto.TaskResult{Kind: "ping", ID: pa, OK: true, Ms: 5, Loss: 0, At: now})
	s.onTaskResult(w1.NodeID, proto.TaskResult{Kind: "ping", ID: pb, OK: true, Ms: 5, At: now})
	s.onTaskResult(w1.NodeID, proto.TaskResult{Kind: "ping", ID: pc, OK: false, Ms: -1, Loss: 100, At: now})
	// w3's result goes stale
	s.mu.Lock()
	s.pingRes[pa][w3.NodeID].RecvAt = now - 3600
	s.mu.Unlock()
	// w1 skips carrier probes: still ranked in custom tabs
	if st, _ := adm.do("POST", "/api/admin/nodes/batch", map[string]any{"ids": []string{w1.NodeID}, "op": "nonets_on"}); st != 200 {
		t.Fatal("nonets_on")
	}
	_, m := adm.do("GET", "/api/admin/dashboard", nil)
	type line struct {
		Key, Line string
		Nodes     []map[string]any
	}
	var best, worst []line
	b, _ := json.Marshal(m["best"])
	json.Unmarshal(b, &best)
	b, _ = json.Marshal(m["worst"])
	json.Unmarshal(b, &worst)
	var keys []string
	for _, l := range best {
		keys = append(keys, l.Key)
	}
	if want := "ct,cu,cm,p:" + pa + ",p:" + pc; join(keys) != want {
		t.Fatalf("best keys %s want %s", join(keys), want)
	}
	if len(worst) != len(best) {
		t.Fatalf("worst lines %d best %d", len(worst), len(best))
	}
	for _, n := range best[0].Nodes {
		if n["id"] == w1.NodeID {
			t.Fatal("no-nets node in a carrier tab")
		}
	}
	a := best[3]
	if a.Line != "任务A" || len(a.Nodes) != 2 || a.Nodes[0]["id"] != w1.NodeID || a.Nodes[1]["id"] != w2.NodeID || a.Nodes[1]["over"] != true {
		t.Fatalf("task A: %+v", a)
	}
	if a.Nodes[0]["avg"].(float64) != 50 {
		t.Fatalf("avg falls back to the last probe: %v", a.Nodes[0]["avg"])
	}
	if c := best[4]; len(c.Nodes) != 1 || c.Nodes[0]["avg"].(float64) != -1 || c.Nodes[0]["over"] != true {
		t.Fatalf("task C: %+v", c)
	}
	if wa := worst[3]; len(wa.Nodes) != 2 || wa.Nodes[0]["id"] != w2.NodeID {
		t.Fatalf("worst task A: %+v", wa)
	}
	// the switch round-trips through save and can be turned off again
	s.store.mu.RLock()
	var on int
	for _, p := range s.store.D.PingTasks {
		if p.Dash {
			on++
		}
	}
	s.store.mu.RUnlock()
	if on != 2 {
		t.Fatalf("dash on = %d", on)
	}
	adm.do("POST", "/api/admin/pingtask", map[string]any{"id": pa, "name": "任务A", "host": "example.com", "port": 80, "interval": 30, "sources": srcs})
	_, m = adm.do("GET", "/api/admin/dashboard", nil)
	b, _ = json.Marshal(m["best"])
	best = nil
	json.Unmarshal(b, &best)
	if len(best) != 4 || best[3].Key != "p:"+pc {
		t.Fatalf("after turning A off: %d lines", len(best))
	}
}

func TestDashTaskWindow(t *testing.T) {
	for _, x := range []struct {
		iv   int
		want time.Duration
	}{{3, 10 * time.Minute}, {30, 50 * time.Minute}, {120, time.Hour}} {
		if g := dashTaskWindow(x.iv); g != x.want {
			t.Fatalf("%d: %v", x.iv, g)
		}
	}
}
