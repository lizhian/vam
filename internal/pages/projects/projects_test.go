package projects

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	model "github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/gfx"
)

func projectListPage(home string) *Page {
	tree := new(gfx.Tree)
	return &Page{tree: tree, scope: tree.Feature("projects"), home: home}
}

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
	nodes := projectListPage(home).buildProjectTree(raw, func(path string) model.ProjectSummary {
		return summaries[path]
	})

	wantOrder := []string{alpha, zeta, root, scratch, wtConfigured, home}
	if len(nodes) != len(wantOrder) {
		t.Fatalf("len(nodes) = %d, want %d", len(nodes), len(wantOrder))
	}
	for i, want := range wantOrder {
		if nodes[i].Path != want {
			t.Errorf("nodes[%d].Path = %q, want %q", i, nodes[i].Path, want)
		}
	}

	var common []string

	for _, node := range nodes {
		node.filter(projectFilterCommon, "")
		if node.show {
			common = append(common, node.Path)
		}
	}
	if len(common) != 3 || common[0] != alpha || common[1] != zeta || common[2] != wtConfigured {
		t.Fatalf("common filter = %v", common)
	}

	var configured []string
	for _, node := range nodes {
		node.filter(projectFilterConfigured, "")
		if node.show {
			configured = append(configured, node.Path)
		}
	}
	if len(configured) != 1 || configured[0] != wtConfigured {
		t.Fatalf("configured filter = %v", configured)
	}

	var searched []string
	for _, node := range nodes {
		node.filter(projectFilterCommon, "s1")
		if node.show {
			searched = append(searched, node.Path)
		}
	}
	if len(searched) != 1 || searched[0] != scratch {
		t.Fatalf("search across all = %v, want [%s]", searched, scratch)
	}
}

