package agent

import (
	"strings"
	"testing"
)

func TestWsURL(t *testing.T) {
	ok := map[string]string{
		"https://p.example":           "wss://p.example/ws/agent",
		"https://p.example/":          "wss://p.example/ws/agent",
		"http://p.example:8090":       "ws://p.example:8090/ws/agent",
		"wss://p.example/probe":       "wss://p.example/probe/ws/agent",
		"ws://127.0.0.1:8090":         "ws://127.0.0.1:8090/ws/agent",
		"HTTPS://p.example/sub/":      "wss://p.example/sub/ws/agent",
		"http://[2001:db8::1]:8090/x": "ws://[2001:db8::1]:8090/x/ws/agent",
	}
	for in, want := range ok {
		got, err := wsURL(in)
		if err != nil || got != want {
			t.Errorf("wsURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := map[string]string{
		"ftp://p.example":           "http://",
		"p.example":                 "http://",
		"p.example:8090":            "http://",
		"https://p.example/?a=1":    "?",
		"https://p.example/x?":      "?",
		"https://p.example/#frag":   "#",
		"https://p.example?token=x": "?",
		"https://":                  "主机",
	}
	for in, hint := range bad {
		got, err := wsURL(in)
		if err == nil {
			t.Errorf("wsURL(%q) = %q, want error", in, got)
			continue
		}
		if !strings.Contains(err.Error(), hint) {
			t.Errorf("wsURL(%q) error %q lacks hint %q", in, err, hint)
		}
	}
}
