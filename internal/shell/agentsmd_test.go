package shell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/headless"
)

func TestInstructionWorkspaceInShell(t *testing.T) {
	root := t.TempDir()
	config := instructions.Config{Root: filepath.Join(root, "library"), Target: filepath.Join(root, "agents", "AGENTS.md")}
	store, err := instructions.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Initialize(); err != nil {
		t.Fatal(err)
	}
	id := store.Data.Add("中文回复", "# 回复规范\n\n使用中文回答。")
	store.Data.Snippet(id).Enabled = true
	if _, err := store.SaveAndGenerate(); err != nil {
		t.Fatal(err)
	}
	window := New(domain.NewMemory(), projects.Config{Root: filepath.Join(root, "projects"), Instructions: config}, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := session.ClickLabel("AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		if dark {
			session.ClickLabel("切换到深色主题")
		}
		for _, width := range []int{1100, 720} {
			if err := session.Resize(width, 720); err != nil {
				t.Fatal(err)
			}
			for _, problem := range headless.CheckLayout(session.Snapshot()) {
				t.Errorf("width=%d dark=%t: %+v", width, dark, problem)
			}
			if dir := os.Getenv("VAM_AGENTSMd_SHOTS"); dir != "" {
				name := "shell-light"
				if dark {
					name = "shell-dark"
				}
				if width == 720 {
					name += "-narrow"
				}
				if err := session.Screenshot(filepath.Join(dir, name+".png")); err != nil {
					t.Fatal(err)
				}
				if width == 1100 {
					if err := session.ClickLabel("分栏"); err != nil {
						t.Fatal(err)
					}
					if err := session.Screenshot(filepath.Join(dir, name+"-split.png")); err != nil {
						t.Fatal(err)
					}
					if err := session.ClickLabel("源码"); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	if err := session.ClickLabel("启用片段 中文回复"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(config.Target)
	if err != nil || len(b) != 0 {
		t.Fatalf("shell switch failed: %s %v", b, err)
	}
}

func TestEditorNeverReinitializesMissingLibraryWithProjectReferences(t *testing.T) {
	for _, when := range []string{"before-startup", "after-takeover", "unreadable-projects"} {
		t.Run(when, func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "repo")
			cfg := projects.Config{Root: filepath.Join(root, "projects"), Pi: filepath.Join(root, "pi"), Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}}
			writeProjectSeed(t, project, "AGENTS.md", "mine")
			seedPiSession(t, cfg.Pi, "session", project)
			shared, err := instructions.Open(cfg.Instructions)
			if err != nil {
				t.Fatal(err)
			}
			id := shared.Data.Add("demo", "selected")
			if err := shared.Save(); err != nil {
				t.Fatal(err)
			}
			if when != "after-takeover" {
				m, err := projects.Open(cfg, nil)
				if err != nil {
					t.Fatal(err)
				}
				o, err := m.Observe(project)
				if err != nil {
					t.Fatal(err)
				}
				if err := m.TakeoverSnippet(project, o, id); err != nil {
					t.Fatal(err)
				}
			}
			takeOffline := func() {
				if err := os.Rename(cfg.Instructions.Root, cfg.Instructions.Root+"-offline"); err != nil {
					t.Fatal(err)
				}
			}
			if when != "after-takeover" {
				takeOffline()
			}
			projectsFile := filepath.Join(cfg.Root, "projects.json")
			if when == "unreadable-projects" {
				if err := os.Rename(projectsFile, projectsFile+".saved"); err != nil {
					t.Fatal(err)
				}
				writeProjectSeed(t, cfg.Root, "projects.json", `{"version":999,"projects":{}}`)
			}
			session, err := headless.Open(New(domain.NewMemory(), cfg, nil).Config(), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			clickLabels := func(labels ...string) {
				t.Helper()
				for _, label := range labels {
					if err := session.ClickLabel(label); err != nil {
						t.Fatal(err)
					}
				}
			}
			if when == "after-takeover" {
				clickLabels("Projects", "项目指令", "项目片段 demo", "确认接管")
				takeOffline()
			}
			clickLabels("AGENTS.md")
			if !hasHitLabel(session, "重新读取") {
				t.Error("editor treated the missing shared file as first use")
			}
			for _, name := range []string{cfg.Instructions.Target, filepath.Join(cfg.Instructions.Root, "library.json")} {
				if _, err := os.Stat(name); !os.IsNotExist(err) {
					t.Errorf("replaced unavailable data: %s %v", name, err)
				}
			}
			if when == "unreadable-projects" {
				if err := os.Rename(projectsFile+".saved", projectsFile); err != nil {
					t.Fatal(err)
				}
				reopened, err := projects.Open(cfg, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := reopened.Sync()[project].Instructions; err == nil {
					t.Error("expected missing library")
				}
			} else {
				clickLabels("Projects", "同步项目")
			}
			if b, err := os.ReadFile(filepath.Join(project, "AGENTS.md")); err != nil || string(b) != "mine\n\nselected\n" {
				t.Errorf("lost project content: %q %v", b, err)
			}
			if err := os.Rename(cfg.Instructions.Root+"-offline", cfg.Instructions.Root); err != nil {
				t.Fatal(err)
			}
			if when != "unreadable-projects" {
				clickLabels("AGENTS.md")
			}
			clickLabels("重新读取")
			if !hasHitLabel(session, "启用片段 demo") {
				t.Error("retry did not open the restored library")
			}
		})
	}
}
