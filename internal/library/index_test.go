package library

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMigrationRollsBackSchemaAndVersionTogether(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Make the second statement in migration 1 fail.
	if _, err := db.Exec("CREATE TABLE skills (original TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err == nil {
		t.Fatal("expected a conflicting schema")
	}
	var version, created int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'skill_sources'").Scan(&created); err != nil {
		t.Fatal(err)
	}
	if version != 0 || created != 0 {
		t.Fatalf("partial migration at version %d: skill_sources count = %d", version, created)
	}
	if _, err := db.Exec("DROP TABLE skills"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatalf("could not retry after conflict resolved: %v", err)
	}
}

func TestFailedRebuildDoesNotServeThePreviousIndex(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.Exec("CREATE TRIGGER reject_index BEFORE DELETE ON skills BEGIN SELECT RAISE(ABORT,'read only'); END"); err != nil {
		t.Fatal(err)
	}
	if err := l.Install(t.Context(), "c/d", nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		catalog := l.Catalog()
		if catalog.Err != nil || len(catalog.Sources) != 2 || catalog.Sources[1].Repo != "c/d" || !catalog.Sources[0].Skills[1].Expired {
			t.Fatalf("stale index or lost user metadata after failed rebuild: %+v", catalog)
		}
	}
	if _, err := l.db.Exec("DROP TRIGGER reject_index"); err != nil {
		t.Fatal(err)
	}
	if err := l.Remove("c@d"); err != nil {
		t.Fatal(err)
	}
	if catalog := l.Catalog(); catalog.Err != nil || len(catalog.Sources) != 1 || !catalog.Sources[0].Skills[1].Expired {
		t.Fatalf("index did not recover: %+v", catalog)
	}
}

func BenchmarkCatalog(b *testing.B) {
	dir := b.TempDir()
	root := filepath.Join(dir, "skills")
	for i := range 250 {
		skill := filepath.Join(root, "owner@repo", fmt.Sprintf("skill-%03d", i))
		if err := os.MkdirAll(skill, 0o700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), nil, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	l, err := New(Config{Root: root, EnabledDir: filepath.Join(dir, "enabled"), Tmp: filepath.Join(dir, "tmp"), DBPath: filepath.Join(dir, "index.db"), Installer: twoSkills()})
	if err != nil {
		b.Fatal(err)
	}
	defer l.Close()
	b.ReportAllocs()
	for b.Loop() {
		if got := l.Catalog(); got.Err != nil || len(got.Sources) != 1 || len(got.Sources[0].Skills) != 250 {
			b.Fatal("incomplete catalog")
		}
	}
}

func TestMigrationRejectsUnknownVersionsWithoutRewritingThem(t *testing.T) {
	for _, version := range []int{-1, len(migrations) + 1} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "index.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
				t.Fatal(err)
			}
			if err := migrate(db); err == nil {
				t.Fatal("accepted unsupported version")
			}
			var got int
			if err := db.QueryRow("PRAGMA user_version").Scan(&got); err != nil || got != version {
				t.Fatalf("changed version: %d, %v", got, err)
			}
		})
	}
}

func TestIncompleteScanCannotPublishAnEmptyCatalog(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	saved := l.config.Root + "-offline"
	if err := os.Rename(l.config.Root, saved); err != nil {
		t.Fatal(err)
	}
	l.rebuild()
	if got := l.Catalog(); got.Err == nil {
		t.Fatalf("missing directory is not an authoritative empty library: %+v", got)
	}
	if err := os.Rename(saved, l.config.Root); err != nil {
		t.Fatal(err)
	}
	if got := l.Catalog(); got.Err != nil || len(got.Sources) != 1 || got.Sources[0].Repo != "a/b" {
		t.Fatalf("did not recover after directory returned: %+v", got)
	}
}

