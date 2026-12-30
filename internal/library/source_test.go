package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
)

type recordingInstaller struct {
	fakeInstaller
	addresses []string
}

func (r *recordingInstaller) Prepare(ctx context.Context, address, dir string) ([]domain.PreparedSkill, error) {
	r.addresses = append(r.addresses, address)
	return r.fakeInstaller.Prepare(ctx, address, dir)
}

func TestURLSourceLifecycle(t *testing.T) {
	for _, address := range []string{"https://archify.si", "https://archify.si/skills?q=1#one", "http://localhost:8080/skills"} {
		t.Run(address, func(t *testing.T) {
			ctx := context.Background()
			installer := &recordingInstaller{fakeInstaller: twoSkills()}
			lib := newLibrary(t, installer)
			if err := lib.Install(ctx, address, nil); err != nil {
				t.Fatal(err)
			}
			name := domain.SafeName(address)
			if err := lib.Install(ctx, address, nil); !errors.Is(err, domain.ErrAlreadyInstalled) {
				t.Fatalf("duplicate = %v", err)
			}
			if err := lib.SetEnabled(name, "tdd", true); err != nil {
				t.Fatal(err)
			}
			if err := lib.SetExpired(name, "code-review", true); err != nil {
				t.Fatal(err)
			}
			if _, err := lib.Document(name, "tdd", "SKILL.md"); err != nil {
				t.Fatal(err)
			}
			// Reopening rebuilds the index from directories and their address metadata.
			config := lib.config
			if err := lib.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			sources := reopened.Catalog().Sources
			if len(sources) != 1 || sources[0].Repo != address || sources[0].Label() != address {
				t.Fatalf("after restart: %+v", sources)
			}
			// Exercise the disk fallback too, independently of the index.
			if scanned := reopened.scan(); scanned.Err != nil || len(scanned.Sources) != 1 || scanned.Sources[0].Repo != address {
				t.Fatalf("disk scan: %+v", scanned)
			}
			installer.err = errors.New("offline")
			if results := batchResults(t, reopened.UpdateAll(ctx, nil)); len(results) != 1 || results[0].Err == nil {
				t.Fatalf("failed update: %+v", results)
			}
			if _, err := reopened.Document(name, "tdd", "SKILL.md"); err != nil {
				t.Fatal(err)
			}
			installer.err = nil
			installer.skills = []fakeSkill{{Name: "tdd", Files: map[string]string{"SKILL.md": "# updated"}}}
			if results := batchResults(t, reopened.UpdateAll(ctx, nil)); len(results) != 1 || results[0].Err != nil {
				t.Fatalf("update: %+v", results)
			}
			if installer.addresses[len(installer.addresses)-1] != address {
				t.Fatalf("update lost original address: %v", installer.addresses)
			}
			sources = reopened.Catalog().Sources
			if len(sources) != 1 || sources[0].Repo != address || len(sources[0].Skills) != 1 || !sources[0].Skills[0].Enabled {
				t.Fatalf("after update: %+v", sources)
			}
			if err := reopened.Remove(name); err != nil {
				t.Fatal(err)
			}
			if len(reopened.Catalog().Sources) != 0 {
				t.Fatal("removed source remains indexed")
			}
			for _, path := range []string{filepath.Join(config.Root, name), filepath.Join(config.EnabledDir, "vam@"+name+"@tdd")} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("removed path remains: %s, %v", path, err)
				}
			}
			// Removal must permit a fresh install under the same identity.
			if err := reopened.Install(ctx, address, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGitHubURLDuplicate(t *testing.T) {
	lib := newLibrary(t, twoSkills())
	if err := lib.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(lib.config.Root, "a@b", ".source.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected metadata for an unambiguous repository: %v", err)
	}
	if err := lib.Install(context.Background(), "https://github.com/a/b", nil); !errors.Is(err, domain.ErrAlreadyInstalled) {
		t.Fatalf("duplicate = %v", err)
	}
}

func TestURLPrefixDoesNotHideRepository(t *testing.T) {
	lib := newLibrary(t, twoSkills())
	if err := lib.Install(context.Background(), "url-owner/skills", nil); err != nil {
		t.Fatal(err)
	}
	sources := lib.Catalog().Sources
	if len(sources) != 1 || sources[0].Repo != "url-owner/skills" {
		t.Fatalf("existing repository lost identity: %+v", sources)
	}
}

func TestLegacyURLNamesStayInstalled(t *testing.T) {
	for _, address := range []string{"https://archify.si", "https://archify.si/"} {
		t.Run(address, func(t *testing.T) {
			ctx := context.Background()
			lib := newLibrary(t, twoSkills())
			if err := lib.Install(ctx, address, nil); err != nil {
				t.Fatal(err)
			}
			// Reproduce the former on-disk format without relying on the new namer.
			legacy := fmt.Sprintf("url-%x", sha256.Sum256([]byte(address)))
			if err := os.Rename(filepath.Join(lib.config.Root, "archify.si"), filepath.Join(lib.config.Root, legacy)); err != nil {
				t.Fatal(err)
			}
			lib.rebuild()
			if err := lib.SetEnabled(legacy, "tdd", true); err != nil {
				t.Fatal(err)
			}
			if err := lib.SetExpired(legacy, "code-review", true); err != nil {
				t.Fatal(err)
			}
			config := lib.config
			lib.Close()
			work, err := os.MkdirTemp(config.Root, swapPrefix)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, swapAddress), []byte(address), 0600); err != nil {
				t.Fatal(err)
			}
			reopened, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			for _, variant := range []string{"https://archify.si", "https://archify.si/"} {
				if err := reopened.Install(ctx, variant, nil); !errors.Is(err, domain.ErrAlreadyInstalled) {
					t.Fatalf("legacy duplicate = %v", err)
				}
			}
			if results := batchResults(t, reopened.UpdateAll(ctx, nil)); len(results) != 1 || results[0].Err != nil {
				t.Fatalf("legacy update = %+v", results)
			}
			sources := reopened.Catalog().Sources
			if len(sources) != 1 || sources[0].Name != legacy || sources[0].Repo != address {
				t.Fatalf("legacy source changed: %+v", sources)
			}
			for _, skill := range sources[0].Skills {
				if skill.Name == "tdd" && !skill.Enabled {
					t.Fatal("legacy enabled link lost")
				}
				if skill.Name == "code-review" && !skill.Expired {
					t.Fatal("legacy expiration lost")
				}
			}
			if _, err := os.Stat(filepath.Join(config.Root, "archify.si")); !os.IsNotExist(err) {
				t.Fatalf("unexpected migration: %v", err)
			}
		})
	}
}