func TestWorktreeTreeGroupingVisibilitySortingAndCount(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "Users", "alice")
	alpha := filepath.Join(home, "Documents", "alpha")
	zeta := filepath.Join(home, "Documents", "zeta")
	wtZetaBranch := filepath.Join(home, ".t3", "worktrees", "zeta", "hash-1")
	wtZetaDetached := filepath.Join(home, ".t3", "worktrees", "zeta", "hash-detached")
	scratch := filepath.Join(home, ".t3", "scratch", "tmp-scratch")
	orphanWt := filepath.Join(home, "Documents", "orphan-wt")

	t1 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Minute)
	t3 := t1.Add(20 * time.Minute)

	raw := []model.Project{
		{Path: alpha, Tools: []string{"Codex"}, LastActive: t1},
		{Path: zeta, Tools: []string{"Codex"}},
		{Path: wtZetaBranch, Tools: []string{"Pi"}, MainRepo: zeta, Branch: "feat/tree-ui", LastActive: t2},
		{Path: wtZetaDetached, Tools: []string{"Codex"}, MainRepo: zeta, Branch: "", LastActive: t3},
		{Path: scratch, Tools: []string{"Pi"}, LastActive: t3},
		{Path: orphanWt, Tools: []string{"Pi"}, MainRepo: filepath.Join(home, "missing"), Branch: "lost"},
	}
	summaries := map[string]model.ProjectSummary{
		alpha:        {Skills: 1},
		wtZetaBranch: {Skills: 1},
	}
	nodes := projectListPage(home).buildProjectTree(raw, func(path string) model.ProjectSummary {
		return summaries[path]
	})

	// Recency elevates unconfigured zeta (subtree max t3) above configured older alpha (t1),
	// followed by zero-time orphanWt, and low-priority scratch last despite t3.
	wantTop := []string{zeta, alpha, orphanWt, scratch}
	if len(nodes) != len(wantTop) {
		t.Fatalf("len(nodes) = %d, want %d", len(nodes), len(wantTop))
	}
	for i, want := range wantTop {
		if nodes[i].Path != want {
			t.Fatalf("nodes[%d].Path = %q, want %q", i, nodes[i].Path, want)
		}
	}
	// Degraded orphan falls back to directory title rather than branch.
	if nodes[2].Title != "orphan-wt" {
		t.Fatalf("orphan Title = %q, want orphan-wt", nodes[2].Title)
	}

	zetaNode := nodes[0]
	if !zetaNode.HasConfiguredChild || !zetaNode.SubtreeLastActive.Equal(t3) || zetaNode.Summary.Configured() {
		t.Fatalf("unexpected zeta configuration: %+v", zetaNode)
	}
	if len(zetaNode.Children) != 2 {
		t.Fatalf("len(zeta.Children) = %d, want 2", len(zetaNode.Children))
	}
	// Children sort by LastActive desc: newer unconfigured wtZetaDetached (t3) before older configured wtZetaBranch (t2).
	if zetaNode.Children[0].Path != wtZetaDetached || zetaNode.Children[0].Title != "hash-detached" {
		t.Fatalf("child[0] = %+v", zetaNode.Children[0])
	}
	if zetaNode.Children[1].Path != wtZetaBranch || zetaNode.Children[1].Title != "feat/tree-ui" {
		t.Fatalf("child[1] = %+v", zetaNode.Children[1])
	}

	// 常用 keeps non-low-priority zeta and its hidden-dir worktrees, while hiding scratch.

	commonVisibleTotal := 0
	for _, node := range nodes {
		node.filter(projectFilterCommon, "")
		if node.Path == scratch && node.show {
			t.Fatal("scratch should stay hidden in 常用")
		}
		if node.Path == zeta {
			if !node.show || node.visibleChildren != 2 || node.childCountLabel != "2" {
				t.Fatalf("zeta common visibility = %+v", node)
			}
		}
		if node.show {
			commonVisibleTotal += 1 + node.visibleChildren
		}
	}
	if commonVisibleTotal != 5 {
		t.Fatalf("commonVisibleTotal = %d, want 5 (zeta + 2 children + alpha + orphanWt)", commonVisibleTotal)
	}

	// 已配置 retains unconfigured parent zeta with only configured child wtZetaBranch (index 1).
	zetaNode.filter(projectFilterConfigured, "")
	if !zetaNode.show || zetaNode.parentMatch || !zetaNode.childMatched || zetaNode.visibleChildren != 1 || zetaNode.childCountLabel != "1" {
		t.Fatalf("zeta configured visibility = %+v", zetaNode)
	}
	if zetaNode.Children[0].show || !zetaNode.Children[1].show {
		t.Fatalf("zeta configured children = %v, want [false true]", zetaNode.Children)
	}

	// Search matching parent shows parent + all children; childMatched stays false if children don't match.
	zetaNode.filter(projectFilterCommon, "documents/zeta")
	if !zetaNode.show || !zetaNode.parentMatch || zetaNode.childMatched || zetaNode.visibleChildren != 2 {
		t.Fatalf("parent search visibility = %+v", zetaNode)
	}

	// Search matching only child (by branch or dir basename) shows parent context and only matching child.
	for _, q := range []string{"feat/tree-ui", "hash-1"} {
		zetaNode.filter(projectFilterCommon, q)
		if !zetaNode.show || zetaNode.parentMatch || !zetaNode.childMatched || zetaNode.visibleChildren != 1 || zetaNode.Children[0].show || !zetaNode.Children[1].show {
			t.Fatalf("child search %q visibility = %+v", q, zetaNode)
		}
	}

	// Expansion state defaults and filter override behavior.
	p := &Page{}
	zetaNode.filter(projectFilterCommon, "")
	if !p.isProjectNodeOpen(zetaNode) {
		t.Fatal("parent with configured child should default open")
	}
	unconfiguredParent := zetaNode
	unconfiguredParent.HasConfiguredChild = false
	if p.isProjectNodeOpen(unconfiguredParent) {
		t.Fatal("parent without configured child should default collapsed")
	}
	unconfiguredParent.filter(projectFilterCommon, "feat/tree-ui")
	p.projectSearch.Field.SetText("feat/tree-ui")
	p.projectSearch.Update()
	if !p.isProjectNodeOpen(unconfiguredParent) {
		t.Fatal("child-matched search should auto-expand collapsed parent")
	}
}

