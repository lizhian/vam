package projects

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lizhian/vam/internal/instructions"
	model "github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/gfx"
)

type projectFilter uint8

const (
	projectFilterCommon projectFilter = iota
	projectFilterConfigured
	projectFilterAll
)

type statusFilter uint8

const (
	statusFilterAll statusFilter = iota
	statusFilterEnabled
	statusFilterAdded
)

type tabKind uint8

const (
	tabSkills tabKind = iota
	tabInstructions
)

type projectItem struct {
	model.Project
	Title       string
	sortTitle   string
	ShortPath   string
	ToolsLabel  string
	SelectLabel string
	Summary     model.ProjectSummary
	LowPriority bool
	show        bool
	SearchBlob  string
	ID          gfx.ID
}

type projectNode struct {
	projectItem
	Children           []projectItem
	ToggleID           gfx.ID
	ExpandLabel        string
	CollapseLabel      string
	HasConfiguredChild bool
	SubtreeLastActive  time.Time

	parentMatch     bool
	childMatched    bool
	visibleChildren int
	childCountLabel string
}

// Resolve the color against the live theme, without retaining a palette
// in a row or reclassifying the activation when painting its badge.
type activationLabel struct {
	badge, subtitle string
	color           func(gfx.Theme) gfx.Color
}

func describeActivation(state model.Activation) activationLabel {
	switch {
	case state.Global:
		return activationLabel{"全局", "全局继承", func(t gfx.Theme) gfx.Color { return t.MutedForeground }}
	case state.Pending():
		const pending = "追加未生效"
		return activationLabel{pending, pending, func(t gfx.Theme) gfx.Color { return t.Danger }}
	case state.Added():
		return activationLabel{"追加", "项目追加", func(t gfx.Theme) gfx.Color { return t.Success }}
	default:
		return activationLabel{}
	}
}

type choiceRow struct {
	Visible               bool
	Key, LowerName        string
	RowID, SwitchID       gfx.ID
	RowLabel, SwitchLabel string
}

type skillItem struct {
	model.Skill
	choiceRow
}

type sourceGroup struct {
	Visible      bool
	Key          string
	Source       string
	Label        string
	LowerLabel   string
	HeaderID     gfx.ID
	Skills       []skillItem
	AddedCount   int
	EnabledCount int
	SummaryLabel string
}

type snippetItem struct {
	model.Snippet
	choiceRow
	LowerBody string
}

type retainedItem struct {
	Visible bool
	Key     string
	instructions.Snippet
	LowerName   string
	LowerBody   string
	RowID       gfx.ID
	RowLabel    string
	StatusLabel string
}

func shortenPath(path, home string) string {
	path = filepath.Clean(path)
	if home == "" {
		return path
	}
	home = filepath.Clean(home)
	if path == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(path, prefix) {
		return "~" + path[len(home):]
	}
	return path
}

func isLowPriorityPath(path, home string) bool {
	path = filepath.Clean(path)
	if path == "/" || path == string(filepath.Separator) {
		return true
	}
	if home == "" {
		return false
	}
	home = filepath.Clean(home)
	if path == home {
		return true
	}
	prefix := home + string(filepath.Separator)
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(path, prefix), string(filepath.Separator))
	return strings.HasPrefix(first, ".")
}

func projectTitle(path, home string) string {
	path = filepath.Clean(path)
	if home != "" && path == filepath.Clean(home) {
		return "~"
	}
	if path == "/" || path == string(filepath.Separator) {
		return path
	}
	return filepath.Base(path)
}

func (p *Page) rowScope(name string) gfx.Scope {
	return p.tree.Sub(p.scope, p.tree.Name(name))
}