func TestReadableURLNameConflictPreservesLocalSource(t *testing.T) {
	lib := newLibrary(t, twoSkills())
	local := filepath.Join(lib.config.Root, "archify.si")
	if err := os.MkdirAll(local, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(local, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := lib.Install(context.Background(), "https://archify.si", nil); err == nil || errors.Is(err, domain.ErrAlreadyInstalled) {
		t.Fatalf("local conflict = %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "keep" {
		t.Fatalf("local data changed: %q, %v", data, err)
	}
}

func TestAmbiguousRepositoryKeepsItsVerifiedAddress(t *testing.T) {
	const repo = "a_/_b"
	name := domain.SafeName(repo)
	for _, phase := range []string{"installation", "current link", "after publication", "before publication", "absolute metadata", "marker only", "marker with stage"} {
		t.Run(phase, func(t *testing.T) {
			var cfg Config
			switch phase {
			case "after publication", "before publication", "absolute metadata":
				var current, previous string
				cfg, current, previous = interruptedPublication(t, repo)
				// The last enabled skill is exactly the one to be pruned.
				if err := os.Remove(filepath.Join(cfg.EnabledDir, "vam@"+name+"@tdd")); err != nil {
					t.Fatal(err)
				}
				if phase == "before publication" || phase == "absolute metadata" {
					if err := os.Rename(current, filepath.Join(filepath.Dir(previous), nextVersion)); err != nil {
						t.Fatal(err)
					}
					marker := filepath.Join(previous, ".source.json")
					if phase == "absolute metadata" {
						if err := os.Rename(marker, filepath.Join(previous, ".internal-address")); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(filepath.Join(current, ".internal-address"), marker); err != nil {
							t.Fatal(err)
						}
					} else if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
			default:
				l := newLibrary(t, twoSkills())
				if err := l.Install(t.Context(), repo, nil); err != nil {
					t.Fatal(err)
				}
				cfg = l.config
				if phase != "installation" {
					if phase == "current link" {
						if err := l.SetEnabled(name, "tdd", true); err != nil {
							t.Fatal(err)
						}
					} else {
						work, err := os.MkdirTemp(cfg.Root, swapPrefix)
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(work, swapAddress), []byte(repo), 0600); err != nil {
							t.Fatal(err)
						}
						if phase == "marker with stage" {
							if err := os.Mkdir(filepath.Join(work, nextVersion), 0700); err != nil {
								t.Fatal(err)
							}
						}
					}
					if err := os.Remove(filepath.Join(cfg.Root, name, ".source.json")); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
				if err := l.Close(); err != nil {
					t.Fatal(err)
				}
			}
			installer := &recordingInstaller{fakeInstaller: twoSkills()}
			cfg.Installer = installer
			for i := range 3 {
				l, err := New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				catalog := l.Catalog()
				if catalog.Err != nil || len(catalog.Sources) != 1 || catalog.Sources[0].Repo != repo || catalog.Sources[0].Name != name {
					l.Close()
					t.Fatalf("restart %d lost repository: %+v", i, catalog)
				}
				if i == 0 {
					if err := l.SetEnabled(name, "", false); err != nil {
						t.Fatal(err)
					}
				} else if i == 1 {
					if err := l.UpdateSource(t.Context(), name, nil).Err; err != nil {
						t.Fatal(err)
					}
					if len(installer.addresses) != 1 || installer.addresses[0] != repo {
						t.Fatal("unexpected remote", installer.addresses)
					}
				}
				if err := l.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestAmbiguousSourceMetadataConflictPreservesEvidence(t *testing.T) {
	cfg, current, previous := interruptedPublication(t, "a_/_b")
	target := filepath.Join(current, ".source.json")
	const original = `{"address":"a/b"}`
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if l, err := New(cfg); err == nil {
		l.Close()
		t.Error("accepted conflicting source metadata")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != original {
		t.Fatalf("overwrote metadata: %q %v", got, err)
	}
	if _, err := os.Stat(previous); err != nil {
		t.Error("lost backup", err)
	}
	if _, err := os.Lstat(filepath.Join(cfg.EnabledDir, "vam@a_@_b@code-review")); err != nil {
		t.Error("lost link", err)
	}
}

func TestGuessedLegacyNameIsNotRecordedAsVerified(t *testing.T) {
	l := newLibrary(t, twoSkills())
	cfg := l.config
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(cfg.Root, "a__@__b", "tdd")
	if err := os.MkdirAll(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, domain.SkillFile), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(cfg.Root, "a_@_b")
	if err := l.SetExpired("a_@_b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		l, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := l.Catalog()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		if got.Err != nil || len(got.Sources) != 1 || got.Sources[0].Repo != "a_/_b" || len(got.Sources[0].Skills) != 1 || !got.Sources[0].Skills[0].Expired {
			t.Fatalf("reinterpreted the legacy name or lost expiration: %+v", got)
		}
		if b, err := os.ReadFile(filepath.Join(legacy, "tdd", domain.SkillFile)); err != nil || string(b) != "mine" {
			t.Fatalf("legacy content: %q %v", b, err)
		}
		b, err := os.ReadFile(filepath.Join(legacy, ".source.json"))
		var metadata map[string]string
		if err != nil || json.Unmarshal(b, &metadata) != nil || metadata["address"] != "" || metadata["previousName"] != "a__@__b" {
			t.Fatalf("only the prior on-disk spelling can be recorded: %s %v", b, err)
		}
	}
}

func TestPartialSourceKeepsIdentityWhenLastLinkIsRemoved(t *testing.T) {
	for _, expire := range []bool{true, false} {
		t.Run(fmt.Sprintf("expire-%v", expire), func(t *testing.T) {
			const repo, source = "a_/_b", "a_@_b"
			l := newLibrary(t, twoSkills())
			if err := l.Install(t.Context(), repo, nil); err != nil {
				t.Fatal(err)
			}
			if err := l.SetEnabled(source, "tdd", true); err != nil {
				t.Fatal(err)
			}
			cfg := l.config
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(cfg.Root, source)
			if err := os.Remove(filepath.Join(dir, ".source.json")); err != nil {
				t.Fatal(err)
			}
			doc := filepath.Join(dir, "code-review", domain.SkillFile)
			if err := os.Remove(doc); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("missing", doc); err != nil {
				t.Fatal(err)
			}
			l, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if expire {
				err = l.SetExpired(source, "tdd", true)
			} else {
				err = l.SetEnabled(source, "tdd", false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(doc); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(doc, []byte("fixed"), 0600); err != nil {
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
				if got.Err != nil || len(got.Sources) != 1 || got.Sources[0].Repo != repo || len(got.Sources[0].Skills) != 2 || got.Sources[0].Skills[1].Expired != expire {
					t.Fatalf("lost identity or expiration: %+v", got)
				}
			}
		})
	}
}

func TestConflictingAddressCannotBeReplacedWhileRunning(t *testing.T) {
	for _, phase := range []string{"before", "during", "batch", "remove"} {
		t.Run(phase, func(t *testing.T) {
			installer := &recordingInstaller{fakeInstaller: twoSkills()}
			l := newLibrary(t, installer)
			if err := l.Install(t.Context(), "a_/_b", nil); err != nil {
				t.Fatal(err)
			}
			installer.addresses = nil
			dir := filepath.Join(l.config.Root, "a_@_b")
			marker := filepath.Join(dir, ".source.json")
			const conflict = `{"address":"a/b"}`
			change := func() {
				if err := os.WriteFile(marker, []byte(conflict), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if phase != "during" {
				change()
			}
			var err error
			switch phase {
			case "batch":
				got := batchResults(t, l.UpdateAll(t.Context(), nil))
				if len(got) != 1 {
					t.Fatalf("missing source result: %+v", got)
				}
				err = got[0].Err
			case "remove":
				err = l.Remove("a_@_b")
			default:
				err = l.UpdateSource(t.Context(), "a_@_b", func(progress domain.UpdateProgress) {
					if phase == "during" && progress.Stage == domain.ProgressMigrating {
						change()
					}
				}).Err
			}
			if err == nil {
				t.Error("accepted a conflicting address")
			}
			if phase != "during" && len(installer.addresses) != 0 {
				t.Errorf("downloaded despite conflict: %v", installer.addresses)
			}
			if got, err := os.ReadFile(marker); err != nil || string(got) != conflict {
				t.Fatalf("lost conflicting metadata: %q %v", got, err)
			}
			if catalog := l.Catalog(); catalog.Err == nil || len(catalog.Sources) != 1 || len(catalog.Sources[0].Skills) != 2 {
				t.Fatalf("unavailable address hid readable skills or lost warning: %+v", catalog)
			}
		})
	}
}

func TestLegacyURLMarkerUsesAddressEvidenceBeforeDirectorySpelling(t *testing.T) {
	const address = "https://archify.si/"
	for _, kind := range []string{"file", "empty directory", "local skills"} {
		t.Run(kind, func(t *testing.T) {
			l := newLibrary(t, twoSkills())
			for _, repo := range []string{address, "healthy/repo"} {
				if err := l.Install(t.Context(), repo, nil); err != nil {
					t.Fatal(err)
				}
			}
			legacy := fmt.Sprintf("url-%x", sha256.Sum256([]byte(address)))
			local := filepath.Join(l.config.Root, "archify.si")
			if err := os.Rename(local, filepath.Join(l.config.Root, legacy)); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "file":
				if err := os.WriteFile(local, []byte("mine"), 0600); err != nil {
					t.Fatal(err)
				}
			case "empty directory":
				if err := os.Mkdir(local, 0700); err != nil {
					t.Fatal(err)
				}
			case "local skills":
				if err := os.MkdirAll(filepath.Join(local, "docs"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(local, "docs", "SKILL.md"), []byte("mine"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Lstat(local)
			if err != nil {
				t.Fatal(err)
			}
			mark := func() {
				t.Helper()
				work, err := os.MkdirTemp(l.config.Root, swapPrefix)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(work, swapAddress), []byte(address), 0600); err != nil {
					t.Fatal(err)
				}
			}
			mark()
			if err := l.UpdateSource(t.Context(), "healthy@repo", nil).Err; err != nil {
				t.Error("blocked healthy source", err)
			}
			batch := l.UpdateAll(t.Context(), nil)
			if batch.ScanErr != nil || len(batch.Results) != 2 || batch.Results[0].Err != nil || batch.Results[1].Err != nil {
				t.Errorf("batch: %+v", batch)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			mark()
			l, err = New(l.config)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if after, err := os.Lstat(local); err != nil || !os.SameFile(before, after) {
				t.Errorf("changed unrelated item: %v", err)
			}
		})
	}
}
