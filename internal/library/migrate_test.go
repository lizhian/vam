package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func legacyConfig(t *testing.T, sep string) Config {
	t.Helper()
	dir := t.TempDir()
	config := Config{Root: filepath.Join(dir, "skills"), Tmp: filepath.Join(dir, "tmp"), DBPath: filepath.Join(dir, "index.db"), EnabledDir: filepath.Join(dir, "enabled"), Installer: twoSkills()}
	target := filepath.Join(config.Root, "a"+sep+"b", "tdd")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(config.EnabledDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(config.EnabledDir, "vam"+sep+"a"+sep+"b"+sep+"tdd")); err != nil {
		t.Fatal(err)
	}
	return config
}

func TestStartupMigratesNamesAndEnabledLinks(t *testing.T) {
	for _, sep := range []string{"_@_", "___"} {
		t.Run(sep, func(t *testing.T) {
			for _, interrupted := range []bool{false, true} {
				t.Run(map[bool]string{false: "legacy", true: "interrupted"}[interrupted], func(t *testing.T) {
					config := legacyConfig(t, sep)
					if interrupted {
						if err := os.Rename(filepath.Join(config.Root, "a"+sep+"b"), filepath.Join(config.Root, "a@b")); err != nil {
							t.Fatal(err)
						}
					}
					for i := 0; i < 2; i++ {
						l, err := New(config)
						if err != nil {
							t.Fatal(err)
						}
						sources := l.Catalog().Sources
						if len(sources) != 1 || sources[0].Repo != "a/b" || !sources[0].Skills[0].Enabled {
							t.Fatalf("sources = %+v", sources)
						}
						if err := l.Close(); err != nil {
							t.Fatal(err)
						}
					}
					link := filepath.Join(config.EnabledDir, "vam@a@b@tdd")
					if data, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(data) != "original" {
						t.Fatalf("linked data = %q, %v", data, err)
					}
					if _, err := os.Lstat(filepath.Join(config.EnabledDir, "vam"+sep+"a"+sep+"b"+sep+"tdd")); !os.IsNotExist(err) {
						t.Fatal("legacy link remains")
					}
				})
			}
		})
	}
}

func TestMigrationConflictsPreserveOldDataAndLinks(t *testing.T) {
	for _, sep := range []string{"_@_", "___"} {
		t.Run(sep, func(t *testing.T) {
			for _, kind := range []string{"source", "file", "foreign-link"} {
				t.Run(kind, func(t *testing.T) {
					config := legacyConfig(t, sep)
					conflict := filepath.Join(config.EnabledDir, "vam@a@b@tdd")
					var err error
					switch kind {
					case "source":
						conflict = filepath.Join(config.Root, "a@b")
						err = os.Mkdir(conflict, 0o700)
					case "file":
						err = os.WriteFile(conflict, []byte("mine"), 0o600)
					case "foreign-link":
						err = os.Symlink(config.Tmp, conflict)
					}
					if err != nil {
						t.Fatal(err)
					}
					before, err := os.Lstat(conflict)
					if err != nil {
						t.Fatal(err)
					}
					if l, err := New(config); err == nil {
						l.Close()
						t.Fatal("conflict accepted")
					}
					after, err := os.Lstat(conflict)
					if err != nil || !os.SameFile(before, after) {
						t.Fatal("conflict changed")
					}
					legacy := filepath.Join(config.EnabledDir, "vam"+sep+"a"+sep+"b"+sep+"tdd", "SKILL.md")
					if data, err := os.ReadFile(legacy); err != nil || string(data) != "original" {
						t.Fatalf("legacy link broken: %q, %v", data, err)
					}
				})
			}
		})
	}
}

