package projects_test

import (
	"os"
	"path/filepath"
	"testing"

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
			if err := m.Sync()[path]; err != nil {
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
