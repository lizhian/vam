package projects_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/library"
	"github.com/lizhian/vam/internal/projects"
	"github.com/lizhian/vam/internal/skillinstall"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestProjectSkillAdditionInheritanceAndExpiration(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	config := projects.Config{Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills")}
	put(t, filepath.Join(config.Skills, "source", "review", "SKILL.md"), "# Review")
	store, err := library.New(library.Config{Root: config.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index.db"), EnabledDir: filepath.Join(root, "global"), Installer: skillinstall.Npx{}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m, err := projects.Open(config, store)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SetSkill(project, "source", "review", true); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(project, ".agents", "skills", "vam@source@review")
	if b, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(b) != "# Review" {
		t.Fatalf("link %s %v", b, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if v, err := m.View(project); err != nil || len(v.Skills) != 1 || !v.Skills[0].Added() || v.Skills[0].Enabled {
		t.Fatalf("missing link must not erase the project choice: %+v %v", v, err)
	}
	m.Sync()
	store.SetEnabled("source", "review", true)
	m.Sync()
	if _, err = os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("global skill duplicated")
	}
	if v, err := m.View(project); err != nil || len(v.Skills) != 1 || !v.Skills[0].Selected || !v.Skills[0].Global || v.Skills[0].Added() || !v.Skills[0].Enabled {
		t.Fatalf("inherited skill must keep the project choice: %+v %v", v, err)
	}
	store.SetEnabled("source", "review", false)
	m.Sync()
	if _, err = os.Stat(link); err != nil {
		t.Fatal("lost project selection", err)
	}
	store.SetExpired("source", "review", true)
	m.Sync()
	store.SetExpired("source", "review", false)
	m.Sync()
	if _, err = os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("expiration re-enabled project")
	}
	m, err = projects.Open(config, store)
	if err != nil {
		t.Fatal(err)
	}
	v, err := m.View(project)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Skills) != 1 || v.Skills[0].Enabled {
		t.Fatalf("view %+v", v)
	}
}

func TestDisablingProjectSkillRemovesLinkAndPreservesConflicts(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills")}
	put(t, filepath.Join(cfg.Skills, "source", "review", "SKILL.md"), "# Review")
	store, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index"), EnabledDir: filepath.Join(root, "global"), Installer: skillinstall.Npx{}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m, err := projects.Open(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SetSkill(project, "source", "review", true); err != nil {
		t.Fatal(err)
	}
	if err = m.SetSkill(project, "source", "review", false); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(project, ".agents", "skills", "vam@source@review")
	if _, err = os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("disabled link remains")
	}
	put(t, link, "mine")
	if err = m.SetSkill(project, "source", "review", true); err == nil {
		t.Fatal("conflict accepted")
	}
	if b, _ := os.ReadFile(link); string(b) != "mine" {
		t.Fatal("conflict overwritten")
	}
}

