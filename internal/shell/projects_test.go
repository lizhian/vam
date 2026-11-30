package shell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/pages/agentsmd"
	"github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
)

func TestProjectsShowsGlobalDisabledAndHidesExpired(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi")}
	os.MkdirAll(filepath.Join(cfg.Pi, "sessions", "x"), 0700)
	header, _ := json.Marshal(map[string]string{"type": "session", "cwd": project})
	os.WriteFile(filepath.Join(cfg.Pi, "sessions", "x", "one.jsonl"), header, 0600)
	store := domain.NewMemory()
	store.SetEnabled("开发", "code-review", true)
	store.SetExpired("开发", "tdd", true)
	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	cfg.Instructions = shared
	window := NewWithProjectOptions(store, agentsmd.Options{Storage: shared}, cfg)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err = session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, hit := range session.Snapshot().Hits {
		if hit.Label == "项目技能 开发/tdd" {
			t.Fatal("expired skill shown")
		}
		if hit.Label == "项目技能 开发/code-review" {
			found = true
			if !hit.Disabled || !hit.Checked {
				t.Fatalf("global toggle hit = %+v, want Disabled && Checked", hit)
			}
			track, _ := switchPrimitives(t, session.Driver(), "项目技能 开发/code-review")
			want := gfx.LightTheme().Success.WithAlpha(0.5)
			if track.Color != want {
				t.Fatalf("global skill switch track = %+v, want %+v", track.Color, want)
			}
		}
	}
	if !found {
		t.Fatal("global toggle missing")
	}
	for _, width := range []int{1100, 720} {
		session.Resize(width, 720)
		for _, problem := range headless.CheckLayout(session.Snapshot()) {
			t.Errorf("width=%d: %+v", width, problem)
		}
	}
}

func TestProjectsNavigationAndExplicitTakeover(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0700)
	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	lib, _ := instructions.Open(shared)
	lib.Initialize()
	id := lib.Data.Add("Local", "Project instruction")
	lib.Save()
	cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi"), Instructions: shared}
	os.MkdirAll(filepath.Join(cfg.Pi, "sessions", "x"), 0700)
	header, _ := json.Marshal(map[string]string{"type": "session", "cwd": project})
	os.WriteFile(filepath.Join(cfg.Pi, "sessions", "x", "one.jsonl"), header, 0600)
	window := NewWithProjectOptions(domain.NewMemory(), agentsmd.Options{Storage: shared}, cfg)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, label := range []string{"Projects", "选择项目 " + project, "项目指令", "项目片段 Local"} {
		if err = session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(filepath.Join(project, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("unconfirmed write")
	}
	if err = session.ClickLabel("取消接管"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("项目片段 Local"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("确认接管"); err != nil {
		t.Fatal(err)
	}
	if err = session.Rest(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(project, "AGENTS.md")); string(data) != "Project instruction\n" {
		t.Fatalf("output %q, id %s", data, id)
	}
	track, _ := switchPrimitives(t, session.Driver(), "项目片段 Local")
	if want := gfx.LightTheme().Success; track.Color != want {
		t.Fatalf("project snippet switch track = %+v, want %+v", track.Color, want)
	}
}
