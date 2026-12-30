package storage_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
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

func TestSkillFileFollowsOnlyUsableInternalLinks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "skill")
	writeFile(t, filepath.Join(dir, "note.md"), "own")
	alias := filepath.Join(base, "alias")
	makeSymlink(t, dir, alias)
	makeSymlink(t, "../note.md", filepath.Join(dir, "docs", "note"))
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	makeSymlink(t, real, filepath.Join(dir, "physical"))
	makeSymlink(t, alias, filepath.Join(dir, "configured"))
	makeSymlink(t, filepath.Join(real, "docs"), filepath.Join(dir, "section"))
	makeSymlink(t, filepath.Join(alias, "section", "note"), filepath.Join(dir, "alias.md"))
	makeSymlink(t, dir, filepath.Join(base, "backup"))
	makeSymlink(t, "../backup/note.md", filepath.Join(dir, "borrowed.md"))
	makeSymlink(t, "cycle.md", filepath.Join(dir, "cycle.md"))
	makeSymlink(t, "note.md/", filepath.Join(dir, "broken.md"))

	for _, name := range []string{"alias.md", "section/note", "docs/note", "configured/note.md", "physical/note.md"} {
		f, err := storage.OpenLibraryFile(alias, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := io.ReadAll(f)
		f.Close()
		if string(b) != "own" || err != nil {
			t.Errorf("%s read %q %v", name, b, err)
		}
	}
	for _, name := range []string{"borrowed.md", "cycle.md", "broken.md", "../../other"} {
		f, err := storage.OpenLibraryFile(alias, name)
		if f != nil {
			f.Close()
		}
		if !errors.Is(err, domain.ErrNoDocument) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if err := storage.CheckSkillDocument(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing entry: %v", err)
	}
	makeSymlink(t, "missing.md", filepath.Join(dir, domain.SkillFile))
	if err := storage.CheckSkillDocument(dir); errors.Is(err, os.ErrNotExist) || !errors.Is(err, domain.ErrNoDocument) {
		t.Errorf("broken entry treated as absent: %v", err)
	}
}