func (p *Page) buildProjectItem(proj model.Project, summary model.ProjectSummary) projectItem {
	dirTitle := projectTitle(proj.Path, p.home)
	title := dirTitle
	lowPriority := isLowPriorityPath(proj.Path, p.home)
	switch {
	case proj.TempDirName != "":
		title = proj.TempDirName
		lowPriority = false
	case proj.TempDirParent != "":
		title = proj.TempDirRel
	case proj.MainRepo != "" && proj.Branch != "":
		title = proj.Branch
	}
	shortPath := shortenPath(proj.Path, p.home)
	tools := strings.Join(proj.Tools, " · ")
	return projectItem{
		Project:     proj,
		Title:       title,
		sortTitle:   strings.ToLower(title),
		ShortPath:   shortPath,
		ToolsLabel:  tools,
		SelectLabel: "选择项目 " + proj.Path,
		Summary:     summary,
		LowPriority: lowPriority,
		SearchBlob:  strings.ToLower(title + "\n" + dirTitle + "\n" + shortPath + "\n" + proj.Path + "\n" + tools),
		ID:          p.tree.ID(p.rowScope("proj-list"), proj.Path),
	}
}

func (p *Page) makeProjectNode(proj model.Project, summary model.ProjectSummary) projectNode {
	expandPrefix := "展开工作树 "
	collapsePrefix := "收起工作树 "
	if proj.TempDirName != "" {
		expandPrefix = "展开分组 "
		collapsePrefix = "收起分组 "
	}
	return projectNode{
		projectItem:   p.buildProjectItem(proj, summary),
		ToggleID:      p.tree.ID(p.rowScope("proj-toggles"), proj.Path),
		ExpandLabel:   expandPrefix + proj.Path,
		CollapseLabel: collapsePrefix + proj.Path,
	}
}

func projectParent(proj model.Project) string {
	if proj.TempDirParent != "" {
		return proj.TempDirParent
	}
	return proj.MainRepo
}

func (p *Page) buildProjectTree(list []model.Project, summaryOf func(string) model.ProjectSummary) []projectNode {
	nodes := make([]projectNode, 0, len(list))
	byPath := make(map[string]int, len(list))
	for _, proj := range list {
		if projectParent(proj) != "" {
			continue
		}
		byPath[proj.Path] = len(nodes)
		nodes = append(nodes, p.makeProjectNode(proj, summaryOf(proj.Path)))
	}
	for _, proj := range list {
		parent := projectParent(proj)
		if parent == "" {
			continue
		}
		if parentIdx, ok := byPath[parent]; ok && parent != proj.Path {
			nodes[parentIdx].Children = append(nodes[parentIdx].Children, p.buildProjectItem(proj, summaryOf(proj.Path)))
			continue
		}
		orphan := proj
		orphan.TempDirParent = ""
		orphan.TempDirRel = ""
		orphan.MainRepo = ""
		byPath[orphan.Path] = len(nodes)
		nodes = append(nodes, p.makeProjectNode(orphan, summaryOf(orphan.Path)))
	}
	refreshProjectTreeFlags(nodes)
	sortProjectTree(nodes)
	return nodes
}

func refreshProjectTreeFlags(nodes []projectNode) {
	for i := range nodes {
		hasChild := false
		latest := nodes[i].LastActive
		for _, child := range nodes[i].Children {
			if child.Summary.Configured() {
				hasChild = true
			}
			if child.LastActive.After(latest) {
				latest = child.LastActive
			}
		}
		nodes[i].HasConfiguredChild = hasChild
		nodes[i].SubtreeLastActive = latest
	}
}

// Parents sort by activity across the whole group. Children use their
// own activity. Unknown timestamps sort last in both cases.
func compareProjects(a, b projectItem, aTime, bTime time.Time) int {
	if aTime.IsZero() != bTime.IsZero() {
		if aTime.IsZero() {
			return 1
		}
		return -1
	}
	if byTime := bTime.Compare(aTime); byTime != 0 {
		return byTime
	}
	if byTitle := strings.Compare(a.sortTitle, b.sortTitle); byTitle != 0 {
		return byTitle
	}
	return strings.Compare(a.Path, b.Path)
}

