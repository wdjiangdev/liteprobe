// Package fsutil provides crash-safe file writes.
package fsutil

import (
	"os"
	"path/filepath"
)

// WriteAtomic writes data to path so that after a crash or power loss the
// file holds either the old or the new content, never a truncated one:
// unique temp file + fsync, keep the previous version as path+".bak",
// rename, then fsync the directory. The temp name is unique per call so
// concurrent writers to the same path cannot interleave into one temp
// file; callers that need last-writer-wins ordering must still serialize
// (see Store.Save).
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, data, perm, false)
}

// WriteAtomicPreserveBak is WriteAtomic but never touches path+".bak":
// used for the first save after recovering from .bak, so the known-good
// backup is not overwritten by rotating the corrupt file over it.
func WriteAtomicPreserveBak(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, data, perm, true)
}

func writeAtomic(path string, data []byte, perm os.FileMode, preserveBak bool) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(perm); err != nil {
		return fail(err)
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if fi, err := os.Stat(path); !preserveBak && err == nil && fi.Size() > 0 {
		// best effort: keep last good version
		_ = os.Remove(path + ".bak")
		_ = os.Link(path, path+".bak")
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	SyncDir(dir)
	return nil
}

// SyncDir fsyncs a directory so a rename inside it is durable.
func SyncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}
