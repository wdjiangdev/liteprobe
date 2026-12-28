package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreRecoversFromBackup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "data.json")
	s, err := LoadStore(p)
	if err != nil {
		t.Fatal(err)
	}
	s.D.Settings.SiteTitle = "v1"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s.D.Settings.SiteTitle = "v2"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".bak"); err != nil {
		t.Fatalf("no backup: %v", err)
	}
	// simulate power loss leaving a zero-length file
	os.WriteFile(p, nil, 0600)
	s2, err := LoadStore(p)
	if err != nil {
		t.Fatal(err)
	}
	if s2.D.Settings.SiteTitle != "v1" {
		t.Fatalf("want v1 from backup, got %q", s2.D.Settings.SiteTitle)
	}
}

func TestStoreCorruptNoBackupStartsFresh(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "data.json")
	os.WriteFile(p, []byte("{bad"), 0600)
	s, err := LoadStore(p)
	if err != nil {
		t.Fatalf("should start fresh, got %v", err)
	}
	if s.D.Settings.SiteTitle == "" {
		t.Fatal("defaults not applied")
	}
	ents, _ := os.ReadDir(dir)
	found := false
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "data.json.corrupt-") {
			found = true
		}
	}
	if !found {
		t.Fatal("corrupt file not kept aside")
	}
}
