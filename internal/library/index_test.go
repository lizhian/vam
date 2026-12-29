package library

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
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
