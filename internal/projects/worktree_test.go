package projects_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lizhian/vam/internal/projects"
)

func seedLinkedWorktree(t *testing.T, mainRepo, wtDir, wtName, headContent string, relativeGitDir bool) {
	t.Helper()
	gitAdmin := filepath.Join(mainRepo, ".git", "worktrees", wtName)
	put(t, filepath.Join(mainRepo, ".git", "config"), "[core]\n\trepositoryformatversion = 0\n\tbare = false\n")
	put(t, filepath.Join(gitAdmin, "commondir"), "../..\n")
	put(t, filepath.Join(gitAdmin, "HEAD"), headContent)
	if err := os.MkdirAll(wtDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := gitAdmin
	if relativeGitDir {
		rel, err := filepath.Rel(wtDir, gitAdmin)
		if err != nil {
			t.Fatal(err)
		}
		target = rel
	}
	put(t, filepath.Join(wtDir, ".git"), "gitdir: "+target+"\n")
}

func seedPi(t *testing.T, piDir, name, cwd string) {
	t.Helper()
	header, err := json.Marshal(map[string]string{"type": "session", "cwd": cwd})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(piDir, "sessions", "s", name+".jsonl"), string(header)+"\n")
}

func findDiscovered(t *testing.T, list []projects.Project, path string) (projects.Project, bool) {
	t.Helper()
	for _, p := range list {
		if p.Path == path {
			return p, true
		}
	}
	return projects.Project{}, false
}

func TestDiscoverWorktreesAndSynthesizeMainRepo(t *testing.T) {
	root := t.TempDir()
	mainA := filepath.Join(root, "repos", "app-a")
	wtA1 := filepath.Join(root, "worktrees", "wt-a1")
	wtA2 := filepath.Join(root, "worktrees", "wt-a2")
	mainB := filepath.Join(root, "repos", "app-b")
	wtB1 := filepath.Join(root, "worktrees", "wt-b1")

	// mainA is discovered directly; mainB is NOT discovered directly and must be synthesized.
	seedLinkedWorktree(t, mainA, wtA1, "wt-a1", "ref: refs/heads/feat/tree\n", false)
	seedLinkedWorktree(t, mainA, wtA2, "wt-a2", "0123456789abcdef0123456789abcdef01234567\n", true)
	seedLinkedWorktree(t, mainB, wtB1, "wt-b1", "ref: refs/heads/main\n", false)

	cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi")}
	seedPi(t, cfg.Pi, "a", mainA)
	seedPi(t, cfg.Pi, "a1", wtA1)
	seedPi(t, cfg.Pi, "a2", wtA2)
	seedPi(t, cfg.Pi, "b1", wtB1)

	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := m.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Fatalf("len(list) = %d, want 5: %+v", len(list), list)
	}

	gotMainA, ok := findDiscovered(t, list, mainA)
	if !ok || gotMainA.MainRepo != "" || len(gotMainA.Tools) != 1 || gotMainA.Tools[0] != "Pi" {
		t.Fatalf("mainA = %+v, ok=%v", gotMainA, ok)
	}
	gotA1, ok := findDiscovered(t, list, wtA1)
	if !ok || gotA1.MainRepo != mainA || gotA1.Branch != "feat/tree" {
		t.Fatalf("wtA1 = %+v, ok=%v", gotA1, ok)
	}
	gotA2, ok := findDiscovered(t, list, wtA2)
	if !ok || gotA2.MainRepo != mainA || gotA2.Branch != "" {
		t.Fatalf("wtA2 = %+v, ok=%v", gotA2, ok)
	}
	gotMainB, ok := findDiscovered(t, list, mainB)
	if !ok || gotMainB.MainRepo != "" || len(gotMainB.Tools) != 0 {
		t.Fatalf("synthesized mainB = %+v, ok=%v", gotMainB, ok)
	}
	gotB1, ok := findDiscovered(t, list, wtB1)
	if !ok || gotB1.MainRepo != mainB || gotB1.Branch != "main" {
		t.Fatalf("wtB1 = %+v, ok=%v", gotB1, ok)
	}
}

func TestDiscoverWorktreeSymlinkAliasUsesDiscoveredParent(t *testing.T) {
	root := t.TempDir()
	realMain := filepath.Join(root, "real", "repo")
	aliasDir := filepath.Join(root, "alias")
	if err := os.MkdirAll(aliasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	aliasMain := filepath.Join(aliasDir, "repo")
	wt := filepath.Join(root, "worktrees", "wt-sym")

	seedLinkedWorktree(t, realMain, wt, "wt-sym", "ref: refs/heads/fix/sym\n", false)
	if err := os.Symlink(realMain, aliasMain); err != nil {
		t.Fatal(err)
	}

	cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi")}
	seedPi(t, cfg.Pi, "main", aliasMain)
	seedPi(t, cfg.Pi, "wt", wt)

	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := m.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("expected no duplicate synthesized parent, got %+v", list)
	}
	gotWt, ok := findDiscovered(t, list, wt)
	if !ok || gotWt.MainRepo != aliasMain || gotWt.Branch != "fix/sym" {
		t.Fatalf("wt = %+v, ok=%v, want MainRepo=%s", gotWt, ok, aliasMain)
	}
}

