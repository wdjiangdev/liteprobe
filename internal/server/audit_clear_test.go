package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAuditClear(t *testing.T) {
	s, ts := newTestServer(t)
	old, _ := json.Marshal(AuditEntry{Time: time.Now().Add(-40 * 24 * time.Hour).Unix(), Action: "settings"})
	os.WriteFile(s.auditPath(), append(old, '\n'), 0600)
	anon := &client{t: t, ts: ts, ua: "x"}
	if st, _ := anon.do("POST", "/api/admin/audit/clear", map[string]int{"days": 0}); st != 401 && st != 403 {
		t.Fatalf("unauthenticated clear: %d", st)
	}
	a, _, _ := login(t, ts, "Desktop", "secret-pass", "") // adds a login entry
	if st, _ := a.do("POST", "/api/admin/audit/clear", map[string]int{"days": 5}); st != 400 {
		t.Fatalf("bad days: %d", st)
	}
	_, m := a.do("POST", "/api/admin/audit/clear", map[string]int{"days": 30})
	if m["removed"] != 1.0 {
		t.Fatalf("older than 30: %v", m)
	}
	_, m = a.do("POST", "/api/admin/audit/clear", map[string]int{"days": 0})
	if m["removed"] != 2.0 { // login + the first clear entry
		t.Fatalf("clear all: %v", m)
	}
	list := s.readAudit("", "", 0, 0)
	if len(list) != 1 || list[0].Action != "audit_clear" || !strings.Contains(list[0].Detail, "（2 条）") {
		t.Fatalf("after clear: %+v", list)
	}
}