func sortProjectTree(nodes []projectNode) {
	for i := range nodes {
		slices.SortFunc(nodes[i].Children, func(a, b projectItem) int {
			return compareProjects(a, b, a.LastActive, b.LastActive)
		})
	}
	slices.SortFunc(nodes, func(a, b projectNode) int {
		if a.LowPriority != b.LowPriority {
			if a.LowPriority {
				return 1
			}
			return -1
		}
		return compareProjects(a.projectItem, b.projectItem, a.SubtreeLastActive, b.SubtreeLastActive)
	})
}

func (filter projectFilter) expandMatches(query string) bool {
	return query != "" || filter == projectFilterConfigured
}

func (item *projectItem) matches(filter projectFilter, query string) bool {
	switch {
	case query != "":
		return strings.Contains(item.SearchBlob, query)
	case filter == projectFilterConfigured:
		return item.Summary.Configured()
	case filter == projectFilterCommon:
		return !item.LowPriority || item.Summary.Configured()
	default:
		return true
	}
}

// A parent can be visible as context for a matched child. Searching for
// the parent shows all children. Only direct child matches auto-expand it.
// Common projects keep their worktrees even under normally hidden roots.
func (node *projectNode) filter(filter projectFilter, query string) {
	node.parentMatch = node.matches(filter, query)
	allChildren := (query != "" && node.parentMatch) ||
		(query == "" && filter == projectFilterCommon && !node.LowPriority)
	autoExpand := filter.expandMatches(query)
	node.childMatched = false
	node.visibleChildren = 0
	for i := range node.Children {
		child := &node.Children[i]
		match := child.matches(filter, query)
		child.show = allChildren || match
		if child.show {
			node.visibleChildren++
		}
		if autoExpand && match {
			node.childMatched = true
		}
	}
	node.show = node.parentMatch || node.visibleChildren != 0
	node.childCountLabel = ""
	if node.visibleChildren > 0 {
		node.childCountLabel = fmt.Sprint(node.visibleChildren)
	}
}

func (p *Page) buildSourceGroups(skills []model.Skill) ([]sourceGroup, int) {
	headers := p.rowScope("sources")
	rows, toggles := p.rowScope("skill-rows"), p.rowScope("skill-switches")
	bySource := make(map[string]int)
	var groups []sourceGroup
	for _, sk := range skills {
		i, ok := bySource[sk.Source]
		if !ok {
			i = len(groups)
			bySource[sk.Source] = i
			groups = append(groups, sourceGroup{
				Key:        "src:" + sk.Source,
				Source:     sk.Source,
				Label:      sk.SourceLabel,
				LowerLabel: strings.ToLower(sk.SourceLabel),
				HeaderID:   p.tree.ID(headers, sk.Source),
			})
		}
		g := &groups[i]
		src := p.tree.Name(sk.Source)
		if sk.Added() {
			g.AddedCount++
		}
		if sk.Enabled {
			g.EnabledCount++
		}
		g.Skills = append(g.Skills, skillItem{
			Skill: sk,
			choiceRow: choiceRow{
				Key:         "sk:" + sk.Source + "/" + sk.Name,
				LowerName:   strings.ToLower(sk.Name),
				RowID:       p.tree.ID(p.tree.Sub(rows, src), sk.Name),
				RowLabel:    "查看技能 " + g.Label + "/" + sk.Name,
				SwitchID:    p.tree.ID(p.tree.Sub(toggles, src), sk.Name),
				SwitchLabel: "项目技能 " + sk.Source + "/" + sk.Name,
			},
		})
	}
	enabledTotal := 0
	for i := range groups {
		g := &groups[i]
		enabledTotal += g.EnabledCount
		slices.SortFunc(g.Skills, compareSkillItems)
		if g.AddedCount > 0 {
			g.SummaryLabel = fmt.Sprintf("追加 %d · %d/%d", g.AddedCount, g.EnabledCount, len(g.Skills))
		} else {
			g.SummaryLabel = fmt.Sprintf("%d/%d", g.EnabledCount, len(g.Skills))
		}
	}
	slices.SortFunc(groups, func(a, b sourceGroup) int {
		aAdded := a.AddedCount > 0
		bAdded := b.AddedCount > 0
		if aAdded != bAdded {
			if aAdded {
				return -1
			}
			return 1
		}
		if cmp := strings.Compare(a.LowerLabel, b.LowerLabel); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Source, b.Source)
	})
	return groups, enabledTotal
}

