package storage_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/storage"
)

func TestOwnedLinkMustActuallyReachTheSkill(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "library")
	target := filepath.Join(root, "source", "review")
	writeFile(t, filepath.Join(target, "SKILL.md"), "review")
	project := filepath.Join(base, "project")
	dir := filepath.Join(project, ".agents", "skills")
	// Lexical cleaning drops "missing/..", but the OS cannot traverse it.
	link := filepath.Join(dir, "vam@source@review")
	makeSymlink(t, root+filepath.FromSlash("/missing/../source/review"), link)
	links := storage.ProjectLinks(root, project)
	if links.Enabled("source", "review") {
		t.Fatal("an unreadable link counted as enabled")
	}
	if err := links.Set("source", "review", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("owned broken link not removed: %v", err)
	}
}

func TestRetryRepairsAnOwnedBrokenLinkOnly(t *testing.T) {
	for _, kind := range []string{"broken", "redirected", "missing external destination", "missing document"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "library")
			target := filepath.Join(root, "source", "review")
			project := filepath.Join(base, "project")
			link := filepath.Join(project, ".agents", "skills", "vam@source@review")
			writeFile(t, filepath.Join(target, "SKILL.md"), "review")
			expected := root + filepath.FromSlash("/missing/../source/review")
			switch kind {
			case "redirected", "missing external destination":
				// Lexically identical, but the OS reaches a different tree.
				other := filepath.Join(base, "other")
				if kind == "redirected" {
					writeFile(t, filepath.Join(other, "source", "review", "SKILL.md"), "other")
				} else if err := os.MkdirAll(filepath.Join(other, "source"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(other, "sub"), 0700); err != nil {
					t.Fatal(err)
				}
				makeSymlink(t, filepath.Join(other, "sub"), filepath.Join(root, "missing"))
			case "missing document":
				if err := os.Remove(filepath.Join(target, "SKILL.md")); err != nil {
					t.Fatal(err)
				}
				expected = target
			}
			makeSymlink(t, expected, link)
			links := storage.ProjectLinks(root, project)
			if links.Enabled("source", "review") {
				t.Fatal("unexpectedly enabled")
			}
			if kind == "redirected" || kind == "missing external destination" {
				if err := links.RemoveIfOwned("source", "review"); err != nil {
					t.Error(err)
				}
				if err := links.Set("source", "review", false); err == nil {
					t.Error("accepted a redirected link while disabling")
				}
			}
			err := links.Set("source", "review", true)
			if kind == "broken" {
				if err != nil || !links.Enabled("source", "review") {
					t.Fatalf("retry left an owned link broken: %v", err)
				}
			} else {
				if err == nil {
					t.Error("retry silently accepted an unusable target")
				}
				if got, err := os.Readlink(link); err != nil || got != expected {
					t.Errorf("changed link to %q: %v", got, err)
				}
			}
		})
	}
}

func TestMissingPathOutsideLibraryIsNeverRepairable(t *testing.T) {
	for _, route := range []string{"bridge/./../", "bridge/gone/../../"} {
		t.Run(route, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "skills")
			dir := filepath.Join(base, "enabled")
			writeFile(t, filepath.Join(root, "source", "review", "SKILL.md"), "skill")
			external := filepath.Join(base, "other", "via")
			if route == "bridge/gone/../../" {
				if err := os.MkdirAll(external, 0700); err != nil {
					t.Fatal(err)
				}
			}
			makeSymlink(t, external, filepath.Join(root, "bridge"))
			raw := root + filepath.FromSlash("/"+route+"source/review")
			link := filepath.Join(dir, "vam@source@review")
			makeSymlink(t, raw, link)
			links := storage.GlobalLinks(root, dir)
			if err := links.Set("source", "review", true); err == nil {
				t.Error("replaced a foreign broken link")
			}
			if err := links.RemoveIfOwned("source", "review"); err != nil {
				t.Error(err)
			}
			if got, err := os.Readlink(link); err != nil || got != raw {
				t.Errorf("foreign link changed: %q %v", got, err)
			}
		})
	}
}

func TestRewriteRootRequiresTheExactSkillTarget(t *testing.T) {
	base := t.TempDir()
	old := filepath.Join(base, "old")
	root := filepath.Join(base, "new")
	for _, sep := range []string{"@", "___", "_@_"} {
		t.Run(sep, func(t *testing.T) {
			project := t.TempDir()
			dir := filepath.Join(project, ".agents", "skills")
			source := "owner" + sep + "repo"
			prefix := "vam" + sep + source + sep
			// An owned dangling link must migrate, even while its source is offline.
			owned := filepath.Join(dir, prefix+"absent")
			makeSymlink(t, filepath.Join(old, source, "absent"), owned)
			foreign := map[string]string{
				prefix + "wrong-source": filepath.Join(old, "other", "wrong-source"),
				prefix + "wrong-skill":  filepath.Join(old, source, "another"),
				prefix + "nested":       filepath.Join(old, source, "nested", "child"),
				prefix + "root":         old,
			}
			for name, target := range foreign {
				makeSymlink(t, target, filepath.Join(dir, name))
			}
			links := storage.ProjectLinks(root, project)
			if err := links.RewriteRoot(old); err != nil {
				t.Fatal(err)
			}
			if got, err := os.Readlink(owned); err != nil || got != filepath.Join(root, source, "absent") {
				t.Errorf("owned dangling link = %q, %v", got, err)
			}
			for name, want := range foreign {
				if got, err := os.Readlink(filepath.Join(dir, name)); err != nil || got != want {
					t.Errorf("changed unowned %s: %q, %v", name, got, err)
				}
			}
		})
	}
}
