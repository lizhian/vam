package storage

import (
	"os"
	"path/filepath"
)

// WriteFileAtomic flushes a private file in the target directory before
// replacing the target. Callers own encoding and conflict checks.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return WriteFileAtomicInDir(path, data)
}

// WriteFileAtomicInDir never creates a missing directory. The parent of a
// project output can disappear between confirmation and the final write.
func WriteFileAtomicInDir(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".vam-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}