func compareSkillItems(a, b skillItem) int {
	rank := func(s model.Skill) int {
		if s.Added() {
			return 0
		}
		if s.Global {
			return 1
		}
		return 2
	}
	if delta := rank(a.Skill) - rank(b.Skill); delta != 0 {
		return delta
	}
	return strings.Compare(a.Name, b.Name)
}

// Project-only selections may be temporarily disabled when a link is
// unavailable. Global inheritance never counts as a project addition.
func (filter statusFilter) accepts(enabled, added bool) bool {
	switch filter {
	case statusFilterEnabled:
		return enabled
	case statusFilterAdded:
		return added
	default:
		return true
	}
}

// Evaluate only the active tab, once per change. A skill search must not
// scan the bodies of unrelated instruction snippets.
func (p *Page) filterItems() {
	if p.tab == tabInstructions {
		for i := range p.snippets {
			sn := &p.snippets[i]
			sn.Visible = p.statusFilter.accepts(sn.Enabled, sn.Added()) &&
				p.itemSearch.MatchesEither(sn.LowerName, sn.LowerBody)
		}
		for i := range p.retained {
			r := &p.retained[i]
			r.Visible = p.statusFilter.accepts(r.Enabled, false) &&
				p.itemSearch.MatchesEither(r.LowerName, r.LowerBody)
		}
		return
	}
	for i := range p.groups {
		group := &p.groups[i]
		group.Visible = false
		for j := range group.Skills {
			skill := &group.Skills[j]
			skill.Visible = p.statusFilter.accepts(skill.Enabled, skill.Added()) &&
				p.itemSearch.MatchesEither(group.LowerLabel, skill.LowerName)
			group.Visible = group.Visible || skill.Visible
		}
	}
}

func (p *Page) buildSnippetItems(snippets []model.Snippet) ([]snippetItem, int) {
	rows, toggles := p.rowScope("snippet-rows"), p.rowScope("snippet-switches")
	items := make([]snippetItem, 0, len(snippets))
	enabled := 0
	for _, sn := range snippets {
		if sn.Enabled {
			enabled++
		}
		items = append(items, snippetItem{
			Snippet:   sn,
			LowerBody: strings.ToLower(sn.Body),
			choiceRow: choiceRow{
				Key:         "sn:" + sn.ID,
				LowerName:   strings.ToLower(sn.Name),
				RowID:       p.tree.ID(rows, sn.ID),
				RowLabel:    "查看片段 " + sn.Name,
				SwitchID:    p.tree.ID(toggles, sn.ID),
				SwitchLabel: "项目片段 " + sn.Name,
			},
		})
	}
	return items, enabled
}

func (p *Page) buildRetainedItems(retained []instructions.Snippet) []retainedItem {
	rows := p.rowScope("retained-rows")
	items := make([]retainedItem, 0, len(retained))
	for _, n := range retained {
		status := "未启用"
		if n.Enabled {
			status = "已启用"
		}
		items = append(items, retainedItem{
			Key:         "ret:" + n.ID,
			Snippet:     n,
			LowerName:   strings.ToLower(n.Name),
			LowerBody:   strings.ToLower(n.Body),
			RowID:       p.tree.ID(rows, n.ID),
			RowLabel:    "查看保留内容 " + n.Name,
			StatusLabel: status,
		})
	}
	return items
}