func TestCurrentLinkDisambiguatesFormerSeparators(t *testing.T) {
	for _, name := range []string{"a_@_b", "a___b"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := Config{Root: filepath.Join(dir, "skills"), EnabledDir: filepath.Join(dir, "enabled"), Tmp: filepath.Join(dir, "tmp"), DBPath: filepath.Join(dir, "index.db"), Installer: twoSkills()}
			target := filepath.Join(cfg.Root, name, "tdd")
			for _, path := range []string{target, cfg.EnabledDir} {
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(cfg.EnabledDir, "vam@"+name+"@tdd")
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			restore := interruptLinkCleanup(t, cfg.EnabledDir)
			if l, err := New(cfg); err == nil {
				l.Close()
				t.Error("reinterpreted a source without reading link evidence")
			}
			restore()
			if body, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(body) != "mine" {
				t.Fatalf("moved the current source: %q %v", body, err)
			}
			restore = offlineEnabledDir(t, &cfg, "parent")
			if l, err := New(cfg); err == nil {
				l.Close()
				t.Error("reinterpreted source while the enabled directory was offline")
			}
			restore()
			for range 2 {
				l, err := New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				got := l.Catalog()
				if err := l.Close(); err != nil {
					t.Fatal(err)
				}
				if len(got.Sources) != 1 || got.Sources[0].Name != name || !got.Sources[0].Skills[0].Enabled {
					t.Fatalf("current source was reinterpreted: %+v", got)
				}
			}
		})
	}
}

func TestAmbiguousLinkFormatsPreserveBothEntries(t *testing.T) {
	cfg := legacyConfig(t, "_@_")
	target := filepath.Join(cfg.Root, "a_@_b", "tdd")
	current := filepath.Join(cfg.EnabledDir, "vam@a_@_b@tdd")
	if err := os.Symlink(target, current); err != nil {
		t.Fatal(err)
	}
	if l, err := New(cfg); err == nil {
		l.Close()
		t.Fatal("conflicting identities accepted")
	}
	for _, link := range []string{current, filepath.Join(cfg.EnabledDir, "vam_@_a_@_b_@_tdd")} {
		if got, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(got) != "original" {
			t.Fatalf("changed %s: %q, %v", link, got, err)
		}
	}
}

func TestCoexistingSourceCannotClaimAnotherDirectorysLegacyLink(t *testing.T) {
	for _, sep := range []string{"_@_", "___"} {
		t.Run(sep, func(t *testing.T) {
			cfg := legacyConfig(t, sep)
			name := "a" + sep + "b"
			original := filepath.Join(cfg.Root, name, "tdd")
			current := filepath.Join(cfg.EnabledDir, "vam@"+name+"@tdd")
			if err := os.Symlink(original, current); err != nil {
				t.Fatal(err)
			}
			neighbor := filepath.Join(cfg.Root, "a@b", "tdd")
			if err := os.MkdirAll(neighbor, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(neighbor, "SKILL.md"), []byte("other source"), 0600); err != nil {
				t.Fatal(err)
			}
			legacy := filepath.Join(cfg.EnabledDir, "vam"+sep+name+sep+"tdd")
			for range 2 {
				if l, err := New(cfg); err == nil {
					l.Close()
					t.Error("accepted conflicting identities")
				}
				for _, link := range []string{legacy, current} {
					if body, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(body) != "original" {
						t.Errorf("changed original link %s: %q %v", link, body, err)
					}
				}
				if _, err := os.Lstat(filepath.Join(cfg.EnabledDir, "vam@a@b@tdd")); !os.IsNotExist(err) {
					t.Error("enabled the unrelated source")
				}
			}
		})
	}
}

