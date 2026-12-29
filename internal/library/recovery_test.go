package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
)

func TestRecoveryOfInterruptedSourceReplacement(t *testing.T) {
	for _, phase := range []string{"before-backup", "before-publish", "after-publish", "conflict"} {
		t.Run(phase, func(t *testing.T) {
			l := newLibrary(t, twoSkills())
			if err := l.Install(t.Context(), "a/b", nil); err != nil {
				t.Fatal(err)
			}
			if err := l.SetEnabled("a@b", "tdd", true); err != nil {
				t.Fatal(err)
			}
			if err := l.SetExpired("a@b", "code-review", true); err != nil {
				t.Fatal(err)
			}
			cfg := l.config
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			work := filepath.Join(cfg.Root, ".vam-swap-123")
			next := filepath.Join(work, ".next")
			if err := os.MkdirAll(filepath.Join(next, "tdd"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(next, "tdd", "SKILL.md"), []byte("new"), 0o600); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(filepath.Join(work, ".address"), []byte("a/b"), 0o600); err != nil {
				t.Fatal(err)
			}
			current := filepath.Join(cfg.Root, "a@b")
			previous := filepath.Join(work, "a@b")
			if phase != "before-backup" {
				if err := os.Rename(current, previous); err != nil {
					t.Fatal(err)
				}
			}
			switch phase {
			case "after-publish":
				if err := os.Rename(next, current); err != nil {
					t.Fatal(err)
				}
			case "conflict":
				if err := os.WriteFile(current, []byte("mine"), 0o600); err != nil {
					t.Fatal(err)
				}
				if other, err := New(cfg); err == nil {
					other.Close()
					t.Fatal("ignored recovery conflict")
				}
				if got, err := os.ReadFile(current); err != nil || string(got) != "mine" {
					t.Fatal("overwrote the conflict")
				}
				if _, err := os.Stat(filepath.Join(previous, "tdd", "SKILL.md")); err != nil {
					t.Fatal("lost backup", err)
				}
				if err := os.Remove(current); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				reopened, err := New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				catalog := reopened.Catalog()
				if err := reopened.Close(); err != nil {
					t.Fatal(err)
				}
				if catalog.Err != nil || len(catalog.Sources) != 1 {
					t.Fatalf("lost source: %+v", catalog)
				}
				skills := catalog.Sources[0].Skills
				if !skills[len(skills)-1].Enabled {
					t.Fatal("lost enabled link")
				}
				want := "# tdd"
				if phase == "after-publish" {
					want = "new"
				} else if !skills[0].Expired {
					t.Fatal("lost expiration mark")
				}
				if got, err := os.ReadFile(filepath.Join(current, "tdd", "SKILL.md")); err != nil || string(got) != want {
					t.Fatalf("skill=%q, %v, want %q", got, err, want)
				}
				if _, err := os.Lstat(work); !os.IsNotExist(err) {
					t.Fatalf("unfinished transaction: %v", err)
				}
			}
		})
	}
}

func TestUnidentifiedPreviousSourceSurvivesStartup(t *testing.T) {
	l := newLibrary(t, twoSkills())
	cfg := l.config
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(cfg.Root, ".previous-123", "mine")
	if err := os.MkdirAll(previous, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(previous, "SKILL.md")
	if err := os.WriteFile(file, []byte("only copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, err := os.ReadFile(file); err != nil || string(got) != "only copy" {
		t.Fatalf("lost previous version: %q, %v", got, err)
	}
	if got := reopened.Catalog(); len(got.Sources) != 0 || got.Err == nil {
		t.Fatalf("unidentified backup became an installed source: %+v", got)
	}
}

func TestUpdateDoesNotReplaceDirectoryChangedDuringFetch(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(l.config.Root, "a@b")
	marker := filepath.Join(current, "local")
	result := l.UpdateSource(t.Context(), "a@b", func(progress domain.UpdateProgress) {
		if progress.Stage != domain.ProgressMigrating {
			return
		}
		if err := os.Rename(current, filepath.Join(l.config.Root, "moved")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(current, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(marker, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	if result.Err == nil {
		t.Error("unexpected success")
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "mine" {
		t.Fatalf("replaced unrelated directory: %q, %v", got, err)
	}
}

func TestBatchUpdateKeepsIdentityFromBeforeTheFirstDownload(t *testing.T) {
	l := newLibrary(t, twoSkills())
	for _, name := range []string{"a/b", "c/d"} {
		if err := l.Install(t.Context(), name, nil); err != nil {
			t.Fatal(err)
		}
	}
	current := filepath.Join(l.config.Root, "c@d")
	marker := filepath.Join(current, "mine")
	results := l.UpdateAll(t.Context(), func(p domain.UpdateProgress) {
		if p.Source != "a/b" || p.Stage != domain.ProgressPreparing {
			return
		}
		if err := os.Rename(current, filepath.Join(l.config.Root, "original")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(current, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(marker, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	if len(results) != 2 || results[0].Err != nil || results[1].Err == nil {
		t.Errorf("batch ignored directory replacement: %+v", results)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "mine" {
		t.Fatalf("deleted external content: %q, %v", got, err)
	}
}

func TestRestartFinishesPruningAfterPublication(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetEnabled("a@b", "", true); err != nil {
		t.Fatal(err)
	}
	cfg := l.config
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(cfg.Root, ".vam-swap-123")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".address"), []byte("a/b"), 0o600); err != nil {
		t.Fatal(err)
	}

	current := filepath.Join(cfg.Root, "a@b")
	if err := os.Rename(current, filepath.Join(work, "a@b")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(current, "tdd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "tdd", "SKILL.md"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := os.Lstat(filepath.Join(cfg.EnabledDir, "vam@a@b@code-review")); !os.IsNotExist(err) {
		t.Errorf("stale link after interrupted publication: %v", err)
	}
	if err := reopened.UpdateSource(t.Context(), "a@b", nil).Err; err != nil {
		t.Fatal(err)
	}
	if got := reopened.Catalog().Sources[0].Skills; got[0].Enabled || !got[1].Enabled {
		t.Fatalf("returning skill inherited a stale link: %+v", got)
	}
}

func TestRecoveryPreservesUnverifiedBackups(t *testing.T) {
	for _, tc := range []struct{ name, source, address string }{
		{"unrecognized", "local", ""},
		{"wrong source", "a@b", "some/other"},
		{"empty destination", "a@b", "a/b"},
		{"document is a directory", "a@b", "a/b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := Config{Root: filepath.Join(dir, "skills"), Tmp: filepath.Join(dir, "tmp"), DBPath: filepath.Join(dir, "index.db"), Installer: twoSkills()}
			work := filepath.Join(cfg.Root, ".vam-swap-123")
			backup := filepath.Join(work, tc.source, "skill")
			for _, path := range []string{backup, filepath.Join(cfg.Root, tc.source)} {
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "document is a directory" {
				if err := os.MkdirAll(filepath.Join(cfg.Root, tc.source, "bad", "SKILL.md"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.address != "" {
				if err := os.WriteFile(filepath.Join(work, ".address"), []byte(tc.address), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			marker := filepath.Join(backup, "SKILL.md")
			if err := os.WriteFile(marker, []byte("only copy"), 0o600); err != nil {
				t.Fatal(err)
			}
			if l, err := New(cfg); err == nil {
				l.Close()
				t.Error("recovery accepted unverified contents")
			}
			if got, err := os.ReadFile(marker); err != nil || string(got) != "only copy" {
				t.Fatalf("lost backup: %q, %v", got, err)
			}
		})
	}
}

func TestRejectDirectoryInPlaceOfSkillBeforePublication(t *testing.T) {
	bad := fakeInstaller{skills: []fakeSkill{{Name: "bad", Files: map[string]string{"SKILL.md/not-a-document": "contents"}}}}
	l := newLibrary(t, bad)
	if err := l.Install(t.Context(), "a/b", nil); err == nil {
		t.Error("accepted a directory as a document")
	}
	if _, err := os.Stat(filepath.Join(l.config.Root, "a@b")); !os.IsNotExist(err) {
		t.Errorf("published invalid source: %v", err)
	}
	l = newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	l.config.Installer = bad
	if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err == nil {
		t.Error("updated a source with a directory as its document")
	}
	if body, err := os.ReadFile(filepath.Join(l.config.Root, "a@b", "tdd", "SKILL.md")); err != nil || string(body) != "# tdd" {
		t.Fatalf("lost the previous version: %q %v", body, err)
	}
}