func TestSourceGroupingSortingAndMatching(t *testing.T) {
	skills := []model.Skill{
		{SkillRef: domain.SkillRef{Source: "z-local", Name: "off"}, SourceLabel: "z-local"},
		{SkillRef: domain.SkillRef{Source: "z-local", Name: "glob"}, SourceLabel: "z-local", Activation: model.Activation{Global: true, Enabled: true}},
		{SkillRef: domain.SkillRef{Source: "a@repo", Name: "off"}, SourceLabel: "a/repo"},
		{SkillRef: domain.SkillRef{Source: "a@repo", Name: "glob"}, SourceLabel: "a/repo", Activation: model.Activation{Selected: true, Global: true, Enabled: true}},
		{SkillRef: domain.SkillRef{Source: "a@repo", Name: "added"}, SourceLabel: "a/repo", Activation: model.Activation{Selected: true, Enabled: true}},
		{SkillRef: domain.SkillRef{Source: "b@repo", Name: "plain"}, SourceLabel: "b/repo"},
	}

	p := projectListPage("")
	groups, enabled := p.buildSourceGroups(skills)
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

	if !p.isGroupOpen(groups[0]) || p.isGroupOpen(groups[1]) || p.isGroupOpen(groups[2]) {
		t.Fatalf("unexpected default expansion: %v %v %v", p.isGroupOpen(groups[0]), p.isGroupOpen(groups[1]), p.isGroupOpen(groups[2]))
	}
	p.groups = groups
	for _, tc := range []struct {
		query  string
		status statusFilter
		want   [3]bool
	}{
		{"", statusFilterAdded, [3]bool{true, false, false}},
		{"a/repo", statusFilterAll, [3]bool{true, true, true}},
		{"A/REPO", statusFilterEnabled, [3]bool{true, true, false}},
		{"a@repo", statusFilterAll, [3]bool{}},
		{"OFF", statusFilterAll, [3]bool{false, false, true}},
	} {
		p.statusFilter = tc.status
		p.itemSearch.Field.SetText(tc.query)
		p.itemSearch.Update()
		p.filterItems()
		got := groups[0].Skills
		if visible := [3]bool{got[0].Visible, got[1].Visible, got[2].Visible}; visible != tc.want || groups[0].Visible != (tc.want != [3]bool{}) {
			t.Errorf("%q status %v: %v, group visible %t", tc.query, tc.status, visible, groups[0].Visible)
		}
	}
}

func TestSnippetFilterPreservesOrder(t *testing.T) {
	p := projectListPage("")
	items, enabled := p.buildSnippetItems([]model.Snippet{
		{ID: "1", Name: "First", Body: "one"},
		{ID: "2", Name: "Second", Body: "two", Activation: model.Activation{Global: true, Enabled: true}},
		{ID: "3", Name: "Third", Body: "three", Activation: model.Activation{Selected: true, Enabled: true}},
	})
	if enabled != 2 {
		t.Fatalf("enabled = %d, want 2", enabled)
	}
	p.tab, p.statusFilter, p.snippets = tabInstructions, statusFilterEnabled, items
	p.filterItems()
	var names []string
	for _, item := range items {
		if item.Visible {
			names = append(names, item.Name)
		}
	}
	if len(names) != 2 || names[0] != "Second" || names[1] != "Third" {
		t.Fatalf("enabled snippet order = %v, want [Second Third]", names)
	}

	retained := p.buildRetainedItems([]instructions.Snippet{
		{ID: "r1", Name: "Original", Body: "body", Enabled: true},
		{ID: "r2", Name: "External", Body: "ext", Enabled: false},
	})
	p.retained = retained
	p.statusFilter = statusFilterAdded
	p.filterItems()
	if retained[0].Visible || !items[2].Visible || items[1].Visible {
		t.Fatal("retained should not match statusFilterAdded")
	}
	p.statusFilter = statusFilterEnabled
	p.filterItems()
	if !retained[0].Visible || retained[1].Visible {
		t.Fatal("retained enabled filter mismatch")
	}
}

