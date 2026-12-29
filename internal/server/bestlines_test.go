package server

import "testing"

func ids(nodes []map[string]any) (string, string) {
	var a, o []string
	for _, n := range nodes {
		a = append(a, n["id"].(string))
		if n["over"] == true {
			o = append(o, n["id"].(string))
		}
	}
	return join(a), join(o)
}

func TestBestLines(t *testing.T) {
	order := []NetTarget{{Key: "ct", Name: "电信"}, {Key: "cu", Name: "联通"}}
	c := []dashNet{
		{"a", "A", "", "ct", "x", 80, 0}, {"b", "B", "", "ct", "x", 20, 1}, {"c", "C", "", "ct", "x", 10, 9},
		{"d", "D", "", "ct", "x", 30, 0}, {"e", "E", "", "ct", "x", -1, 0}, {"f", "F", "", "ct", "x", 40, 0},
		{"g", "G", "", "ct", "x", 50, 0}, {"h", "H", "", "ct", "x", 60, 4.9},
		{"a", "A", "", "zz", "自定义", 5, 0},
	}
	got := BestLines(c, order, 5, 5)
	if len(got) != 3 || got[0].Line != "电信" || got[1].Key != "cu" || len(got[1].Nodes) != 0 || got[2].Key != "zz" || got[2].Line != "自定义" {
		t.Fatalf("lines: %+v", got)
	}
	// enough under 5%: C (loss 9%) and E (no data) left out; lowest latency first, top 5
	if all, over := ids(got[0].Nodes); all != "b,d,f,g,h" || over != "" {
		t.Fatalf("got %s over %s", all, over)
	}
	// threshold 10%: C (10ms, 9%) now qualifies and leads
	if all, _ := ids(BestLines(c, order, 5, 10)[0].Nodes); all != "c,b,d,f,g" {
		t.Fatalf("10%%: got %s", all)
	}
}

// Fewer than k under the threshold: fill from the rest by loss, then latency
// (timeouts last), each marked over; nodes with no data stay out.
func TestBestLinesFill(t *testing.T) {
	order := []NetTarget{{Key: "cm", Name: "移动"}}
	c := []dashNet{
		{"ok1", "", "", "cm", "", 90, 2}, {"ok2", "", "", "cm", "", 40, 9.9},
		{"l30", "", "", "cm", "", 20, 30}, {"l12a", "", "", "cm", "", 70, 12}, {"l12b", "", "", "cm", "", 50, 12},
		{"to", "", "", "cm", "", -1, 100}, {"to2", "", "", "cm", "", -1, 12},
		{"nodata", "", "", "cm", "", -1, 0},
	}
	all, over := ids(BestLines(c, order, 5, 10)[0].Nodes)
	if all != "ok2,ok1,l12b,l12a,to2" || over != "l12b,l12a,to2" {
		t.Fatalf("got %s over %s", all, over)
	}
	// all over the threshold, fewer than k in total: everything with data, best loss first
	all, over = ids(BestLines(c[2:], order, 5, 1)[0].Nodes)
	if all != "l12b,l12a,to2,l30,to" || over != all {
		t.Fatalf("all over: got %s over %s", all, over)
	}
}

// The threshold is a setting: default 10, saved within (0,100], shown by the dashboard.
func TestBestLossSetting(t *testing.T) {
	var st Settings
	if st.BestLossThreshold() != 10 {
		t.Fatal("default")
	}
	st.BestMaxLoss = 3
	if st.BestLossThreshold() != 3 {
		t.Fatal("set")
	}
	s, ts := newTestServer(t)
	c, code, _ := login(t, ts, "UA", "secret-pass", "")
	if code != 200 {
		t.Fatal("login")
	}
	for _, x := range []struct{ in, want float64 }{{25, 25}, {0, 10}, {-5, 10}, {150, 10}, {7.26, 7.3}} {
		if st, m := c.do("POST", "/api/admin/settings", map[string]any{"best_max_loss": x.in}); st != 200 {
			t.Fatalf("save: %d %v", st, m)
		}
		s.store.mu.RLock()
		got := s.store.D.Settings.BestLossThreshold()
		s.store.mu.RUnlock()
		if got != x.want {
			t.Fatalf("save %v: got %v want %v", x.in, got, x.want)
		}
	}
	_, d := c.do("GET", "/api/admin/dashboard", nil)
	if d["best_max_loss"] != 7.3 {
		t.Fatalf("dashboard best_max_loss = %v", d["best_max_loss"])
	}
}

func join(a []string) string {
	s := ""
	for i, x := range a {
		if i > 0 {
			s += ","
		}
		s += x
	}
	return s
}
