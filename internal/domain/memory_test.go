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
