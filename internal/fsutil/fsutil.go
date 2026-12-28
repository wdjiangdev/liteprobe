// Package fsutil provides crash-safe file writes.
package fsutil

import (
	"os"
	"path/filepath"
)

// WriteAtomic writes data to path so that after a crash or power loss the
// file holds either the old or the new content, never a truncated one:
// temp file + fsync, keep the previous version as path+".bak", rename,
// then fsync the directory.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > 0 {
		// best effort: keep last good version
		_ = os.Remove(path + ".bak")
		_ = os.Link(path, path+".bak")
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	SyncDir(filepath.Dir(path))
	return nil
}

// SyncDir fsyncs a directory so a rename inside it is durable.
func SyncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}
