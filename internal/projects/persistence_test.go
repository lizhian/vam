package projects_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/library"
	"github.com/lizhian/vam/internal/projects"
	"github.com/lizhian/vam/internal/skillinstall"
)

// Block only the projects.json rename. Output snapshots and project files
// remain writable, so an uncommitted intent would have real side effects.
func blockProjectSave(t *testing.T, cfg projects.Config) func() {
	t.Helper()
	path := filepath.Join(cfg.Root, "projects.json")
	err := os.Rename(path, path+".saved")
	hadFile := err == nil
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if hadFile {
			if err := os.Rename(path+".saved", path); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestFailedProjectSelectionCannotLeakIntoLaterSync(t *testing.T) {
	for _, op := range []string{"takeover", "snippet", "skill"} {
		t.Run(op, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "project")
			put(t, filepath.Join(path, "marker"), "mine")
			cfg := projects.Config{Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills"), Instructions: instructions.Config{Root: filepath.Join(root, "library"), Target: filepath.Join(root, "global", "AGENTS.md")}}
			put(t, filepath.Join(cfg.Skills, "src", "skill", "SKILL.md"), "skill")
			store, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "db"), Installer: skillinstall.Npx{}})
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			shared, err := instructions.Open(cfg.Instructions)
			if err != nil {
				t.Fatal(err)
			}
			id := shared.Data.Add("rule", "rule")
			if err := shared.Save(); err != nil {
				t.Fatal(err)
			}
			m, err := projects.Open(cfg, store)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := m.Observe(path)
			if err != nil {
				t.Fatal(err)
			}
			if op == "snippet" {
				if err := m.TakeoverSnippet(path, observed, id); err != nil {
					t.Fatal(err)
				}
			}
			before := m.Summary(path)
			restore := blockProjectSave(t, cfg)
			switch op {
			case "takeover":
				err = m.TakeoverSnippet(path, observed, id)
			case "snippet":
				err = m.SetSnippet(path, id, false)
			case "skill":
				err = m.SetSkill(path, "src", "skill", true)
			}
			if err == nil {
				t.Fatal("expected the save to fail")
			}
			if got := m.Summary(path); got != before {
				t.Errorf("in-memory choices changed: %+v, want %+v", got, before)
			}
			m.Sync()
			restore()
			if err := m.Sync()[path].Err(); err != nil {
				t.Fatal(err)
			}
			if err := m.SaveTempConversationDir("", projects.TempConversationDir{Name: "temp", Path: root}); err != nil {
				t.Fatal(err)
			}
			reopened, err := projects.Open(cfg, store)
			if err != nil {
				t.Fatal(err)
			}
			if got := reopened.Summary(path); got != before {
				t.Errorf("unrelated save published rejected intent: %+v, want %+v", got, before)
			}
			data, err := os.ReadFile(filepath.Join(path, "AGENTS.md"))
			if op == "snippet" {
				if err != nil || string(data) != "rule\n" {
					t.Errorf("lost selected snippet: %q, %v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Errorf("unexpected takeover: %q, %v", data, err)
			}
			if _, err := os.Lstat(filepath.Join(path, ".agents", "skills", "vam@src@skill")); !os.IsNotExist(err) {
				t.Errorf("unexpected skill link: %v", err)
			}
		})
	}
}

