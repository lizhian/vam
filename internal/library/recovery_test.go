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

func TestUnrelatedEmptyDirectoryDoesNotBlockInstallation(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(l.config.Root, ".previous-notes")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	l, err := New(l.config)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if got := l.Catalog(); got.Err != nil {
		t.Error(got.Err)
	}
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("removed unrecognized directory", err)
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
	results := batchResults(t, l.UpdateAll(t.Context(), func(p domain.UpdateProgress) {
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
	}))
	if len(results) != 2 || results[0].Err != nil || results[1].Err == nil {
		t.Errorf("batch ignored directory replacement: %+v", results)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "mine" {
		t.Fatalf("deleted external content: %q, %v", got, err)
	}
}

// An existing skill may use an absolute link to a file in its own directory.
// Moving the old source into a backup changes what that link resolves to.
func makeAbsoluteEntry(t *testing.T, dir string) {
	t.Helper()
	entry := filepath.Join(dir, domain.SkillFile)
	target := filepath.Join(dir, "notes.md")
	if err := os.Rename(entry, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, entry); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateReplacesAbsoluteEntryWithoutReadingMovedDocuments(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	makeAbsoluteEntry(t, filepath.Join(l.config.Root, "a@b", "tdd"))
	if err := l.SetEnabled("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	if doc, err := l.Document("a@b", "tdd", domain.SkillFile); err != nil || doc.Body == "" {
		t.Fatalf("valid entry: %+v, %v", doc, err)
	}
	if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err != nil {
		t.Error(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(l.config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	catalog := reopened.Catalog()
	if catalog.Err != nil || len(catalog.Sources) != 1 || len(catalog.Sources[0].Skills) != 2 || !catalog.Sources[0].Skills[1].Enabled {
		t.Fatalf("lost published state: %+v", catalog)
	}
}

func TestRestartFinishesPruningAfterPublication(t *testing.T) {
	cfg, _, _ := interruptedPublication(t, "a/b")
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

func TestOfflineEnabledDirectoryPreservesCleanupEvidence(t *testing.T) {
	for _, kind := range []string{"directory", "parent"} {
		t.Run(kind, func(t *testing.T) {
			cfg, _, previous := interruptedPublication(t, "a/b")
			restore := offlineEnabledDir(t, &cfg, kind)
			l, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if catalog := l.Catalog(); catalog.Err == nil || len(catalog.Sources) != 1 {
				t.Errorf("offline link target was treated as empty: %+v", catalog)
			}
			if _, err := os.Stat(previous); err != nil {
				t.Error("lost cleanup evidence", err)
			}
			restore()
			if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err != nil {
				t.Fatal(err)
			}
			catalog := l.Catalog()
			if catalog.Err != nil || len(catalog.Sources) != 1 || len(catalog.Sources[0].Skills) != 2 || catalog.Sources[0].Skills[0].Enabled || !catalog.Sources[0].Skills[1].Enabled {
				t.Fatalf("returning skill inherited a stale link: %+v", catalog)
			}
		})
	}
}

// The configured directory or one of its parents redirects to a volume
// which is temporarily offline. Neither case is an empty set of links.
func offlineEnabledDir(t *testing.T, cfg *Config, kind string) func() {
	t.Helper()
	base := filepath.Dir(cfg.EnabledDir)
	volume := filepath.Join(base, "volume")
	alias := filepath.Join(base, "alias")
	dest := volume
	if kind == "parent" {
		if err := os.Mkdir(volume, 0700); err != nil {
			t.Fatal(err)
		}
		dest = filepath.Join(volume, "skills")
	}
	if err := os.Rename(cfg.EnabledDir, dest); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(volume, alias); err != nil {
		t.Fatal(err)
	}
	cfg.EnabledDir = alias
	if kind == "parent" {
		cfg.EnabledDir = filepath.Join(alias, "skills")
	}
	if err := os.Rename(volume, volume+".saved"); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Rename(volume+".saved", volume); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoveryPreservesUnverifiedBackups(t *testing.T) {
	for _, tc := range []struct{ name, source, address string }{
		{"unrecognized", "local", ""},
		{"wrong source", "a@b", "some/other"},
		{"empty destination", "a@b", "a/b"},
		{"document is a directory", "a@b", "a/b"},
		{"different spelling", "a@b", "a/b"},
		{"document depends on backup", "a@b", "a/b"},
		{"document passes through backup", "a@b", "a/b"},
		{"document directory passes through backup", "a@b", "a/b"},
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
			if tc.name == "different spelling" {
				alias := filepath.Join(cfg.Root, "A@B")
				if err := os.Rename(filepath.Join(cfg.Root, tc.source), alias); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(alias, "new"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(alias, "new", "SKILL.md"), []byte("unrelated"), 0600); err != nil {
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
			switch tc.name {
			case "document depends on backup", "document passes through backup", "document directory passes through backup":
				dir := filepath.Join(cfg.Root, tc.source, "skill")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				notes := filepath.Join(dir, "notes.md")
				if err := os.WriteFile(notes, []byte("new"), 0600); err != nil {
					t.Fatal(err)
				}
				via := marker
				switch tc.name {
				case "document passes through backup":
					via = filepath.Join(backup, "via")
					if err := os.Symlink(notes, via); err != nil {
						t.Fatal(err)
					}
				case "document directory passes through backup":
					via = filepath.Join(backup, "via")
					if err := os.Symlink(dir, via); err != nil {
						t.Fatal(err)
					}
					via = filepath.Join(via, "notes.md")
				}
				if err := os.Symlink(via, filepath.Join(dir, domain.SkillFile)); err != nil {
					t.Fatal(err)
				}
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

// A loop works even under privileged test users, unlike chmod(000).
func interruptLinkCleanup(t *testing.T, dir string) func() {
	t.Helper()
	if err := os.Rename(dir, dir+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, dir); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir+".saved", dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFailedLinkCleanupPrecedesAnotherMutation(t *testing.T) {
	for _, op := range []string{"remove", "update", "batch"} {
		t.Run(op, func(t *testing.T) {
			l := newLibrary(t, twoSkills())
			if err := l.Install(t.Context(), "a/b", nil); err != nil {
				t.Fatal(err)
			}
			if err := l.SetEnabled("a@b", "code-review", true); err != nil {
				t.Fatal(err)
			}
			restore := interruptLinkCleanup(t, l.config.EnabledDir)
			l.config.Installer = fakeInstaller{skills: twoSkills().skills[:1]}
			if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err == nil {
				t.Error("hid inaccessible link")
			}
			backups, err := filepath.Glob(filepath.Join(l.config.Root, ".vam-swap-*", "a@b", "code-review", "SKILL.md"))
			if err != nil || len(backups) != 1 {
				t.Errorf("lost recovery record: %v %v", backups, err)
			}
			l.config.Installer = twoSkills()
			if err := l.Remove("a@b"); err == nil {
				t.Fatal("deleted current source with outstanding cleanup")
			}
			if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err == nil {
				t.Fatal("replaced current source with outstanding cleanup")
			}
			restore()
			switch op {
			case "remove":
				if err := l.Remove("a@b"); err != nil {
					t.Fatal(err)
				}
			case "update":
				if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err != nil {
					t.Fatal(err)
				}
			case "batch":
				if got := batchResults(t, l.UpdateAll(t.Context(), nil)); len(got) != 1 || got[0].Err != nil {
					t.Fatalf("retry: %+v", got)
				}
			}
			if _, err := os.Lstat(filepath.Join(l.config.EnabledDir, "vam@a@b@code-review")); !os.IsNotExist(err) {
				t.Error("stale enabled link survived retry", err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := New(l.config)
			if err != nil {
				t.Fatal("startup failed", err)
			}
			defer reopened.Close()
			catalog := reopened.Catalog()
			if catalog.Err != nil {
				t.Fatal(catalog.Err)
			}
			if op == "remove" {
				if len(catalog.Sources) != 0 {
					t.Fatal("removed source came back")
				}
			} else if len(catalog.Sources) != 1 || len(catalog.Sources[0].Skills) != 2 || catalog.Sources[0].Skills[0].Enabled {
				t.Fatalf("returning skill inherited stale state: %+v", catalog)
			}
		})
	}
}

func TestBatchRetriesPendingSourceWithoutBlockingHealthyUpdates(t *testing.T) {
	l := newLibrary(t, twoSkills())
	for _, repo := range []string{"a/b", "c/d"} {
		if err := l.Install(t.Context(), repo, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.SetEnabled("a@b", "code-review", true); err != nil {
		t.Fatal(err)
	}
	restore := interruptLinkCleanup(t, l.config.EnabledDir)
	l.config.Installer = fakeInstaller{skills: twoSkills().skills[:1]}
	if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err == nil {
		t.Fatal("expected unfinished cleanup")
	}
	l.config.Installer = twoSkills()
	checkBlocked := func(l *Library) {
		t.Helper()
		if catalog := l.Catalog(); catalog.Err == nil || len(catalog.Sources) != 2 || len(catalog.Sources[0].Skills) != 1 {
			t.Fatalf("incomplete catalog lost its warning or readable sources: %+v", catalog)
		}
		if err := l.Remove("a@b"); err == nil {
			t.Fatal("removed pending source")
		}
		got := batchResults(t, l.UpdateAll(t.Context(), nil))
		if len(got) != 2 || got[0].Source != "a/b" || got[0].Err == nil || got[1].Source != "c/d" || got[1].Err != nil {
			t.Errorf("expected one blocked and one successful update: %+v", got)
		}
		if _, err := os.Stat(filepath.Join(l.config.Root, "a@b", "code-review")); !os.IsNotExist(err) {
			t.Error("pending source was replaced")
		}
	}
	checkBlocked(l)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err := New(l.config)
	if err != nil {
		t.Fatal("pending cleanup made the whole library unavailable", err)
	}
	defer l.Close()
	checkBlocked(l)
	restore()
	if got := batchResults(t, l.UpdateAll(t.Context(), nil)); len(got) != 2 || got[0].Err != nil || got[1].Err != nil {
		t.Fatalf("cleanup retry: %+v", got)
	}
	catalog := l.Catalog()
	if catalog.Err != nil || len(catalog.Sources) != 2 || len(catalog.Sources[0].Skills) != 2 || catalog.Sources[0].Skills[0].Enabled {
		t.Fatalf("stale link inherited or catalog incomplete: %+v", catalog)
	}
}

// Simulate a stop immediately after publication. Both previously installed
// skills are enabled, and the remote now contains only tdd.
func interruptedPublication(t *testing.T, address string) (cfg Config, current, previous string) {
	t.Helper()
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), address, nil); err != nil {
		t.Fatal(err)
	}
	name := domain.SafeName(address)
	// Keep the former absolute link across the simulated stop.
	makeAbsoluteEntry(t, filepath.Join(l.config.Root, name, "code-review"))
	if err := l.SetEnabled(name, "", true); err != nil {
		t.Fatal(err)
	}
	cfg = l.config
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	work, err := os.MkdirTemp(cfg.Root, swapPrefix)
	if err != nil {
		t.Fatal(err)
	}
	current, previous = filepath.Join(cfg.Root, name), filepath.Join(work, name)
	if err := os.WriteFile(filepath.Join(work, swapAddress), []byte(address), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(current, previous); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(current, "tdd"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "tdd", domain.SkillFile), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	return cfg, current, previous
}

func TestRecoveryRejectsReservedSkillNamesBeforePruning(t *testing.T) {
	for _, kind := range []string{"previous", "current", "current with offline links"} {
		t.Run(kind, func(t *testing.T) {
			cfg, current, previous := interruptedPublication(t, "a/b")
			dir := current
			if kind == "previous" {
				dir = previous
			}
			if err := os.Rename(filepath.Join(dir, "tdd"), filepath.Join(dir, "bad@name")); err != nil {
				t.Fatal(err)
			}
			if kind == "current with offline links" {
				restore := interruptLinkCleanup(t, cfg.EnabledDir)
				defer restore()
			}
			if l, err := New(cfg); err == nil {
				l.Close()
				t.Error("accepted an invalid skill name during recovery")
			}
			if _, err := os.Lstat(filepath.Join(previous, "code-review", domain.SkillFile)); err != nil {
				t.Errorf("lost backup: %v", err)
			}
			if kind != "current with offline links" {
				for _, name := range []string{"tdd", "code-review"} {
					if _, err := os.Lstat(filepath.Join(cfg.EnabledDir, "vam@a@b@"+name)); err != nil {
						t.Errorf("pruned %s: %v", name, err)
					}
				}
			}
		})
	}
}

func TestRecoveryPreservesUnexpectedPreviousEntriesBeforePruning(t *testing.T) {
	for _, skill := range []string{"code-review", "tdd"} {
		t.Run(skill, func(t *testing.T) {
			cfg, _, previous := interruptedPublication(t, "a/b")
			bad := filepath.Join(previous, skill, domain.SkillFile)
			if err := os.Remove(bad); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(bad, 0700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(bad, "mine")
			if err := os.WriteFile(marker, []byte("unknown"), 0600); err != nil {
				t.Fatal(err)
			}
			if opened, err := New(cfg); err == nil {
				opened.Close()
				t.Error("unexpected entry did not stop recovery")
			}
			if b, err := os.ReadFile(marker); err != nil || string(b) != "unknown" {
				t.Errorf("lost contents: %q %v", b, err)
			}
			if _, err := os.Lstat(filepath.Join(cfg.EnabledDir, "vam@a@b@code-review")); err != nil {
				t.Errorf("pruned before validating old entries: %v", err)
			}
		})
	}
}

func TestRecoveryRequiresIndependentURLMetadata(t *testing.T) {
	const address = "https://archify.si"
	for _, kind := range []string{"backup", "bridge", "internal"} {
		t.Run(kind, func(t *testing.T) {
			cfg, current, old := interruptedPublication(t, address)
			original := filepath.Join(old, ".source.json")
			target := original
			if kind != "backup" {
				path := filepath.Join(current, "address.json")
				if err := os.Link(original, path); err != nil {
					t.Fatal(err)
				}
				target = path
				if kind == "bridge" {
					target = filepath.Join(old, "bridge")
					if err := os.Symlink(path, target); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := os.Symlink(target, filepath.Join(current, ".source.json")); err != nil {
				t.Fatal(err)
			}
			l, err := New(cfg)
			if l != nil {
				defer l.Close()
			}
			if kind == "internal" {
				if err != nil {
					t.Fatal(err)
				}
				c := l.Catalog()
				if c.Err != nil || len(c.Sources) != 1 || c.Sources[0].Repo != address {
					t.Fatalf("lost address: %+v", c)
				}
				return
			}
			if err == nil {
				t.Error("accepted address depending on the backup")
			}
			if _, err := os.Stat(original); err != nil {
				t.Errorf("lost address: %v", err)
			}
		})
	}
}

func TestSwapCleanupPreservesMarkerUntilTreeIsGone(t *testing.T) {
	cfg, _, previous := interruptedPublication(t, "a/b")
	dir := filepath.Join(previous, "tdd")
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("filesystem permits writes to a read-only directory")
	}
	if l, err := New(cfg); err == nil {
		l.Close()
		t.Fatal("cleanup claimed success with a read-only subtree")
	}
	work := filepath.Dir(previous)
	if got, err := os.ReadFile(filepath.Join(work, swapAddress)); err != nil || string(got) != "a/b" {
		t.Fatalf("cleanup lost the identity of a remaining tree: %q %v", got, err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	l, err := New(cfg)
	if err != nil {
		t.Fatal("cleanup could not resume", err)
	}
	defer l.Close()
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Fatalf("left swap: %v", err)
	}
	if catalog := l.Catalog(); catalog.Err != nil || len(catalog.Sources) != 1 || len(catalog.Sources[0].Skills) != 1 || !catalog.Sources[0].Skills[0].Enabled {
		t.Fatalf("lost current publication: %+v", catalog)
	}
}

func TestUnrecognizedSwapNameDoesNotAuthorizeCleanup(t *testing.T) {
	for _, suffix := range []string{"user", "0000000000000000001", "01", "4294967296"} {
		t.Run(suffix, func(t *testing.T) {
			l := newLibrary(t, twoSkills())
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			work := filepath.Join(l.config.Root, swapPrefix+suffix)
			mine := filepath.Join(work, nextVersion, "notes")
			if err := os.MkdirAll(filepath.Dir(mine), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(mine, []byte("mine"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, swapAddress), []byte("a/b"), 0600); err != nil {
				t.Fatal(err)
			}
			if opened, err := New(l.config); err == nil {
				opened.Close()
				t.Error("silently accepted an unrecognized swap directory")
			}
			if got, err := os.ReadFile(mine); err != nil || string(got) != "mine" {
				t.Fatalf("lost unrelated contents: %q %v", got, err)
			}
		})
	}
}

func TestRecoveryPreservesConfiguredSwapContents(t *testing.T) {
	for _, phase := range []string{"staged", "published"} {
		t.Run(phase, func(t *testing.T) {
			cfg, _, previous := interruptedPublication(t, "a/b")
			work := filepath.Dir(previous)
			payload := previous
			if phase == "staged" {
				payload = filepath.Join(work, nextVersion)
				if err := os.Rename(previous, payload); err != nil {
					t.Fatal(err)
				}
			}
			data := filepath.Join(payload, "data")
			if err := os.Mkdir(data, 0700); err != nil {
				t.Fatal(err)
			}
			mine := filepath.Join(data, "mine")
			if err := os.WriteFile(mine, []byte("user"), 0600); err != nil {
				t.Fatal(err)
			}
			alias := filepath.Join(filepath.Dir(cfg.EnabledDir), "alias")
			if err := os.Symlink(data, alias); err != nil {
				t.Fatal(err)
			}
			enabled := cfg.EnabledDir
			cfg.EnabledDir = alias
			if l, err := New(cfg); err == nil {
				defer l.Close()
				if l.Catalog().Err == nil {
					t.Error("unresolved work reported as complete")
				}
			}
			if got, err := os.ReadFile(mine); err != nil || string(got) != "user" {
				t.Fatalf("lost configured data: %q %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(work, swapAddress)); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(mine); err != nil {
				t.Fatal(err)
			}
			cfg.EnabledDir = enabled
			l, err := New(cfg)
			if err != nil {
				t.Fatal("retry", err)
			}
			defer l.Close()
			if got := l.Catalog(); got.Err != nil {
				t.Fatal(got.Err)
			}
		})
	}
}

func TestStartupPreservesIntermediateLinksUsedByWorkRoots(t *testing.T) {
	for _, kind := range []string{"library", "temporary"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			cfg := Config{Root: filepath.Join(root, "skills"), Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index.db"), Installer: twoSkills()}
			alias := filepath.Join(root, "alias")
			work := filepath.Join(cfg.Root, stagePrefix+"123")
			target := cfg.Root
			if kind == "temporary" {
				work = filepath.Join(cfg.Tmp, fetchPrefix+"123")
				target = root
				cfg.Tmp = filepath.Join(alias, "tmp")
			} else {
				cfg.Root = alias
			}
			if err := os.MkdirAll(work, 0700); err != nil {
				t.Fatal(err)
			}
			via := filepath.Join(work, "via")
			if err := os.Symlink(target, via); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(via, alias); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				l, err := New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				if err := l.Close(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(via); err != nil {
					t.Fatal("cleanup broke its own configured path", err)
				}
			}
		})
	}
}

func TestRecoveryAllowsIndependentRelativeEnabledDirectory(t *testing.T) {
	cfg, _, _ := interruptedPublication(t, "a/b")
	base := filepath.Dir(cfg.EnabledDir)
	alias := filepath.Join(base, ".agents", "skills")
	if err := os.Mkdir(filepath.Dir(alias), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.FromSlash("../enabled"), alias); err != nil {
		t.Fatal(err)
	}
	cfg.EnabledDir = alias
	for range 2 {
		l, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		catalog := l.Catalog()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if catalog.Err != nil || len(catalog.Sources) != 1 || len(catalog.Sources[0].Skills) != 1 || !catalog.Sources[0].Skills[0].Enabled {
			t.Fatalf("relative enabled directory: %+v", catalog)
		}
	}
}

func TestLiveSourceMutationCannotDiscardConfiguredData(t *testing.T) {
	for _, operation := range []string{"update", "batch", "remove"} {
		t.Run(operation, func(t *testing.T) {
			l := newLibrary(t, twoSkills())
			if err := l.Install(t.Context(), "a/b", nil); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(l.config.Root, "a@b", ".links")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dir, l.config.EnabledDir); err != nil {
				t.Fatal(err)
			}
			mine := filepath.Join(dir, "user")
			if err := os.WriteFile(mine, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := l.SetEnabled("a@b", "tdd", true); err != nil {
				t.Fatal(err)
			}
			var err error
			switch operation {
			case "update":
				err = l.UpdateSource(t.Context(), "a@b", nil).Err
			case "batch":
				err = batchResults(t, l.UpdateAll(t.Context(), nil))[0].Err
			case "remove":
				err = l.Remove("a@b")
			}
			if err == nil {
				t.Error("allowed discarding configured user data")
			}
			if got, err := os.ReadFile(mine); err != nil || string(got) != "keep" {
				t.Fatalf("lost user file: %q %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "vam@a@b@tdd")); err != nil {
				t.Fatal("changed active link", err)
			}
		})
	}
}

func TestMarkerOnlyRecoveryChecksTheLiveSource(t *testing.T) {
	for _, kind := range []string{"url-missing", "url-conflict", "rollback-conflict", "empty-repository"} {
		t.Run(kind, func(t *testing.T) {
			address := "https://archify.si/"
			if kind == "empty-repository" {
				address = "a_/_b"
			}
			l := newLibrary(t, twoSkills())
			if err := l.Install(t.Context(), address, nil); err != nil {
				t.Fatal(err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			name := domain.SafeName(address)
			final := filepath.Join(l.config.Root, name)
			marker := filepath.Join(final, ".source.json")
			work, err := os.MkdirTemp(l.config.Root, swapPrefix)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, swapAddress), []byte(address), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(work, nextVersion), 0700); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "url-missing":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
			case "empty-repository":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
				for _, skill := range twoSkills().skills {
					if err := os.Remove(filepath.Join(final, skill.Name, domain.SkillFile)); err != nil {
						t.Fatal(err)
					}
				}
			default:
				if err := os.WriteFile(marker, []byte(`{"address":"https://different.example"}`), 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "rollback-conflict" {
					if err := os.Rename(final, filepath.Join(work, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			for range 2 {
				if reopened, err := New(l.config); err == nil {
					reopened.Close()
					t.Error("unverified publication accepted")
				}
				if _, err := os.Stat(final); err != nil {
					t.Error("lost final source", err)
				}
				if b, err := os.ReadFile(filepath.Join(work, swapAddress)); err != nil || string(b) != address {
					t.Fatalf("lost identity evidence: %q %v", b, err)
				}
				if _, err := os.Stat(filepath.Join(work, nextVersion)); err != nil {
					t.Fatal("lost stage", err)
				}
			}
		})
	}
}

func TestAddressOnlyFailureStaysWithItsSource(t *testing.T) {
	l := newLibrary(t, twoSkills())
	for _, repo := range []string{"a_/_b", "healthy/repo"} {
		if err := l.Install(t.Context(), repo, nil); err != nil {
			t.Fatal(err)
		}
	}
	work, err := os.MkdirTemp(l.config.Root, swapPrefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, swapAddress), []byte("a_/_b"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.config.Root, "a_@_b", ".source.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.UpdateSource(t.Context(), "healthy@repo", nil).Err; err != nil {
		t.Error("blocked healthy update", err)
	}
	got := batchResults(t, l.UpdateAll(t.Context(), nil))
	if len(got) != 2 || got[0].Err == nil || got[1].Source != "healthy/repo" || got[1].Err != nil {
		t.Fatalf("wrong failure scope: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(work, swapAddress)); err != nil {
		t.Fatal("lost marker", err)
	}
}