func TestDiscoverWorktreeExclusionsAndDegradations(t *testing.T) {
	root := t.TempDir()

	// 1. Git submodule: .git points to .git/modules/sub without commondir.
	subParent := filepath.Join(root, "with-sub")
	subDir := filepath.Join(subParent, "sub")
	put(t, filepath.Join(subParent, ".git", "modules", "sub", "HEAD"), "ref: refs/heads/main\n")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(subDir, ".git"), "gitdir: ../.git/modules/sub\n")

	// 2. Subdirectory inside a linked worktree: must remain standalone.
	mainRepo := filepath.Join(root, "main")
	wtRoot := filepath.Join(root, "wt")
	wtSubdir := filepath.Join(wtRoot, "apps", "web")
	seedLinkedWorktree(t, mainRepo, wtRoot, "wt", "ref: refs/heads/dev\n", false)
	if err := os.MkdirAll(wtSubdir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 3. Bare repository (.git dir with core.bare = true) and repo.git layout.
	bareMain := filepath.Join(root, "bare-main")
	wtBare := filepath.Join(root, "wt-bare")
	seedLinkedWorktree(t, bareMain, wtBare, "wt-bare", "ref: refs/heads/topic\n", false)
	put(t, filepath.Join(bareMain, ".git", "config"), "[core]\n\tbare = true # bare repo\n")

	bareNamed := filepath.Join(root, "origin.git")
	wtBareNamed := filepath.Join(root, "wt-bare-named")
	put(t, filepath.Join(bareNamed, "worktrees", "wt-bare-named", "commondir"), "../..\n")
	put(t, filepath.Join(bareNamed, "worktrees", "wt-bare-named", "HEAD"), "ref: refs/heads/topic\n")
	if err := os.MkdirAll(wtBareNamed, 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(wtBareNamed, ".git"), "gitdir: "+filepath.Join(bareNamed, "worktrees", "wt-bare-named")+"\n")

	// 4. Missing commondir / missing main repo directory.
	wtBroken := filepath.Join(root, "wt-broken")
	put(t, filepath.Join(root, "ghost", ".git", "worktrees", "wt-broken", "HEAD"), "ref: refs/heads/broken\n")
	if err := os.MkdirAll(wtBroken, 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(wtBroken, ".git"), "gitdir: "+filepath.Join(root, "ghost", ".git", "worktrees", "wt-broken")+"\n")

	cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi")}
	for i, dir := range []string{subDir, wtSubdir, wtBare, wtBareNamed, wtBroken} {
		seedPi(t, cfg.Pi, string(rune('a'+i)), dir)
	}

	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := m.Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Fatalf("expected no synthesized bare/broken parents, got %d: %+v", len(list), list)
	}
	for _, p := range list {
		if p.MainRepo != "" || p.Branch != "" {
			t.Fatalf("expected top-level standalone project, got %+v", p)
		}
	}
}

func TestWorktreeMetadataReadLimitsAndLinkPolicy(t *testing.T) {
	for _, kind := range []string{"linked-dot-git", "linked-head", "large-dot-git", "large-commondir", "large-head", "large-config", "missing-config"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			main, wt := filepath.Join(root, "main"), filepath.Join(root, "work")
			seedLinkedWorktree(t, main, wt, "work", "ref: refs/heads/branch\n", true)
			dot := filepath.Join(wt, ".git")
			admin := filepath.Join(main, ".git", "worktrees", "work")
			head := filepath.Join(admin, "HEAD")
			config := filepath.Join(main, ".git", "config")
			switch kind {
			case "linked-dot-git", "linked-head":
				file := dot
				if kind == "linked-head" {
					file = head
				}
				if err := os.Rename(file, file+".actual"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(file+".actual", file); err != nil {
					t.Fatal(err)
				}
			case "large-dot-git", "large-commondir", "large-head", "large-config":
				file := map[string]string{"large-dot-git": dot, "large-commondir": filepath.Join(admin, "commondir"), "large-head": head, "large-config": config}[kind]
				before, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				put(t, file, string(before)+strings.Repeat(" ", 1<<20))
			case "missing-config":
				if err := os.Remove(config); err != nil {
					t.Fatal(err)
				}
			}
			cfg := projects.Config{Root: filepath.Join(root, "private"), Pi: filepath.Join(root, "pi")}
			seedPi(t, cfg.Pi, "work", wt)
			m, err := projects.Open(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			list, err := m.Discover()
			if err != nil {
				t.Fatal(err)
			}
			got, ok := findDiscovered(t, list, wt)
			wantMain, wantBranch := "", ""
			switch kind {
			case "linked-head", "missing-config":
				wantMain, wantBranch = main, "branch"
			case "large-head":
				wantMain = main
			}
			if !ok || got.MainRepo != wantMain || got.Branch != wantBranch {
				t.Fatalf("unexpected grouping: %+v", got)
			}
		})
	}
}
