package projects

import (
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/instructions"
	model "github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/gfx"
)

func TestShortenAndLowPriorityPath(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "Users", "alice")

	cases := []struct {
		path string
		want string
		low  bool
	}{
		{home, "~", true},
		{string(filepath.Separator), string(filepath.Separator), true},
		{filepath.Join(home, "Documents", "repo"), "~/Documents/repo", false},
		{filepath.Join(home, ".t3", "scratch", "task-1"), "~/.t3/scratch/task-1", true},
		{filepath.Join(home, ".codex", "worktrees", "abc"), "~/.codex/worktrees/abc", true},
		{filepath.Join(string(filepath.Separator), "tmp", "repo"), filepath.Join(string(filepath.Separator), "tmp", "repo"), false},
	}
	for _, tc := range cases {
		if got := shortenPath(tc.path, home); got != tc.want {
			t.Errorf("shortenPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
		if got := isLowPriorityPath(tc.path, home); got != tc.low {
			t.Errorf("isLowPriorityPath(%q) = %v, want %v", tc.path, got, tc.low)
		}
	}
}

func TestBuildSortAndFilterProjects(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "Users", "alice")
	root := string(filepath.Separator)
	scratch := filepath.Join(home, ".t3", "scratch", "s1")
	wtConfigured := filepath.Join(home, ".codex", "worktrees", "wt-cfg")
	zeta := filepath.Join(home, "Documents", "zeta")
	alpha := filepath.Join(home, "Documents", "alpha")

	raw := []model.Project{
		{Path: root, Tools: []string{"Codex"}},
		{Path: home, Tools: []string{"Codex", "Pi"}},
		{Path: scratch, Tools: []string{"Pi"}},
		{Path: wtConfigured, Tools: []string{"Codex"}},
		{Path: zeta, Tools: []string{"Codex"}},
		{Path: alpha, Tools: []string{"Pi"}},
	}
	summaries := map[string]model.ProjectSummary{
		wtConfigured: {Skills: 1},
	}
	items := buildProjectItems(raw, home, func(path string) model.ProjectSummary {
		return summaries[path]
	}, func(string) gfx.ID { return gfx.ID{} })

	wantOrder := []string{wtConfigured, alpha, zeta, root, scratch, home}
	if len(items) != len(wantOrder) {
		t.Fatalf("len(items) = %d, want %d", len(items), len(wantOrder))
	}
	for i, want := range wantOrder {
		if items[i].Path != want {
			t.Errorf("items[%d].Path = %q, want %q", i, items[i].Path, want)
		}
	}

	var common []string
	for _, item := range items {
		if projectVisible(item, projectFilterCommon, "") {
			common = append(common, item.Path)
		}
	}
	if len(common) != 3 || common[0] != wtConfigured || common[1] != alpha || common[2] != zeta {
		t.Fatalf("common filter = %v", common)
	}

	var configured []string
	for _, item := range items {
		if projectVisible(item, projectFilterConfigured, "") {
			configured = append(configured, item.Path)
		}
	}
	if len(configured) != 1 || configured[0] != wtConfigured {
		t.Fatalf("configured filter = %v", configured)
	}

	var searched []string
	for _, item := range items {
		if projectVisible(item, projectFilterCommon, "s1") {
			searched = append(searched, item.Path)
		}
	}
	if len(searched) != 1 || searched[0] != scratch {
		t.Fatalf("search across all = %v, want [%s]", searched, scratch)
	}
}

func TestSourceGroupingSortingAndMatching(t *testing.T) {
	skills := []model.Skill{
		{SkillRef: model.SkillRef{Source: "z-local", Name: "off"}, SourceLabel: "z-local"},
		{SkillRef: model.SkillRef{Source: "z-local", Name: "glob"}, SourceLabel: "z-local", Global: true, Enabled: true},
		{SkillRef: model.SkillRef{Source: "a@repo", Name: "off"}, SourceLabel: "a/repo"},
		{SkillRef: model.SkillRef{Source: "a@repo", Name: "glob"}, SourceLabel: "a/repo", Global: true, Enabled: true},
		{SkillRef: model.SkillRef{Source: "a@repo", Name: "added"}, SourceLabel: "a/repo", Selected: true, Enabled: true},
		{SkillRef: model.SkillRef{Source: "b@repo", Name: "plain"}, SourceLabel: "b/repo"},
	}

	groups, enabled := buildSourceGroups(skills, nil, nil, nil)
	if enabled != 3 {
		t.Fatalf("enabled = %d, want 3", enabled)
	}
	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3", len(groups))
	}
	if groups[0].Label != "a/repo" || groups[1].Label != "b/repo" || groups[2].Label != "z-local" {
		t.Fatalf("group order = [%s, %s, %s]", groups[0].Label, groups[1].Label, groups[2].Label)
	}
	if got := groups[0].Skills; got[0].Name != "added" || got[1].Name != "glob" || got[2].Name != "off" {
		t.Fatalf("skills order in added group = %+v", got)
	}
	if groups[0].SummaryLabel != "追加 1 · 2/3" {
		t.Fatalf("SummaryLabel = %q", groups[0].SummaryLabel)
	}

	p := &Page{}
	if !p.isGroupOpen(groups[0]) || p.isGroupOpen(groups[1]) || p.isGroupOpen(groups[2]) {
		t.Fatalf("unexpected default expansion: %v %v %v", p.isGroupOpen(groups[0]), p.isGroupOpen(groups[1]), p.isGroupOpen(groups[2]))
	}
	if !matchSkill(groups[0], groups[0].Skills[0], statusFilterAdded, "") {
		t.Fatal("added skill should match statusFilterAdded")
	}
	if matchSkill(groups[0], groups[0].Skills[1], statusFilterAdded, "") {
		t.Fatal("global skill should not match statusFilterAdded")
	}
	if !matchSkill(groups[0], groups[0].Skills[2], statusFilterAll, "a/repo") {
		t.Fatal("source label query should match skill")
	}
}

func TestSnippetFilterPreservesOrder(t *testing.T) {
	items, enabled := buildSnippetItems([]model.Snippet{
		{ID: "1", Name: "First", Body: "one"},
		{ID: "2", Name: "Second", Body: "two", Global: true, Enabled: true},
		{ID: "3", Name: "Third", Body: "three", Selected: true, Enabled: true},
	}, nil, nil)
	if enabled != 2 {
		t.Fatalf("enabled = %d, want 2", enabled)
	}
	var names []string
	for _, item := range items {
		if matchSnippet(item, statusFilterEnabled, "") {
			names = append(names, item.Name)
		}
	}
	if len(names) != 2 || names[0] != "Second" || names[1] != "Third" {
		t.Fatalf("enabled snippet order = %v, want [Second Third]", names)
	}

	retained := buildRetainedItems([]instructions.Snippet{
		{ID: "r1", Name: "Original", Body: "body", Enabled: true},
		{ID: "r2", Name: "External", Body: "ext", Enabled: false},
	}, nil)
	if matchRetained(retained[0], statusFilterAdded, "") {
		t.Fatal("retained should not match statusFilterAdded")
	}
	if !matchRetained(retained[0], statusFilterEnabled, "") || matchRetained(retained[1], statusFilterEnabled, "") {
		t.Fatal("retained enabled filter mismatch")
	}
}
