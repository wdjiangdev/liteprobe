package main

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/wdjiangdev/liteprobe/internal/server"
)

// TestI18nKeys checks that every UI string used by the web pages has an English
// translation, that semantic keys exist in both dictionaries and that every API
// error code the server can send is translated.
var (
	reCall  = regexp.MustCompile(`\$t\('((?:[^'\\]|\\.)*)'`)
	reHan   = regexp.MustCompile(`[\p{Han}]`)
	reText  = regexp.MustCompile(`>([^<>]*)<`)
	reAttr  = regexp.MustCompile(`\s(?:title|placeholder|aria-label|alt)="([^"]*)"`)
	rePair  = regexp.MustCompile(`(?m)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')\s*:\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')`)
	rePlace = regexp.MustCompile(`\{\w+\}`)
)

func unq(s string) string {
	if strings.HasPrefix(s, "'") {
		s = `"` + strings.ReplaceAll(strings.ReplaceAll(s[1:len(s)-1], `\'`, `'`), `"`, `\"`) + `"`
	}
	u, err := strconv.Unquote(s)
	if err != nil {
		return s
	}
	return u
}

func dicts(t *testing.T) (zh, en map[string]string) {
	b, err := os.ReadFile("web/i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	iz, ie := strings.Index(src, "\n  zh: {"), strings.Index(src, "\n  en: {")
	end := strings.Index(src, "\n};")
	if iz < 0 || ie < iz || end < ie {
		t.Fatal("cannot find the zh/en dictionaries in web/i18n.js")
	}
	parse := func(s string) map[string]string {
		m := map[string]string{}
		for _, p := range rePair.FindAllStringSubmatch(s, -1) {
			m[unq(p[1])] = unq(p[2])
		}
		return m
	}
	return parse(src[iz:ie]), parse(src[ie:end])
}

func usedKeys(t *testing.T) map[string]string {
	keys := map[string]string{}
	js, _ := filepath.Glob("web/*.js")
	for _, f := range js {
		b, _ := os.ReadFile(f)
		for _, m := range reCall.FindAllStringSubmatch(string(b), -1) {
			keys[unq("'"+m[1]+"'")] = f
		}
	}
	pages, _ := filepath.Glob("web/*.html")
	for _, f := range pages {
		b, _ := os.ReadFile(f)
		s := regexp.MustCompile(`(?s)<script.*?</script>`).ReplaceAllString(string(b), "")
		for _, m := range append(reText.FindAllStringSubmatch(s, -1), reAttr.FindAllStringSubmatch(s, -1)...) {
			if k := strings.TrimSpace(html.UnescapeString(m[1])); reHan.MatchString(k) {
				keys[k] = f
			}
		}
	}
	return keys
}

func TestI18nKeys(t *testing.T) {
	zh, en := dicts(t)
	keys := usedKeys(t)
	if len(keys) < 300 {
		t.Fatalf("only %d keys found; the scanner is broken", len(keys))
	}
	for k, f := range keys {
		v, ok := en[k]
		if !ok {
			t.Errorf("%s: key %q has no English translation", f, k)
			continue
		}
		if reHan.MatchString(v) && !strings.HasPrefix(k, "lang.") { // the switch button names the other language
			t.Errorf("English text for %q still contains Chinese: %q", k, v)
		}
		if strings.ContainsAny(v, `"<>`) {
			t.Errorf("English text for %q must not contain \" < >: %q", k, v)
		}
		if a, b := rePlace.FindAllString(k, -1), rePlace.FindAllString(v, -1); strings.Join(sorted(a), ",") != strings.Join(sorted(b), ",") {
			t.Errorf("placeholders differ for %q: %v vs %v", k, a, b)
		}
		// Chinese-text keys are their own zh value; semantic keys need a zh entry
		if !reHan.MatchString(k) {
			if _, ok := zh[k]; !ok {
				t.Errorf("semantic key %q missing from zh", k)
			}
		}
	}
	for k := range en {
		if !reHan.MatchString(k) {
			if _, ok := zh[k]; !ok {
				t.Errorf("semantic key %q is in en but not in zh", k)
			}
		}
	}
	for _, c := range server.ErrCodeList() {
		for name, d := range map[string]map[string]string{"zh": zh, "en": en} {
			if _, ok := d["err."+c]; !ok {
				t.Errorf("API error code %q missing from the %s dictionary", c, name)
			}
		}
	}
}

func sorted(a []string) []string {
	out := append([]string(nil), a...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
