package storage_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lizhian/vam/internal/storage"
)

func TestAtomicWriteReplacesOnlyTheTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "snapshot")
	for _, body := range []string{"first\n", "", "second"} {
		if err := storage.WriteFileAtomic(path, []byte(body)); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != body {
			t.Fatalf("got %q, %v, want %q", data, err, body)
		}
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{filepath.Dir(path), path} {
			info, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Errorf("private data accessible to others: %s %v", name, info.Mode())
			}
		}
	}
}

func TestAtomicWriteCleansUpAfterFailedRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "occupied")
	marker := filepath.Join(path, "keep")
	writeFile(t, marker, "mine")
	if err := storage.WriteFileAtomic(path, []byte("new")); err == nil {
		t.Fatal("replaced an occupied directory")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "mine" {
		t.Fatalf("original changed: %q, %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("staging file left behind: %v, %v", entries, err)
	}
}