func TestProjectInstructionsRequireTakeoverAndProtectExternalEdits(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	library, err := instructions.Open(shared)
	if err != nil {
		t.Fatal(err)
	}
	library.Initialize()
	id := library.Data.Add("One", "# Shared")
	library.Save()
	cfg := projects.Config{Root: filepath.Join(root, "data"), Instructions: shared}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(project, "AGENTS.md")
	put(t, target, "# Original")
	if err = m.SetSnippet(project, id, true); !errors.Is(err, projects.ErrTakeover) {
		t.Fatalf("no confirmation: %v", err)
	}
	if b, _ := os.ReadFile(target); string(b) != "# Original" {
		t.Fatal("unconfirmed write")
	}
	observation, err := m.Observe(project)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Takeover(project, observation); err != nil {
		t.Fatal(err)
	}
	if err = m.SetSnippet(project, id, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "# Original\n\n# Shared\n" {
		t.Fatalf("output %q", b)
	}
	library.Data.Enable(id, true)
	library.Save()
	if err = m.Sync()[project].Err(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "# Original\n" {
		t.Fatalf("global duplicated %q", b)
	}
	if v, err := m.View(project); err != nil || len(v.Snippets) != 1 || !v.Snippets[0].Selected || !v.Snippets[0].Global || v.Snippets[0].Added() || !v.Snippets[0].Enabled {
		t.Fatalf("inherited snippet must keep the project choice: %+v %v", v, err)
	}
	library.Data.Enable(id, false)
	library.Save()
	m.Sync()
	put(t, target, "# External")
	if err = m.Sync()[project].Err(); !errors.Is(err, instructions.ErrConflict) {
		t.Fatalf("external overwrite: %v", err)
	}
	observation, _ = m.Observe(project)
	put(t, target, "# New External")
	if err = m.Resolve(project, observation, true); !errors.Is(err, instructions.ErrConflict) {
		t.Fatal("stale resolution accepted")
	}
	observation, _ = m.Observe(project)
	if err = m.Resolve(project, observation, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "# Original\n\n# Shared\n" {
		t.Fatalf("resolution %q", b)
	}
	m, err = projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Sync()[project].Err(); err != nil {
		t.Fatal(err)
	}
}

func TestUnavailableProjectIsNotRecreatedAndOtherProjectsUpdate(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	os.Mkdir(a, 0700)
	os.Mkdir(b, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}}
	lib, _ := instructions.Open(cfg.Instructions)
	lib.Initialize()
	id := lib.Data.Add("one", "One")
	lib.Save()
	m, _ := projects.Open(cfg, nil)
	for _, path := range []string{a, b} {
		o, _ := m.Observe(path)
		if err := m.Takeover(path, o); err != nil {
			t.Fatal(err)
		}
		if err := m.SetSnippet(path, id, true); err != nil {
			t.Fatal(err)
		}
	}
	os.RemoveAll(a)
	lib.Data.Snippet(id).Body = "Two"
	lib.Save()
	results := m.Sync()
	if results[a].Err() == nil || results[b].Err() != nil {
		t.Fatalf("results %v", results)
	}
	if _, err := os.Stat(a); !os.IsNotExist(err) {
		t.Fatal("recreated missing root")
	}
	if data, _ := os.ReadFile(filepath.Join(b, "AGENTS.md")); string(data) != "Two\n" {
		t.Fatalf("other project not updated %q", data)
	}
}

func TestExpirationWhileProjectMissingNeverRestoresSelection(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills")}
	put(t, filepath.Join(cfg.Skills, "source", "review", "SKILL.md"), "# Review")
	lib, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index"), EnabledDir: filepath.Join(root, "global"), Installer: skillinstall.Npx{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	m, _ := projects.Open(cfg, lib)
	if err = m.SetSkill(project, "source", "review", true); err != nil {
		t.Fatal(err)
	}
	moved := project + "-offline"
	os.Rename(project, moved)
	lib.SetExpired("source", "review", true)
	m.Sync()
	lib.SetExpired("source", "review", false)
	os.Rename(moved, project)
	m.Sync()
	v, _ := m.View(project)
	if v.Skills[0].Enabled {
		t.Fatal("expiration during outage restored selection")
	}
	if _, err = os.Lstat(filepath.Join(project, ".agents", "skills", "vam@source@review")); !os.IsNotExist(err) {
		t.Fatal("pending cleanup not applied")
	}
}

func TestSkillDirectoriesCannotRedirectWritesOutsideProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	outside := filepath.Join(root, "outside")
	os.Mkdir(project, 0700)
	os.Mkdir(outside, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills")}
	put(t, filepath.Join(cfg.Skills, "source", "review", "SKILL.md"), "# Review")
	lib, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index"), EnabledDir: filepath.Join(root, "global"), Installer: skillinstall.Npx{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	if err = os.Symlink(outside, filepath.Join(project, ".agents")); err != nil {
		t.Fatal(err)
	}
	m, _ := projects.Open(cfg, lib)
	if err = m.SetSkill(project, "source", "review", true); err == nil {
		t.Fatal("followed external directory symlink")
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatal("wrote outside project")
	}
}

func TestDiscoveryReportsBrokenSourceAndKeepsOtherTools(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi"), Codex: filepath.Join(root, "codex")}
	put(t, filepath.Join(cfg.Codex, ".codex-global-state.json"), "broken")
	header, _ := json.Marshal(map[string]string{"cwd": project})
	put(t, filepath.Join(cfg.Pi, "sessions", "x", "one.jsonl"), string(header))
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := m.Discover()
	if err == nil || len(list) != 1 || list[0].Path != project {
		t.Fatalf("list=%v err=%v", list, err)
	}
}
func TestCorruptMetadataNeverOverwritesProjectFiles(t *testing.T) {
	root := t.TempDir()
	cfg := projects.Config{Root: filepath.Join(root, "data")}
	put(t, filepath.Join(cfg.Root, "projects.json"), "broken")
	if _, err := projects.Open(cfg, nil); err == nil {
		t.Fatal("accepted corrupt config")
	}
	if b, _ := os.ReadFile(filepath.Join(cfg.Root, "projects.json")); string(b) != "broken" {
		t.Fatal("replaced corrupt config")
	}
}
func TestSharedInstructionsReorderRemoveAndRestart(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}}
	lib, _ := instructions.Open(cfg.Instructions)
	lib.Initialize()
	a := lib.Data.Add("A", "Alpha")
	b := lib.Data.Add("B", "Beta")
	lib.Save()
	m, _ := projects.Open(cfg, nil)
	o, _ := m.Observe(project)
	m.Takeover(project, o)
	m.SetSnippet(project, b, true)
	m.SetSnippet(project, a, true)
	lib.Data.Move(b, a)
	lib.Save()
	m.Sync()
	if data, _ := os.ReadFile(filepath.Join(project, "AGENTS.md")); string(data) != "Beta\n\nAlpha\n" {
		t.Fatalf("order %q", data)
	}
	lib.Data.Snippets = nil
	lib.Save()
	m.Sync()
	if data, _ := os.ReadFile(filepath.Join(project, "AGENTS.md")); len(data) != 0 {
		t.Fatalf("removed snippets still output %q", data)
	}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Sync()[project].Err(); err != nil {
		t.Fatal(err)
	}
}

