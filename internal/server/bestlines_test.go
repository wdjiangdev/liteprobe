package server

import "testing"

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
	var ids []string
	for _, n := range got[0].Nodes {
		ids = append(ids, n["id"].(string))
	}
	// C (loss 9%) and E (timeout) excluded; lowest latency first, top 5
	if want := "b,d,f,g,h"; join(ids) != want {
		t.Fatalf("got %v want %s", ids, want)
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
