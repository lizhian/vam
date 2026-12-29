package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
)

func TestExpiredSkillStaysDisabledAcrossUpdatesAndReopening(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetEnabled("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(l.config.EnabledDir, "vam@a@b@tdd")); !os.IsNotExist(err) {
		t.Fatal("expiration left enabled link")
	}
	if err := l.SetEnabled("a@b", "tdd", true); !errors.Is(err, domain.ErrExpired) {
		t.Fatalf("enable expired = %v", err)
	}
	if err := l.SetEnabled("a@b", "", true); err != nil {
		t.Fatal(err)
	}
	skills := l.Catalog().Sources[0].Skills
	if !skills[0].Enabled || skills[1].Enabled || !skills[1].Expired {
		t.Fatalf("bulk state = %+v", skills)
	}
	results := batchResults(t, l.UpdateAll(context.Background(), nil))
	if results[0].Err != nil {
		t.Fatal(results[0].Err)
	}
	reopened, err := New(l.config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	skills = reopened.Catalog().Sources[0].Skills
	if !skills[1].Expired || skills[1].Enabled {
		t.Fatalf("reopened state = %+v", skills)
	}
	if err := reopened.SetExpired("a@b", "tdd", false); err != nil {
		t.Fatal(err)
	}
	if skills := reopened.Catalog().Sources[0].Skills; skills[1].Enabled || skills[1].Expired {
		t.Fatalf("clearing mark enabled the skill: %+v", skills)
	}
	if err := reopened.SetEnabled("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
}

func TestExpirationConflictKeepsOriginalAndDoesNotMarkExpired(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.config.EnabledDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.config.EnabledDir, "vam@a@b@tdd")
	if err := os.WriteFile(link, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a@b", "tdd", true); err == nil {
		t.Fatal("conflict not reported")
	}
	if data, err := os.ReadFile(link); err != nil || string(data) != "mine" {
		t.Fatal("original changed")
	}
	if l.Catalog().Sources[0].Skills[1].Expired {
		t.Fatal("failed expiration persisted a mark")
	}
}

func TestVersionOneDatabaseUpgradesWithoutLosingExpirationOnRebuild(t *testing.T) {
	dir := t.TempDir()
	config := Config{Root: filepath.Join(dir, "skills"), Tmp: filepath.Join(dir, "tmp"), DBPath: filepath.Join(dir, "db.sqlite"), EnabledDir: filepath.Join(dir, "enabled"), Installer: twoSkills()}
	db, err := sql.Open("sqlite", config.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	l, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	l.rebuild()
	if !l.Catalog().Sources[0].Skills[1].Expired {
		t.Fatal("index rebuild lost expiration")
	}
}

func TestSourceIdentityCannotBeChangedByFilesystemAliases(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("a@b", "tdd", true); err != nil {
		t.Fatal(err)
	}
	if err := l.SetEnabled("A@B", "tdd", true); err == nil {
		t.Error("enabled an expired skill via a case variant")
	}
	if err := l.SetExpired("A@B", "code-review", true); err == nil {
		t.Error("wrote metadata under an alias")
	}
	if err := l.UpdateSource(t.Context(), "A@B", nil).Err; err == nil {
		t.Error("updated a different directory name")
	}
	if err := l.Remove("A@B"); err == nil {
		t.Error("removed real source through an alias")
	}
	if _, err := os.Stat(filepath.Join(l.config.Root, "a@b", "tdd", "SKILL.md")); err != nil {
		t.Error("lost original", err)
	}
}

func TestAddressConflictAllowsRevokingOneOfSeveralCurrentLinks(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a_/_b", nil); err != nil {
		t.Fatal(err)
	}
	const name = "a_@_b"
	if err := l.SetEnabled(name, "", true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(l.config.Root, name, ".source.json")
	const conflict = `{"address":"a/b"}`
	if err := os.WriteFile(path, []byte(conflict), 0600); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(l.config.Root, name, "broken", "SKILL.md")
	if err := os.MkdirAll(broken, 0700); err != nil {
		t.Fatal(err)
	}
	if got := l.Catalog(); got.Err == nil || len(got.Sources) != 1 || len(got.Sources[0].Skills) != 2 {
		t.Fatalf("partial list lost working entries: %+v", got)
	}
	if err := l.SetExpired(name, "tdd", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(l.config.EnabledDir, "vam@a_@_b@tdd")); !os.IsNotExist(err) {
		t.Error("expired link remains", err)
	}
	if err := l.SetEnabled(name, "code-review", false); err == nil {
		t.Error("lost last current name evidence")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != conflict {
		t.Errorf("overwrote conflict: %q %v", b, err)
	}
}