func TestUnreadableSourceCannotBeReplacedOrHideOtherSources(t *testing.T) {
	l := newLibrary(t, twoSkills())
	for _, repo := range []string{"a/b", "c/d"} {
		if err := l.Install(t.Context(), repo, nil); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(l.config.Root, "a@b", "tdd", "SKILL.md")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	// A loop reliably produces a read error even for a privileged test process.
	if err := os.Symlink("SKILL.md", file); err != nil {
		t.Fatal(err)
	}
	l.rebuild()
	catalog := l.Catalog()
	if catalog.Err == nil || len(catalog.Sources) != 2 || catalog.Sources[1].Name != "c@d" || len(catalog.Sources[0].Skills) != 1 || catalog.Sources[0].Skills[0].Name != "code-review" {
		t.Errorf("partial listing must report the error and keep readable sources: %+v", catalog)
	}
	if err := l.UpdateSource(t.Context(), "a@b", nil).Err; err == nil {
		t.Fatal("replaced unreadable source")
	}
	if err := l.SetEnabled("c@d", "tdd", true); err != nil {
		t.Fatalf("unrelated source blocked: %v", err)
	}
	results := batchResults(t, l.UpdateAll(t.Context(), nil))
	if len(results) != 2 || results[0].Source != "a/b" || results[0].Err == nil || results[1].Source != "c/d" || results[1].Err != nil {
		t.Fatalf("batch must report the scan failure and update the readable source: %+v", results)
	}
	if err := l.Remove("a@b"); err == nil {
		t.Fatal("removed unreadable source")
	}
	if _, err := os.Readlink(file); err != nil {
		t.Fatal("damaged source lost", err)
	}
}

func TestStartupDoesNotReplaceMissingPopulatedRootWithEmptyIndex(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	cfg := l.config
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	offline := cfg.Root + "-offline"
	if err := os.Rename(cfg.Root, offline); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if reopened, err := New(cfg); err == nil {
			reopened.Close()
			t.Fatal("accepted an empty replacement for a missing populated root")
		}
		if _, err := os.Lstat(cfg.Root); !os.IsNotExist(err) {
			t.Fatalf("created missing root: %v", err)
		}
	}
	if err := os.Rename(offline, cfg.Root); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := reopened.Catalog(); got.Err != nil || len(got.Sources) != 1 || !got.Sources[0].Skills[1].Expired {
		t.Fatalf("restored catalog: %+v", got)
	}
}

func TestIndexPathIsAFilenameNotDriverOptions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("question mark is not valid in Windows filenames")
	}
	root := t.TempDir()
	cfg := Config{Root: filepath.Join(root, "library"), Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index?mode=memory"), Installer: twoSkills()}
	l, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfg.DBPath); err != nil {
		t.Error("ignored literal filename", err)
	}
	if _, err := os.Stat(filepath.Join(root, "index")); !os.IsNotExist(err) {
		t.Fatal("created a database under a different path")
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if expired, err := reopened.expired("a@b", "tdd"); err != nil || !expired {
		t.Error("lost authoritative expiration flag", err)
	}
}

func TestMixedInvalidEntriesDoNotHideValidSkills(t *testing.T) {
	l := newLibrary(t, twoSkills())
	for _, address := range []string{"a/b", "healthy/repo"} {
		if err := l.Install(t.Context(), address, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(l.config.Root, "a@b")
	if err := os.Rename(filepath.Join(dir, "code-review"), filepath.Join(dir, "bad@name")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "broken", "SKILL.md"), 0700); err != nil {
		t.Fatal(err)
	}
	l, err := New(l.config)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := l.Catalog()
	if got.Err == nil || len(got.Sources) != 2 || len(got.Sources[0].Skills) != 1 || got.Sources[0].Skills[0].Name != "tdd" {
		t.Fatalf("mixed scan: %+v", got)
	}
	if err := l.SetEnabled("a@b", "tdd", true); err != nil {
		t.Error(err)
	}
	if err := l.UpdateSource(t.Context(), "healthy@repo", nil).Err; err != nil {
		t.Fatal(err)
	}
}