func TestGeneratedLinkNamesLongerThanTheFilesystemLimit(t *testing.T) {
	for _, kind := range []string{"long-source", "long-skill"} {
		t.Run(kind, func(t *testing.T) {
			repo, skill := "a/b", "tdd"
			if kind == "long-source" {
				repo = "a/" + strings.Repeat("b", 253)
			} else {
				skill = strings.Repeat("x", 250)
			}
			l := newLibrary(t, fakeInstaller{skills: []fakeSkill{{Name: skill, Files: map[string]string{"SKILL.md": "real"}}}})
			if err := l.Install(t.Context(), repo, nil); err != nil {
				t.Fatal(err)
			}
			name := strings.ReplaceAll(repo, "/", "@")
			if err := os.MkdirAll(l.config.EnabledDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := New(l.config)
			if err != nil {
				t.Fatal("a longer, absent legacy name blocked startup", err)
			}
			defer reopened.Close()
			if err := reopened.SetExpired(name, skill, true); err != nil {
				t.Error("could not expire an unlinked skill", err)
			}
			if err := reopened.Remove(name); err != nil {
				t.Fatal("could not remove an unlinked source", err)
			}
			if got := reopened.Catalog(); got.Err != nil || len(got.Sources) != 0 {
				t.Fatalf("leftover: %+v", got)
			}
		})
	}
}

func TestLegacyMigrationPreservesActualEnabledState(t *testing.T) {
	for _, broken := range []string{"old", "new"} {
		t.Run(broken, func(t *testing.T) {
			cfg := legacyConfig(t, "___")
			oldLink := filepath.Join(cfg.EnabledDir, "vam___a___b___tdd")
			current := filepath.Join(cfg.EnabledDir, "vam@a@b@tdd")
			name, link := "a@b", current
			if broken == "old" {
				name, link = "a___b", oldLink
				if err := os.Remove(oldLink); err != nil {
					t.Fatal(err)
				}
			}
			raw := cfg.Root + filepath.FromSlash("/missing/../"+name+"/tdd")
			if err := os.Symlink(raw, link); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				l, err := New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				got := l.Catalog()
				if err := l.Close(); err != nil {
					t.Fatal(err)
				}
				if got.Err != nil || len(got.Sources) != 1 || len(got.Sources[0].Skills) != 1 || got.Sources[0].Skills[0].Enabled != (broken == "new") {
					t.Fatalf("changed enablement: %+v", got)
				}
			}
			if broken == "old" {
				if dest, err := os.Readlink(oldLink); err != nil || dest != raw {
					t.Fatalf("changed unusable legacy link: %q %v", dest, err)
				}
			} else if _, err := os.Lstat(oldLink); !os.IsNotExist(err) {
				t.Fatalf("left obsolete link: %v", err)
			}
		})
	}
}