func TestProjectEnableFailsWhenExpirationMetadataUnavailable(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills")}
	put(t, filepath.Join(cfg.Skills, "source", "review", "SKILL.md"), "# Review")
	lib, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: root, EnabledDir: filepath.Join(root, "global"), Installer: skillinstall.Npx{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	m, _ := projects.Open(cfg, lib)
	if err = m.SetSkill(project, "source", "review", true); err == nil {
		t.Fatal("enabled without expiration metadata")
	}
	if _, err = os.Lstat(filepath.Join(project, ".agents", "skills", "vam@source@review")); !os.IsNotExist(err) {
		t.Fatal("created unchecked link")
	}
}

func TestIncompleteMetadataRejectedWithoutReplacement(t *testing.T) {
	for _, body := range []string{"{}", "null", `{"projects":{}}`, `{"version":1}`} {
		t.Run(body, func(t *testing.T) {
			cfg := projects.Config{Root: t.TempDir()}
			put(t, filepath.Join(cfg.Root, "projects.json"), body)
			if _, err := projects.Open(cfg, nil); err == nil {
				t.Fatal("accepted incomplete config")
			}
			if b, _ := os.ReadFile(filepath.Join(cfg.Root, "projects.json")); string(b) != body {
				t.Fatal("overwrote config")
			}
		})
	}
}

func TestConfirmedSnippetIntentSurvivesTakeoverWriteFailure(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}}
	lib, _ := instructions.Open(cfg.Instructions)
	lib.Initialize()
	id := lib.Data.Add("One", "One")
	lib.Save()
	m, _ := projects.Open(cfg, nil)
	o, _ := m.Observe(project)
	// A directory replacing the absent file makes takeover fail safely.
	os.Mkdir(filepath.Join(project, "AGENTS.md"), 0700)
	if err := m.TakeoverSnippet(project, o, id); err == nil {
		t.Fatal("expected takeover failure")
	}
	os.Remove(filepath.Join(project, "AGENTS.md"))
	// Stale confirmation must not have saved an intent.
	v, _ := m.View(project)
	if v.Initialized {
		t.Fatal("accepted stale confirmation")
	}
	o, _ = m.Observe(project)
	if err := m.TakeoverSnippet(project, o, id); err != nil {
		t.Fatal(err)
	}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Sync()[project].Err(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(project, "AGENTS.md")); string(b) != "One\n" {
		t.Fatalf("lost confirmation intent %q", b)
	}
}