func TestInstructionSearchCombinesTitleOrBodyWithStatus(t *testing.T) {
	p := projectListPage("")
	p.tab = tabInstructions
	p.snippets, _ = p.buildSnippetItems([]model.Snippet{
		{ID: "s", Name: "Shared", Body: "正文 A", Activation: model.Activation{Selected: true, Enabled: true}},
	})
	p.retained = p.buildRetainedItems([]instructions.Snippet{
		{ID: "r", Name: "Original", Body: "正文 B", Enabled: true},
	})
	for _, tc := range []struct {
		query            string
		status           statusFilter
		shared, retained bool
	}{
		{"  SHARED ", statusFilterAll, true, false},
		{"oRiGiNaL", statusFilterAll, false, true},
		{"正文", statusFilterEnabled, true, true},
		{"正文", statusFilterAdded, true, false},
		{"正文 b", statusFilterEnabled, false, true},
		{"SHARED正文", statusFilterAll, false, false},
	} {
		p.statusFilter = tc.status
		p.itemSearch.Field.SetText(tc.query)
		p.itemSearch.Update()
		p.filterItems()
		if p.snippets[0].Visible != tc.shared || p.retained[0].Visible != tc.retained {
			t.Errorf("%q status %v: shared=%v retained=%v", tc.query, tc.status, p.snippets[0].Visible, p.retained[0].Visible)
		}
	}
}

func TestTempConversationDirTreeGroupingSortingAndVisibility(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "Users", "alice")
	dotTemp := filepath.Join(home, ".t3", "temp-conv")
	childA := filepath.Join(dotTemp, "chat-a")
	childB := filepath.Join(dotTemp, "sub", "chat-b")
	normal := filepath.Join(home, "Documents", "alpha")
	emptyGroup := filepath.Join(home, "Documents", "EmptyTemp")

	t1 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Minute)
	t3 := t1.Add(20 * time.Minute)

	raw := []model.Project{
		{Path: normal, Tools: []string{"Codex"}, LastActive: t2},
		{Path: dotTemp, TempDirName: "codex临时对话"},
		{Path: childA, Tools: []string{"Codex"}, TempDirParent: dotTemp, TempDirRel: "chat-a", LastActive: t1},
		{Path: childB, Tools: []string{"Pi"}, TempDirParent: dotTemp, TempDirRel: "sub/chat-b", MainRepo: "/ignored", Branch: "ignored-branch", LastActive: t3},
		{Path: emptyGroup, TempDirName: "空组"},
	}
	summaries := map[string]model.ProjectSummary{
		childA: {Skills: 1},
	}
	nodes := projectListPage(home).buildProjectTree(raw, func(path string) model.ProjectSummary {
		return summaries[path]
	})

	// Subtree max recency (t3) elevates dotTemp above normal (t2), followed by zero-time emptyGroup;
	// LowPriority is false for dotTemp even though it sits under ~/.t3.
	if len(nodes) != 3 {
		t.Fatalf("len(nodes) = %d, want 3", len(nodes))
	}
	if nodes[0].Path != dotTemp || nodes[1].Path != normal || nodes[2].Path != emptyGroup {
		t.Fatalf("order = [%s, %s, %s]", nodes[0].Path, nodes[1].Path, nodes[2].Path)
	}
	groupNode := nodes[0]
	if groupNode.Title != "codex临时对话" || groupNode.LowPriority || groupNode.ExpandLabel != "展开分组 "+dotTemp {
		t.Fatalf("unexpected groupNode = %+v", groupNode)
	}
	if !groupNode.HasConfiguredChild || len(groupNode.Children) != 2 {
		t.Fatalf("unexpected groupNode children = %+v", groupNode)
	}
	if groupNode.Children[0].Path != childB || groupNode.Children[0].Title != "sub/chat-b" {
		t.Fatalf("child[0] = %+v", groupNode.Children[0])
	}
	if groupNode.Children[1].Path != childA || groupNode.Children[1].Title != "chat-a" {
		t.Fatalf("child[1] = %+v", groupNode.Children[1])
	}

	// 常用 keeps dotTemp and its children even under dot-dir ~/.t3.
	groupNode.filter(projectFilterCommon, "")
	if !groupNode.show || groupNode.visibleChildren != 2 || groupNode.childCountLabel != "2" {
		t.Fatalf("common visibility = %+v", groupNode)
	}

	// Default expansion: collapsed when unconfigured, open when child configured or matched in search.
	p := &Page{}
	if !p.isProjectNodeOpen(groupNode) {
		t.Fatal("group with configured child should default open")
	}
	unconfigured := groupNode
	unconfigured.HasConfiguredChild = false
	if p.isProjectNodeOpen(unconfigured) {
		t.Fatal("unconfigured group should default collapsed")
	}

	// Search by group name shows parent + all children.
	unconfigured.filter(projectFilterCommon, "codex临时")
	if !unconfigured.show || !unconfigured.parentMatch || unconfigured.visibleChildren != 2 {
		t.Fatalf("group name search visibility = %+v", unconfigured)
	}
	// Search by child relative path auto-expands collapsed parent and narrows to matching child.
	unconfigured.filter(projectFilterCommon, "sub/chat-b")
	p.projectSearch.Field.SetText("sub/chat-b")
	p.projectSearch.Update()
	if !unconfigured.show || unconfigured.parentMatch || !unconfigured.childMatched || unconfigured.visibleChildren != 1 || !unconfigured.Children[0].show || unconfigured.Children[1].show {
		t.Fatalf("child rel search visibility = %+v", unconfigured)
	}
	if !p.isProjectNodeOpen(unconfigured) {
		t.Fatal("child-matched search should auto-expand group")
	}

	// 已配置 filter retains parent context and only configured childA (index 1).
	groupNode.filter(projectFilterConfigured, "")
	if !groupNode.show || groupNode.parentMatch || !groupNode.childMatched || groupNode.visibleChildren != 1 || groupNode.Children[0].show || !groupNode.Children[1].show {
		t.Fatalf("configured filter visibility = %+v", groupNode)
	}
}