func TestPreparedLegacyRenameCanResumeWithoutOverwritingEvidence(t *testing.T) {
	for _, kind := range []string{"prepared", "conflict"} {
		t.Run(kind, func(t *testing.T) {
			l := newLibrary(t, twoSkills())
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(l.config.Root, "a__@__b")
			newDir := filepath.Join(l.config.Root, "a_@_b")
			if err := os.MkdirAll(filepath.Join(old, "tdd"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(old, "tdd", "SKILL.md"), []byte("legacy"), 0600); err != nil {
				t.Fatal(err)
			}
			data := `{"previousName":"a__@__b"}`
			if kind == "conflict" {
				data = `{"previousName":"other__@__repo"}`
			}
			if err := os.WriteFile(filepath.Join(old, ".source.json"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			reopened, err := New(l.config)
			if reopened != nil {
				defer reopened.Close()
			}
			if (err != nil) != (kind == "conflict") {
				t.Fatalf("unexpected migration result: %v", err)
			}
			expected := newDir
			if kind == "conflict" {
				expected = old
			}
			if b, err := os.ReadFile(filepath.Join(expected, ".source.json")); err != nil || string(b) != data {
				t.Fatalf("changed evidence: %q %v", b, err)
			}
		})
	}
}

func TestPartialLegacySourceCannotChangeActivationBeforeMigration(t *testing.T) {
	cfg := legacyConfig(t, "_@_")
	bad := filepath.Join(cfg.Root, "a_@_b", "bad@name")
	if err := os.Mkdir(bad, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "SKILL.md"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a_@_b", "tdd", true); err == nil {
		t.Error("marked a still-enabled legacy skill expired")
	}
	if err := l.SetEnabled("a_@_b", "tdd", true); err == nil {
		t.Error("created a conflicting current link")
	}
	if _, err := os.Stat(filepath.Join(cfg.EnabledDir, "vam_@_a_@_b_@_tdd")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(bad); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a_@_b", "tdd", true); err == nil {
		t.Fatal("runtime repair authorized an unmigrated name")
	}
	installer := &recordingInstaller{fakeInstaller: twoSkills()}
	l.config.Installer = installer
	l.UpdateAll(t.Context(), nil)
	if len(installer.addresses) != 0 {
		t.Fatal("updated before migrating the legacy address", installer.addresses)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := l.Catalog()
	if got.Err != nil || len(got.Sources) != 1 || got.Sources[0].Repo != "a/b" || !got.Sources[0].Skills[0].Enabled {
		t.Fatalf("migration: %+v", got)
	}
}

func TestUnverifiedLegacySourceCannotAcquireCurrentIdentity(t *testing.T) {
	for _, tc := range []struct{ sep, repo string }{
		{"_@_", "a/b"}, {"___", "a/b"}, {"__@__", "a_/_b"},
	} {
		t.Run(tc.sep, func(t *testing.T) {
			cfg := legacyConfig(t, tc.sep)
			name := "a" + tc.sep + "b"
			if err := os.Remove(filepath.Join(cfg.EnabledDir, "vam"+tc.sep+name+tc.sep+"tdd")); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(cfg.Root, name)
			if tc.sep == "__@__" {
				if err := os.WriteFile(filepath.Join(dir, ".source.json"), []byte(`{"previousName":"a__@__b"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			broken := filepath.Join(dir, "broken", "SKILL.md")
			if err := os.MkdirAll(broken, 0700); err != nil {
				t.Fatal(err)
			}
			installer := &recordingInstaller{fakeInstaller: twoSkills()}
			cfg.Installer = installer
			l, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := l.CanEnable(name, "tdd"); err == nil {
				t.Error("allowed a project to use an unverified name")
			}
			if err := l.SetExpired(name, "tdd", true); err == nil {
				t.Error("stored expiration under an unverified name")
				if err := l.SetExpired(name, "tdd", false); err != nil {
					t.Fatal(err)
				}
			}
			if err := l.SetEnabled(name, "tdd", true); err == nil {
				t.Error("created evidence for an unverified name")
			}
			if err := os.Remove(broken); err != nil {
				t.Fatal(err)
			}
			l.UpdateAll(t.Context(), nil)
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			if len(installer.addresses) > 0 {
				t.Errorf("updated before migration: %v", installer.addresses)
			}
			l, err = New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			got := l.Catalog()
			if got.Err != nil || len(got.Sources) != 1 || got.Sources[0].Repo != tc.repo || len(got.Sources[0].Skills) != 1 || got.Sources[0].Skills[0].Enabled {
				t.Fatalf("migration after repair: %+v", got)
			}
		})
	}
}

func TestAbsoluteSkillEntrySurvivesLegacyDirectoryRename(t *testing.T) {
	cfg := legacyConfig(t, "___")
	dir := filepath.Join(cfg.Root, "a___b", "tdd")
	entry := filepath.Join(dir, "SKILL.md")
	if err := os.Rename(entry, filepath.Join(dir, "notes.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+filepath.FromSlash("//notes.md"), entry); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		l, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := l.Catalog()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if got.Err != nil || len(got.Sources) != 1 || got.Sources[0].Repo != "a/b" || len(got.Sources[0].Skills) != 1 || !got.Sources[0].Skills[0].Enabled {
			t.Fatalf("lost absolute document: %+v", got)
		}
		if b, err := os.ReadFile(filepath.Join(cfg.EnabledDir, "vam@a@b@tdd", "SKILL.md")); err != nil || string(b) != "original" {
			t.Fatalf("document: %q %v", b, err)
		}
	}
}

func TestLegacyRenameRestoresTreeIfAnIntermediateDocumentLinkWouldBreak(t *testing.T) {
	cfg := legacyConfig(t, "___")
	dir := filepath.Join(cfg.Root, "a___b", "tdd")
	makeAbsoluteEntry(t, dir)
	entry := filepath.Join(dir, "SKILL.md")
	if err := os.Rename(entry, filepath.Join(dir, "via")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("via", entry); err != nil {
		t.Fatal(err)
	}
	if l, err := New(cfg); err == nil {
		l.Close()
		t.Fatal("accepted a broken post-rename chain")
	}
	if got, err := os.ReadFile(filepath.Join(cfg.EnabledDir, "vam___a___b___tdd", "SKILL.md")); err != nil || string(got) != "original" {
		t.Fatalf("lost old document: %q %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(cfg.EnabledDir, "vam@a@b@tdd")); !os.IsNotExist(err) {
		t.Fatal("did not roll back current link", err)
	}
}

func TestConflictingLegacyLinkBlocksExpirationAfterStartup(t *testing.T) {
	l := newLibrary(t, twoSkills())
	const name = "a_@_b"
	if err := l.Install(t.Context(), "a_/_b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetEnabled(name, "", true); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(l.config.Root, name)
	legacy := filepath.Join(l.config.EnabledDir, "vam_@_a_@_b_@_tdd")
	if err := os.Symlink(filepath.Join(dir, "tdd"), legacy); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".source.json"), []byte(`{"address":"a/b"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired(name, "tdd", true); err == nil {
		t.Error("expired a skill while its legacy link remained active")
	}
	for _, link := range []string{legacy, filepath.Join(l.config.EnabledDir, "vam@a_@_b@tdd")} {
		if _, err := os.Stat(link); err != nil {
			t.Error("changed conflicting link", err)
		}
	}
}

func TestMisplacedMigrationRecordPreventsUpdates(t *testing.T) {
	for _, name := range []string{"a@b", "a___b"} {
		t.Run(name, func(t *testing.T) {
			installer := &recordingInstaller{fakeInstaller: twoSkills()}
			l := newLibrary(t, installer)
			cfg := l.config
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(cfg.Root, name)
			if err := os.MkdirAll(filepath.Join(dir, "tdd"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "tdd", "SKILL.md"), []byte("mine"), 0600); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, ".source.json")
			const data = `{"previousName":"other__@__repo"}`
			if err := os.WriteFile(file, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if reopened, err := New(cfg); err == nil {
				l = reopened
				defer l.Close()
				l.UpdateAll(t.Context(), nil)
			}
			if len(installer.addresses) != 0 {
				t.Error("downloaded despite mismatched marker", installer.addresses)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != data {
				t.Errorf("changed inconsistent evidence: %q %v", got, err)
			}
		})
	}
}

func TestLegacyRenameCannotMoveConfiguredDirectories(t *testing.T) {
	for _, kind := range []string{"enabled", "temporary", "index"} {
		t.Run(kind, func(t *testing.T) {
			cfg := legacyConfig(t, "___")
			source := filepath.Join(cfg.Root, "a___b")
			switch kind {
			case "enabled":
				inside := filepath.Join(source, ".links")
				if err := os.Rename(cfg.EnabledDir, inside); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(inside, cfg.EnabledDir); err != nil {
					t.Fatal(err)
				}
			case "temporary":
				cfg.Tmp = filepath.Join(source, ".temp")
			case "index":
				cfg.DBPath = filepath.Join(source, "data.db")
			}
			if l, err := New(cfg); err == nil {
				l.Close()
				t.Error("renamed a source containing configuration")
			}
			if got, err := os.ReadFile(filepath.Join(cfg.EnabledDir, "vam___a___b___tdd", "SKILL.md")); err != nil || string(got) != "original" {
				t.Fatalf("lost active legacy link: %q %v", got, err)
			}
			if _, err := os.Lstat(filepath.Join(cfg.EnabledDir, "vam@a@b@tdd")); !os.IsNotExist(err) {
				t.Error("created new link before preflight", err)
			}
		})
	}
}

func TestCurrentLocalNameSurvivesItsLastLink(t *testing.T) {
	const name = "a___b"
	cfg := legacyConfig(t, "___")
	if err := os.Rename(filepath.Join(cfg.EnabledDir, "vam___a___b___tdd"), filepath.Join(cfg.EnabledDir, "vam@a___b@tdd")); err != nil {
		t.Fatal(err)
	}
	installer := &recordingInstaller{fakeInstaller: twoSkills()}
	cfg.Installer = installer
	l, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{false, true} {
		if err := l.SetEnabled(name, "tdd", on); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.SetExpired(name, "tdd", true); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := l.Catalog()
	if got.Err != nil || len(got.Sources) != 1 || got.Sources[0].Name != name || got.Sources[0].Repo != "" || len(got.Sources[0].Skills) != 1 || !got.Sources[0].Skills[0].Expired {
		t.Fatalf("lost local identity: %+v", got)
	}
	if err := l.SetExpired(name, "tdd", false); err != nil {
		t.Fatal(err)
	}
	l.UpdateAll(t.Context(), nil)
	if len(installer.addresses) != 0 {
		t.Fatalf("updated a local source: %v", installer.addresses)
	}
}

func TestVerifiedSourceIgnoresUnrelatedCurrentLinkFailure(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a_/_b", nil); err != nil {
		t.Fatal(err)
	}
	const name = "a_@_b"
	source := filepath.Join(l.config.Root, name)
	if err := os.MkdirAll(l.config.EnabledDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop", filepath.Join(source, "loop")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source+filepath.FromSlash("/loop/../code-review"), filepath.Join(l.config.EnabledDir, "vam@a_@_b@code-review")); err != nil {
		t.Fatal(err)
	}
	if err := l.CanEnable(name, "tdd"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetEnabled(name, "tdd", true); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired(name, "tdd", true); err != nil {
		t.Fatal(err)
	}
}