func TestPartialCatalogRevokesKnownExpirationButPreservesUnknownChoice(t *testing.T) {
	root := t.TempDir()
	cfg := projects.Config{Root: filepath.Join(root, "projects"), Skills: filepath.Join(root, "skills")}
	conf := library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "db"), Installer: skillinstall.Npx{}}
	project := filepath.Join(root, "repo")
	put(t, filepath.Join(project, "marker"), "mine")
	for _, name := range []string{"unknown", "expire", "stay"} {
		put(t, filepath.Join(cfg.Skills, "source", name, "SKILL.md"), "body")
	}
	l, err := library.New(conf)
	if err != nil {
		t.Fatal(err)
	}
	m, err := projects.Open(cfg, l)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"unknown", "expire", "stay"} {
		if err := m.SetSkill(project, "source", name, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(cfg.Skills, "source", "unknown", "SKILL.md")
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("SKILL.md", broken); err != nil {
		t.Fatal(err)
	}
	l, err = library.New(conf)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	m, err = projects.Open(cfg, l)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SetExpired("source", "expire", true); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync()[project].Err(); err == nil {
		t.Error("unresolved selection should be reported")
	}
	if got := m.Summary(project).Skills; got != 2 {
		t.Errorf("selected=%d, want exactly unknown and stay", got)
	}
	for _, name := range []string{"unknown", "expire", "stay"} {
		_, err := os.Lstat(filepath.Join(project, ".agents", "skills", "vam@source@"+name))
		if (name == "expire" && !os.IsNotExist(err)) || (name != "expire" && err != nil) {
			t.Errorf("unexpected link state for %s: %v", name, err)
		}
	}
	if err := m.SetSkill(project, "source", "stay", false); err != nil {
		t.Errorf("cannot turn off a known item: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(project, ".agents", "skills", "vam@source@stay")); !os.IsNotExist(err) {
		t.Errorf("known skill remained on: %v", err)
	}
}

func TestResolveDoesNotPublishStaleSharedContentOnReadError(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "repo")
	cfg := projects.Config{Root: filepath.Join(root, "projects"), Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}}
	target := filepath.Join(path, "AGENTS.md")
	put(t, target, "original")
	shared, err := instructions.Open(cfg.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	id := shared.Data.Add("rule", "old")
	if err := shared.Save(); err != nil {
		t.Fatal(err)
	}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	o, err := m.Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.TakeoverSnippet(path, o, id); err != nil {
		t.Fatal(err)
	}
	put(t, target, "external")
	if err := m.Sync()[path].Err(); err == nil {
		t.Fatal("missed external modification")
	}
	o, err = m.Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(cfg.Instructions.Root, "library.json"), "bad")
	if err := m.Resolve(path, o, true); err == nil {
		t.Fatal("used stale shared content")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "external" {
		t.Fatalf("overwrote external file: %q, %v", got, err)
	}
	shared.Data.Snippet(id).Body = "updated"
	if err := shared.Save(); err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve(path, o, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "original\n\nupdated\n" {
		t.Fatalf("wrong regenerated output: %q, %v", got, err)
	}
	view, err := m.View(path)
	if err != nil || len(view.Retained) != 2 || view.Retained[1].Body != "external" || view.Retained[1].Enabled {
		t.Fatalf("external record: %+v, %v", view, err)
	}
}

func TestSyncDistinguishesMissingSharedLibraryFromSavedEmptyLibrary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "project")
	cfg := projects.Config{Root: filepath.Join(root, "projects"), Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}}
	target := filepath.Join(path, "AGENTS.md")
	put(t, target, "original")
	shared, err := instructions.Open(cfg.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	id := shared.Data.Add("rule", "shared")
	if err := shared.Save(); err != nil {
		t.Fatal(err)
	}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	o, err := m.Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.TakeoverSnippet(path, o, id); err != nil {
		t.Fatal(err)
	}
	choices := filepath.Join(cfg.Root, "projects.json")
	before, err := os.Stat(choices)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Sync()[path].Err(); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(choices); err != nil || !os.SameFile(before, after) {
		t.Errorf("unchanged sync rewrote project choices: %v", err)
	}
	if err := os.Rename(cfg.Instructions.Root, cfg.Instructions.Root+"-offline"); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync()[path].Err(); err == nil {
		t.Error("missing shared library treated as an empty one")
	}
	if m.Summary(path).Snippets != 1 {
		t.Error("lost selection")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "original\n\nshared\n" {
		t.Errorf("changed project: %q, %v", got, err)
	}
	if err := os.Rename(cfg.Instructions.Root+"-offline", cfg.Instructions.Root); err != nil {
		t.Fatal(err)
	}
	shared.Data.Snippets = nil
	if err := shared.Save(); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync()[path].Err(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "original\n" {
		t.Errorf("saved deletion not applied: %q, %v", got, err)
	}
}

func TestEquivalentProjectPathsShareChoicesAndOutputIdentity(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "project")
	alias := path + string(filepath.Separator) + "."
	cfg := projects.Config{Root: filepath.Join(root, "data"), Instructions: instructions.Config{Root: filepath.Join(root, "shared")}}
	put(t, filepath.Join(path, "AGENTS.md"), "mine")
	lib, err := instructions.Open(cfg.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	id := lib.Data.Add("rule", "additional")
	if err := lib.Save(); err != nil {
		t.Fatal(err)
	}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := m.Observe(alias)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.TakeoverSnippet(alias, observed, id); err != nil {
		t.Fatal(err)
	}
	if m.Summary(path).Snippets != 1 {
		t.Error("selection stored under a second key")
	}
	m, err = projects.Open(cfg, nil)
	if err != nil {
		t.Fatal("saved an unreadable project configuration", err)
	}
	for _, p := range []string{path, alias} {
		v, err := m.View(p)
		if err != nil || !v.Initialized || len(v.Snippets) != 1 || !v.Snippets[0].Selected {
			t.Fatalf("wrong view for %s: %+v, %v", p, v, err)
		}
	}
	if err := m.SetSnippet(alias, id, false); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(path, "AGENTS.md"), "external")
	if err := m.Retry(path).Instructions; err == nil {
		t.Fatal("missed external edit")
	}
	observed, err = m.Observe(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve(alias, observed, true); err != nil {
		t.Fatal(err)
	}
	if outputs, err := os.ReadDir(filepath.Join(cfg.Root, "outputs")); err != nil || len(outputs) != 1 {
		t.Fatal("output split across different identities", outputs, err)
	}
}

func TestSkillReferenceSnapshotFields(t *testing.T) {
	ref := domain.SkillRef{Source: "owner@repo", Name: "tdd"}
	got, err := json.Marshal(ref)
	if err != nil || string(got) != `{"Source":"owner@repo","Name":"tdd"}` {
		t.Fatalf("changed v1 reference: %s, %v", got, err)
	}
}
