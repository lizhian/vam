package storage_test

import (
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/storage"
)

func TestRelativeTo(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	for path, want := range map[string]string{
		root:                                 ".",
		filepath.Join(root, "a", "b"):        filepath.Join("a", "b"),
		filepath.Join(root, "..ok"):          "..ok",
		root + "-sibling":                    "",
		filepath.Dir(root):                   "",
		filepath.Join(root, "..", "outside"): "",
		"relative":                           "",
	} {
		if got := storage.RelativeTo(root, path); got != want {
			t.Errorf("RelativeTo(%q, %q) = %q, want %q", root, path, got, want)
		}
	}
}