func TestLowPriorityProjectFiltersDoNotInheritSiblingMatches(t *testing.T) {
	node := projectNode{projectItem: projectItem{LowPriority: true, SearchBlob: "parent"},
		Children: []projectItem{
			{LowPriority: true, SearchBlob: "child"},
			{LowPriority: true, SearchBlob: "configured", Summary: model.ProjectSummary{Skills: 1}},
			{SearchBlob: "ordinary"},
		},
	}

	for _, tc := range []struct {
		filter         projectFilter
		query          string
		parent, expand bool
		children       [3]bool
	}{
		{projectFilterCommon, "", false, false, [3]bool{false, true, true}},
		{projectFilterConfigured, "", false, true, [3]bool{false, true, false}},
		{projectFilterAll, "", true, false, [3]bool{true, true, true}},
		{projectFilterConfigured, "parent", true, false, [3]bool{true, true, true}},
		{projectFilterCommon, "child", false, true, [3]bool{true, false, false}},
		{projectFilterCommon, "missing", false, false, [3]bool{}},
	} {
		node.filter(tc.filter, tc.query)
		visible := [3]bool{node.Children[0].show, node.Children[1].show, node.Children[2].show}
		if visible != tc.children || node.parentMatch != tc.parent || node.childMatched != tc.expand || node.show != (tc.parent || visible != [3]bool{}) {
			t.Errorf("filter %d query %q: %+v", tc.filter, tc.query, node)
		}
		if !node.show && (node.childCountLabel != "" || node.visibleChildren != 0) {
			t.Error("stale count")
		}
	}
}

func TestActivationBadgeAndPreviewUseTheSameState(t *testing.T) {
	for _, theme := range []gfx.Theme{gfx.LightTheme(), gfx.DarkTheme()} {
		for _, tc := range []struct {
			state           model.Activation
			badge, subtitle string
			color           gfx.Color
		}{
			{model.Activation{Global: true, Selected: true, Enabled: true}, "全局", "全局继承", theme.MutedForeground},
			{model.Activation{Selected: true, Enabled: true}, "追加", "项目追加", theme.Success},
			{model.Activation{Selected: true}, "追加未生效", "追加未生效", theme.Danger},
		} {
			label := describeActivation(tc.state)
			if label.badge != tc.badge || label.subtitle != tc.subtitle || label.color(theme) != tc.color {
				t.Errorf("%+v: got %q and %q with color %v", tc.state, label.badge, label.subtitle, label.color(theme))
			}
		}
	}
	if label := describeActivation(model.Activation{}); label.badge != "" || label.subtitle != "" {
		t.Fatal("unselected entry has an origin")
	}
}
