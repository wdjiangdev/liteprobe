package fsutil

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Concurrent writers to the same path must never interleave into one temp
// file: the result is always one writer's complete content.
func TestWriteAtomicConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.json")
	const writers = 16
	contents := make([][]byte, writers)
	for i := range contents {
		contents[i] = bytes.Repeat([]byte(fmt.Sprintf("writer-%02d-", i)), 4096)
	}
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(b []byte) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := WriteAtomic(path, b, 0600); err != nil {
					t.Error(err)
					return
				}
			}
		}(contents[i])
	}
	wg.Wait()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ok := false
	for _, c := range contents {
		if bytes.Equal(got, c) {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("final content is interleaved/truncated: %d bytes", len(got))
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0600 {
		t.Fatalf("perm = %v, want 0600", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != "data.json" && e.Name() != "data.json.bak" {
			t.Fatalf("leftover temp file %s", e.Name())
		}
	}
}
