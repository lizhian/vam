package domain

import (
	"context"
	"errors"
	"testing"
)

// TestMemoryInstall checks that a repository becomes a source of its own.
func TestMemoryInstall(t *testing.T) {
	store := NewMemory()
	before := len(store.Catalog().Sources)

	if err := store.Install(context.Background(), " anthropics/skills ", nil); err != nil {
		t.Fatal(err)
	}
	sources := store.Catalog().Sources
	if len(sources) != before+1 {
		t.Fatalf("source count = %d, want %d", len(sources), before+1)
	}
	last := sources[len(sources)-1]
	if last.Repo != "anthropics/skills" || last.Label() != "anthropics/skills" {
		t.Fatalf("installed source = %+v, want the trimmed repository", last)
	}
	if last.Name != "anthropics@skills" {
		t.Fatalf("installed directory = %q, want the safe name", last.Name)
	}
	if last.InstalledAt.IsZero() {
		t.Fatal("the installed source has no installation time")
	}
}

// TestMemoryInstallRejects checks the ways installing fails.
func TestMemoryInstallRejects(t *testing.T) {
	store := NewMemory()
	if err := store.Install(context.Background(), "   ", nil); !errors.Is(err, ErrEmptyRepo) {
		t.Fatalf("installing an empty repository = %v, want ErrEmptyRepo", err)
	}
	if err := store.Install(context.Background(), "a/b/c", nil); !errors.Is(err, ErrBadRepo) {
		t.Fatalf("installing a path = %v, want ErrBadRepo", err)
	}
	if err := store.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Install(context.Background(), "a/b", nil); !errors.Is(err, ErrAlreadyInstalled) {
		t.Fatalf("installing the same repository twice = %v, want ErrAlreadyInstalled", err)
	}
}

// TestSourceMatch checks case-insensitive matching against source labels and skill names.
func TestSourceMatch(t *testing.T) {
	local := Source{Name: "开发", Skills: []Skill{{Name: "code-review"}, {Name: "tdd"}}}
	if !local.Match("") {
		t.Fatal("an empty query matched nothing")
	}
	if !local.Match("开发") {
		t.Fatal("local source label did not match")
	}

	repo := Source{
		Name: "DietrichGebert@ponytail",
		Repo: "DietrichGebert/ponytail",
		Skills: []Skill{
			{Name: "Convex Best Practices"},
			{Name: "tdd"},
		},
	}
	for _, query := range []string{"dietrichgebert", "PONYTAIL", "dietrichgebert/ponytail", "TDD", "convex", "BEST"} {
		if !repo.Match(query) {
			t.Fatalf("repo source did not match %q", query)
		}
	}
	for _, query := range []string{"dietrichgebert@ponytail", "@", "research"} {
		if repo.Match(query) {
			t.Fatalf("repo source unexpectedly matched %q", query)
		}
	}

	site := Source{Name: "archify.si", Repo: "https://archify.si", Skills: []Skill{{Name: "archify"}}}
	for _, query := range []string{"HTTPS://ARCHIFY", "archify.si"} {
		if !site.Match(query) {
			t.Fatalf("url source did not match %q", query)
		}
	}
}

func TestMemoryCatalogIsDetachedAndCannotAuthorizeProjectCleanup(t *testing.T) {
	store := NewMemory()
	snapshot := store.Catalog()
	if !errors.Is(snapshot.Err, ErrLibraryUnavailable) {
		t.Fatalf("fallback presented as installed skills: %v", snapshot.Err)
	}
	first, skill := snapshot.Sources[0].Name, snapshot.Sources[0].Skills[0].Name
	snapshot.Sources[0].Name = "changed by view"
	snapshot.Sources[0].Skills[0].Name = "changed by view"
	if err := store.SetEnabled(first, skill, true); err != nil {
		t.Fatal(err)
	}
	if snapshot.Sources[0].Skills[0].Enabled {
		t.Fatal("previous snapshot changed during edit")
	}
	if err := store.CanEnable(first, skill); !errors.Is(err, ErrLibraryUnavailable) {
		t.Fatalf("sample authorized a real symlink: %v", err)
	}
}

func TestMemoryInstallAllowsReadingTheResultFromProgress(t *testing.T) {
	store := NewMemory()
	done := false
	if err := store.Install(t.Context(), "owner/repo", func(stage Progress) {
		if stage == ProgressDone {
			list := store.Catalog().Sources
			done = list[len(list)-1].Name == "owner@repo"
		}
	}); err != nil || !done {
		t.Fatalf("install did not publish the completed result: %v", err)
	}
}
