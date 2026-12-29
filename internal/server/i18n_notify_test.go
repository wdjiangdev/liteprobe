package server

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

var hanRe = regexp.MustCompile(`\p{Han}`)

func TestNotifyLangEnglish(t *testing.T) {
	s := testRules()
	s.Lang = "en"
	in := RuleInput{ID: "a", Name: "hk", Online: true, EverSeen: true, CPU: 95, Mem: 10, Disk: 10,
		Nets: []NetRule{{Key: "ct", Name: "CT", Avg: 50, Loss: 40}}, TrafficUsed: 85, TrafficQuota: 100, DaysLeft: 3}
	a := NewAlerter()
	evs := a.Evaluate(NodeChecks(s, in), time.Hour, time.Unix(1_700_000_000, 0))
	evs = append(evs, a.Evaluate(NodeChecks(s, in), time.Hour, time.Unix(1_700_000_000+3600, 0))...)
	if len(evs) == 0 {
		t.Fatal("no events")
	}
	for _, e := range evs {
		if e.Lang != "en" || hanRe.MatchString(e.Title+e.Message) {
			t.Errorf("not English: %+v", e)
		}
		body := RenderTemplate(bodyTplFor(e.Lang, DefaultBodyTpl), e, "site", time.UTC)
		if hanRe.MatchString(body) || !strings.Contains(body, "Time: ") {
			t.Errorf("body not English: %q", body)
		}
	}
	// zh stays the default
	s.Lang = ""
	for _, c := range NodeChecks(s, in) {
		if c.Lang != "zh" || (c.FireMsg != "" && !hanRe.MatchString(c.FireMsg)) {
			t.Errorf("zh default broken: %+v", c)
		}
	}
	if bodyTplFor("en", "custom {{message}}") != "custom {{message}}" {
		t.Error("custom template must be kept")
	}
}

func TestErrCode(t *testing.T) {
	if c, d := errCode("备份文件损坏：unexpected EOF"); c != "backup_corrupt" || d != "unexpected EOF" {
		t.Fatal(c, d)
	}
	if c, _ := errCode("密码错误"); c != "wrong_password" {
		t.Fatal(c)
	}
}
