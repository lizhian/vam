package instructions

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMissingSnapshotVersionNeverClaimsOutput(t *testing.T) {
	for _, body := range []string{"null", "{}", `{"snippets":[{"id":"a","body":"keep"}]}`, `{"version":null}`} {
		t.Run(body, func(t *testing.T) {
			s := fixture(t)
			if err := os.MkdirAll(s.Config.Root, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.Config.path(), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			broken, err := Open(s.Config)
			if err == nil || broken.Initialize() == nil || broken.Save() == nil {
				t.Error("accepted an unversioned snapshot")
			}
			if got, err := os.ReadFile(s.Config.path()); err != nil || string(got) != body {
				t.Errorf("overwrote source: %q, %v", got, err)
			}
			if _, err := os.Lstat(s.Config.Target); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("claimed target: %v", err)
			}
		})
	}
}

func TestFailedInitializationKeepsOriginalDraft(t *testing.T) {
	s := fixture(t)
	id := s.Data.Add("draft", "keep")
	if err := os.MkdirAll(s.Config.path(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Initialize(); err == nil {
		t.Fatal("expected a save failure")
	}
	if s.Data.Initialized || s.Data.Snippet(id) == nil {
		t.Fatal("initialization discarded the previous snapshot")
	}
}

func TestRetryAfterFailedResolutionImportsOnlyOnce(t *testing.T) {
	s := fixture(t)
	if err := s.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Config.Target, []byte("external"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAndGenerate(); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	observed, err := s.Observe()
	if err != nil {
		t.Fatal(err)
	}
	root := s.Config.Root
	s.Config.Root = filepath.Join(s.Config.path(), "invalid")
	if _, err := s.Resolve(observed, true); err == nil {
		t.Fatal("expected failure")
	}
	if !s.Data.Paused || len(s.Data.Snippets) != 0 || output(t, s) != "external" {
		t.Error("failed resolution changed the snapshot or target")
	}
	s.Config.Root = root
	if _, err := s.Resolve(observed, true); err != nil {
		t.Fatal(err)
	}
	if len(s.Data.Snippets) != 1 || s.Data.Snippets[0].Enabled || s.Data.Snippets[0].Body != "external" {
		t.Fatalf("repeated import: %+v", s.Data.Snippets)
	}
}

func TestUnchangedGenerationDoesNotRewriteEitherFile(t *testing.T) {
	s := fixture(t)
	if err := s.Initialize(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{s.Config.path(), s.Config.Target} {
		before, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(s.Config)
		if err != nil {
			t.Fatal(err)
		}
		if err := reopened.Initialize(); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(name)
		if err != nil || !os.SameFile(before, after) {
			t.Errorf("rewrote unchanged file %s: %v", name, err)
		}
	}
}

func TestConfirmedClaimBindsTheExactVersionAndWaitsForSelections(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(filepath.Dir(s.Config.Target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Config.Target, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := s.Observe()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Config.Target, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimConfirmed(first); !errors.Is(err, ErrConflict) || s.Data.Initialized {
		t.Fatal("accepted stale confirmation", err)
	}
	current, err := s.Observe()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimConfirmed(current); err != nil {
		t.Fatal(err)
	}
	if got := output(t, s); got != "second" {
		t.Fatalf("published an intermediate output: %q", got)
	}
	s.Data.Enable(s.Data.Add("extra", "extra"), true)
	if saved, err := s.SaveAndGenerate(); err != nil || !saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	if got := output(t, s); got != "second\n\nextra\n" {
		t.Fatalf("combined output: %q", got)
	}
}

func TestResolutionCannotClaimAnUninitializedFile(t *testing.T) {
	s := fixture(t)
	observed, err := s.Observe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(observed, false); err == nil {
		t.Error("unexpected successful resolution")
	}
	if _, err := os.Stat(s.Config.Target); !os.IsNotExist(err) {
		t.Errorf("wrote an unclaimed target: %v", err)
	}
}

func TestProjectGenerationNeverRecreatesAnOfflineRoot(t *testing.T) {
	s := fixture(t)
	s.Config.RequireTargetDir = true
	dir := filepath.Dir(s.Config.Target)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	observed, err := s.Observe()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimConfirmed(observed); err != nil {
		t.Fatal(err)
	}
	s.Data.Enable(s.Data.Add("shared", "body"), true)
	if err := os.Rename(dir, dir+"-offline"); err != nil {
		t.Fatal(err)
	}
	if saved, err := s.SaveAndGenerate(); !saved || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("saved=%v, err=%v", saved, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("recreated the project")
	}
	if err := os.Rename(dir+"-offline", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAndGenerate(); err != nil || output(t, s) != "body\n" {
		t.Fatal("retry failed", err)
	}
}