func TestDiscoverMergesToolsAndDoesNotWriteProjects(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	worktree := filepath.Join(root, "worktree")
	for _, p := range []string{project, worktree} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := projects.Config{Root: filepath.Join(root, "data"), Codex: filepath.Join(root, "codex"), Pi: filepath.Join(root, "pi")}
	b, _ := json.Marshal(map[string]any{"local-projects": map[string]any{"one": map[string]any{"rootPaths": []string{project, worktree, filepath.Join(root, "missing")}}}})
	put(t, filepath.Join(config.Codex, ".codex-global-state.json"), string(b))
	header, _ := json.Marshal(map[string]string{"type": "session", "cwd": project})
	put(t, filepath.Join(config.Pi, "sessions", "encoded-name-is-not-the-path", "one.jsonl"), string(header)+`
not parsed conversation content
`)
	m, err := projects.Open(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := m.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Path != project || len(list[0].Tools) != 2 || list[1].Path != worktree {
		t.Fatalf("projects = %+v", list)
	}
	for _, p := range []string{project, worktree} {
		entries, _ := os.ReadDir(p)
		if len(entries) != 0 {
			t.Fatalf("discovery wrote %s", p)
		}
	}
	if _, err := os.Stat(config.Root); !os.IsNotExist(err) {
		t.Fatal("read-only discovery created metadata")
	}
}

func TestSyncRewritesLegacyProjectLinksAfterOfflineMigration(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	oldSkills := filepath.Join(root, "legacy", "skills")
	newSkills := filepath.Join(root, "vam", "skills")
	cfg := projects.Config{
		Root:         filepath.Join(root, "vam", "projects"),
		Skills:       newSkills,
		LegacySkills: oldSkills,
	}

	put(t, filepath.Join(newSkills, "source", "review", "SKILL.md"), "# Review")
	put(t, filepath.Join(newSkills, "source", "old", "SKILL.md"), "# Old")
	put(t, filepath.Join(newSkills, "source", "conflict", "SKILL.md"), "# Conflict")

	store, err := library.New(library.Config{
		Root:       cfg.Skills,
		Tmp:        filepath.Join(root, "tmp"),
		DBPath:     filepath.Join(root, "index.db"),
		EnabledDir: filepath.Join(root, "global"),
		Installer:  skillinstall.Npx{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Seed metadata as it looked before data directory migration while the project was offline.
	snap := map[string]any{
		"version": 1,
		"projects": map[string]any{
			project: map[string]any{
				"skills": []map[string]string{
					{"Source": "source", "Name": "review"},
					{"Source": "source", "Name": "old"},
					{"Source": "source", "Name": "conflict"},
				},
				"managed": []map[string]string{
					{"Source": "source", "Name": "review"},
					{"Source": "source", "Name": "old"},
					{"Source": "source", "Name": "conflict"},
				},
			},
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(cfg.Root, "projects.json"), string(raw))

	if err := store.SetExpired("source", "old", true); err != nil {
		t.Fatal(err)
	}

	m, err := projects.Open(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	// First sync while project is still offline: must not create the project directory.
	if res := m.Sync(); res[project].Err() == nil {
		t.Fatal("expected error syncing offline project")
	}
	if _, err := os.Lstat(project); !os.IsNotExist(err) {
		t.Fatalf("offline sync created project directory: %v", err)
	}

	// Project comes back online with legacy symlinks and one conflicting file.
	projSkills := filepath.Join(project, ".agents", "skills")
	if err := os.MkdirAll(projSkills, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(oldSkills, "source", "review"), filepath.Join(projSkills, "vam@source@review")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(oldSkills, "source", "old"), filepath.Join(projSkills, "vam@source@old")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(projSkills, "vam@source@conflict"), "mine")

	res := m.Sync()
	if res[project].Err() == nil {
		t.Fatal("expected conflict error for vam@source@conflict, got nil")
	}

	reviewLink := filepath.Join(projSkills, "vam@source@review")
	gotTarget, err := os.Readlink(reviewLink)
	if err != nil || gotTarget != filepath.Join(newSkills, "source", "review") {
		t.Fatalf("review link = %q, %v; want %q", gotTarget, err, filepath.Join(newSkills, "source", "review"))
	}
	if data, err := os.ReadFile(filepath.Join(reviewLink, "SKILL.md")); err != nil || string(data) != "# Review" {
		t.Fatalf("review content = %q, %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(projSkills, "vam@source@old")); !os.IsNotExist(err) {
		t.Fatalf("expired legacy link was not removed: err=%v", err)
	}
	if data, err := os.ReadFile(filepath.Join(projSkills, "vam@source@conflict")); err != nil || string(data) != "mine" {
		t.Fatalf("conflicting file altered: %q, %v", data, err)
	}
}

func TestSummaryAndViewSourceLabel(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	lib, err := instructions.Open(shared)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Initialize(); err != nil {
		t.Fatal(err)
	}
	id := lib.Data.Add("Rule", "Rule body")
	if err := lib.Save(); err != nil {
		t.Fatal(err)
	}

	cfg := ConfigWithRepo(root, shared)
	put(t, filepath.Join(cfg.Skills, "owner@repo", "alpha", "SKILL.md"), "# Alpha")
	put(t, filepath.Join(cfg.Skills, "local", "beta", "SKILL.md"), "# Beta")
	store, err := library.New(library.Config{
		Root:       cfg.Skills,
		Tmp:        filepath.Join(root, "tmp"),
		DBPath:     filepath.Join(root, "index.db"),
		EnabledDir: filepath.Join(root, "global"),
		Installer:  skillinstall.Npx{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	m, err := projects.Open(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Summary(project); got.Configured() || got != (projects.ProjectSummary{}) {
		t.Fatalf("initial Summary = %+v, want zero", got)
	}

	if err := m.SetSkill(project, "owner@repo", "alpha", true); err != nil {
		t.Fatal(err)
	}
	if got := m.Summary(project); !got.Configured() || got.Skills != 1 || got.Instructions {
		t.Fatalf("after SetSkill Summary = %+v", got)
	}

	obs, err := m.Observe(project)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.TakeoverSnippet(project, obs, id); err != nil {
		t.Fatal(err)
	}
	if got := m.Summary(project + string(filepath.Separator)); !got.Configured() || got.Skills != 1 || got.Snippets != 1 || !got.Instructions {
		t.Fatalf("after TakeoverSnippet Summary = %+v", got)
	}

	v, err := m.View(project)
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{}
	for _, sk := range v.Skills {
		labels[sk.Source] = sk.SourceLabel
	}
	if labels["owner@repo"] != "owner/repo" {
		t.Fatalf("owner@repo SourceLabel = %q, want owner/repo", labels["owner@repo"])
	}
	if labels["local"] != "local" {
		t.Fatalf("local SourceLabel = %q, want local", labels["local"])
	}
}

func ConfigWithRepo(root string, shared instructions.Config) projects.Config {
	return projects.Config{
		Root:         filepath.Join(root, "data"),
		Skills:       filepath.Join(root, "skills"),
		Instructions: shared,
	}
}

func TestTempConversationDirsCRUDValidationAndCompatibility(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	codexDir := filepath.Join(home, "Documents", "Codex")
	realAlt := filepath.Join(root, "real-alt")
	linkAlt := filepath.Join(root, "link-alt")
	missingDir := filepath.Join(home, "Documents", "MissingTemp")
	for _, d := range []string{codexDir, realAlt} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realAlt, linkAlt); err != nil {
		t.Fatal(err)
	}

	cfg := projects.Config{Home: home, Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills")}
	// Existing v1 projects.json without tempConversationDirs loads cleanly.
	put(t, filepath.Join(cfg.Root, "projects.json"), `{"version":1,"projects":{}}`)

	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatalf("Open legacy v1 config: %v", err)
	}
	if got := m.TempConversationDirs(); len(got) != 0 {
		t.Fatalf("initial TempConversationDirs = %+v, want empty", got)
	}

	// Validation rejections.
	for _, bad := range []projects.TempConversationDir{
		{Name: "   ", Path: codexDir},
		{Name: "empty-path", Path: "   "},
		{Name: "rel-path", Path: "Documents/Codex"},
		{Name: "tilde-user", Path: "~other/Codex"},
	} {
		if err := m.SaveTempConversationDir("", bad); err == nil {
			t.Fatalf("expected error for invalid temp dir %+v", bad)
		}
	}

	// The startup home must remain authoritative even if the environment changes.
	t.Setenv("HOME", filepath.Join(root, "another-home"))
	if got := m.InitialTempDir("~/Documents/Codex"); got != codexDir {
		t.Fatalf("picker = %q", got)
	}
	if got := m.InitialTempDir(missingDir); got != home {
		t.Fatalf("picker fallback = %q", got)
	}
	// Add with ~/ expansion & trailing slash, plus nonexistent directory (allowed).
	if err := m.SaveTempConversationDir("", projects.TempConversationDir{Name: " codex临时对话 ", Path: "~/Documents/Codex/"}); err != nil {
		t.Fatalf("SaveTempConversationDir ~/ failed: %v", err)
	}
	if err := m.SaveTempConversationDir("", projects.TempConversationDir{Name: "缺省目录", Path: missingDir}); err != nil {
		t.Fatalf("SaveTempConversationDir missing dir failed: %v", err)
	}
	if err := m.SaveTempConversationDir("", projects.TempConversationDir{Name: "alt", Path: realAlt}); err != nil {
		t.Fatalf("SaveTempConversationDir realAlt failed: %v", err)
	}
	// Duplicate detection across clean & symlink paths.
	if err := m.SaveTempConversationDir("", projects.TempConversationDir{Name: "dup1", Path: codexDir}); err == nil {
		t.Fatal("expected duplicate error for codexDir")
	}
	if err := m.SaveTempConversationDir("", projects.TempConversationDir{Name: "dup2", Path: linkAlt}); err == nil {
		t.Fatal("expected duplicate error for symlink alias linkAlt")
	}

	// Update existing entry and verify error when editing unknown path.
	if err := m.SaveTempConversationDir(filepath.Join(root, "unknown"), projects.TempConversationDir{Name: "x", Path: codexDir}); err == nil {
		t.Fatal("expected error editing nonexistent rule")
	}
	if err := m.SaveTempConversationDir(codexDir, projects.TempConversationDir{Name: "Codex 重命名", Path: "~/Documents/Codex"}); err != nil {
		t.Fatalf("edit temp dir failed: %v", err)
	}

	// Reopen and verify persistence.
	reopened, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	got := reopened.TempConversationDirs()
	want := []projects.TempConversationDir{
		{Name: "Codex 重命名", Path: codexDir},
		{Name: "缺省目录", Path: missingDir},
		{Name: "alt", Path: realAlt},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	// Corrupt tempConversationDirs records rejected on Open.
	for _, corrupt := range []string{
		`{"version":1,"projects":{},"tempConversationDirs":[{"name":"","path":"` + filepath.ToSlash(codexDir) + `"}]}`,
		`{"version":1,"projects":{},"tempConversationDirs":[{"name":"rel","path":"relative/dir"}]}`,
		`{"version":1,"projects":{},"tempConversationDirs":[{"name":"a","path":"` + filepath.ToSlash(realAlt) + `"},{"name":"b","path":"` + filepath.ToSlash(linkAlt) + `"}]}`,
	} {
		badCfg := projects.Config{Root: t.TempDir()}
		put(t, filepath.Join(badCfg.Root, "projects.json"), corrupt)
		if _, err := projects.Open(badCfg, nil); err == nil {
			t.Fatalf("expected Open error for corrupt config %s", corrupt)
		}
	}
}

func TestDeleteTempConversationDirPreservesProjectState(t *testing.T) {
	root := t.TempDir()
	codexDir := filepath.Join(root, "Codex")
	childDir := filepath.Join(codexDir, "chat-1")
	if err := os.MkdirAll(childDir, 0o700); err != nil {
		t.Fatal(err)
	}
	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	lib, err := instructions.Open(shared)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Initialize(); err != nil {
		t.Fatal(err)
	}
	snipID := lib.Data.Add("Rule", "Keep me")
	if err := lib.Save(); err != nil {
		t.Fatal(err)
	}

	cfg := ConfigWithRepo(root, shared)
	put(t, filepath.Join(cfg.Skills, "src", "sk", "SKILL.md"), "# Skill")
	store, err := library.New(library.Config{
		Root:       cfg.Skills,
		Tmp:        filepath.Join(root, "tmp"),
		DBPath:     filepath.Join(root, "index.db"),
		EnabledDir: filepath.Join(root, "global"),
		Installer:  skillinstall.Npx{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	m, err := projects.Open(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SaveTempConversationDir("", projects.TempConversationDir{Name: "codex临时对话", Path: codexDir}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSkill(childDir, "src", "sk", true); err != nil {
		t.Fatal(err)
	}
	obs, err := m.Observe(childDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.TakeoverSnippet(childDir, obs, snipID); err != nil {
		t.Fatal(err)
	}

	if err := m.DeleteTempConversationDir(codexDir); err != nil {
		t.Fatalf("DeleteTempConversationDir failed: %v", err)
	}
	if dirs := m.TempConversationDirs(); len(dirs) != 0 {
		t.Fatalf("TempConversationDirs after delete = %+v, want empty", dirs)
	}
	if sum := m.Summary(childDir); sum.Skills != 1 || !sum.Instructions {
		t.Fatalf("childDir Summary after delete = %+v", sum)
	}
	if _, err := os.Stat(filepath.Join(childDir, ".agents", "skills", "vam@src@sk", "SKILL.md")); err != nil {
		t.Fatalf("childDir skill symlink lost after deleting rule: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(childDir, "AGENTS.md")); err != nil || string(data) != "Keep me\n" {
		t.Fatalf("childDir AGENTS.md = %q, %v", data, err)
	}
}

func TestProjectSyncAcceptsRelativeLinksAndPreservesRedirectedDirectory(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	cfg := projects.Config{Root: filepath.Join(root, "data"), Skills: filepath.Join(root, "skills")}
	target := filepath.Join(cfg.Skills, "source", "review")
	put(t, filepath.Join(target, "SKILL.md"), "# Review")
	lib, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index"), Installer: skillinstall.Npx{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	m, err := projects.Open(cfg, lib)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(project, ".agents", "skills")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "vam@source@review")
	if err := os.Symlink(rel, link); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSkill(project, "source", "review", true); err != nil {
		t.Fatal(err)
	}
	if v, err := m.View(project); err != nil || !v.Skills[0].Enabled {
		t.Fatalf("relative link missing from view: %+v, %v", v, err)
	}
	moved := filepath.Join(project, ".agents", "elsewhere")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, dir); err != nil {
		t.Fatal(err)
	}
	if v, err := m.View(project); err != nil || v.Skills[0].Enabled {
		t.Fatalf("directory redirect counted as enabled: %+v, %v", v, err)
	}
	if err := m.SetSkill(project, "source", "review", false); err == nil {
		t.Fatal("expected conflict while disabling")
	}
	if got, err := os.Readlink(link); err != nil || got != rel {
		t.Fatalf("redirected link changed: %q, %v", got, err)
	}
}

func TestUnavailableSkillCatalogDoesNotRevokeSelections(t *testing.T) {
	for _, tc := range []struct {
		name string
		lib  domain.SkillReader
	}{{"missing", nil}, {"memory fallback", domain.NewMemory()}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := projects.Config{
				Root: filepath.Join(root, "projects"), Skills: filepath.Join(root, "skills"),
				Instructions: instructions.Config{Root: filepath.Join(root, "instructions"), Target: filepath.Join(root, "global", "AGENTS.md")},
			}
			project := filepath.Join(root, "project")
			dir := filepath.Join(project, ".agents", "skills")
			link := filepath.Join(dir, "vam@source@review")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(cfg.Skills, "source", "review")
			put(t, filepath.Join(target, "SKILL.md"), "mine")
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(cfg.Root, "projects.json")
			body := fmt.Sprintf(`{"version":1,"projects":{%q:{"skills":[{"Source":"source","Name":"review"}],"managed":[{"Source":"source","Name":"review"}]}}}`, project)
			put(t, config, body)
			m, err := projects.Open(cfg, tc.lib)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Sync()[project].Err(); err == nil {
				t.Error("missing catalog reported as successful reconciliation")
			}
			if m.Summary(project).Skills != 1 {
				t.Error("revoked selection in memory")
			}
			if got, err := os.ReadFile(config); err != nil || string(got) != body {
				t.Errorf("changed persisted intent: %q, %v", got, err)
			}
			if got, err := os.Readlink(link); err != nil || got != target {
				t.Errorf("removed link: %q, %v", got, err)
			}
		})
	}
}

func TestUnconfirmedSourceCannotChangeProjectState(t *testing.T) {
	for _, tc := range []struct {
		selected bool
		readable int
	}{{true, 1}, {false, 1}, {true, 0}, {false, 0}} {
		t.Run(fmt.Sprintf("selected=%v/readable=%d", tc.selected, tc.readable), func(t *testing.T) {
			home := t.TempDir()
			cfg := projects.Config{Root: filepath.Join(home, "projects"), Skills: filepath.Join(home, "skills")}
			project := filepath.Join(home, "repo")
			const name = "a__@__b"
			dir := filepath.Join(cfg.Skills, name)
			put(t, filepath.Join(dir, ".source.json"), `{"previousName":"a__@__b"}`)
			target := filepath.Join(dir, "review")
			if tc.readable == 1 {
				put(t, filepath.Join(target, "SKILL.md"), "mine")
			} else if err := os.MkdirAll(filepath.Join(target, "SKILL.md"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(dir, "broken", "SKILL.md"), 0700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(project, ".agents", "skills", "vam@"+name+"@review")
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			ref := `[{"Source":"a__@__b","Name":"review"}]`
			choices := "[]"
			if tc.selected {
				choices = ref
			}
			file := filepath.Join(cfg.Root, "projects.json")
			original := fmt.Sprintf(`{"version":1,"projects":{%q:{"skills":%s,"managed":%s}}}`, project, choices, ref)
			put(t, file, original)
			l, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(home, "tmp"), DBPath: filepath.Join(home, "db"), Installer: skillinstall.Npx{}})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if got := l.Catalog(); got.Err == nil || len(got.Sources) != 1 || !got.Sources[0].Unconfirmed || len(got.Sources[0].Skills) != tc.readable {
				t.Errorf("lost unconfirmed source: %+v", got)
			}
			m, err := projects.Open(cfg, l)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.SetSkill(project, name, "review", false); err == nil {
				t.Error("changed an unresolved choice")
			}
			if err := m.Sync()[project].Skills; err == nil {
				t.Error("lost source warning")
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != original {
				t.Errorf("changed selection or ownership: %q, %v", got, err)
			}
			if got, err := os.Readlink(link); err != nil || got != target {
				t.Errorf("lost project link: %q, %v", got, err)
			}
		})
	}
}
