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
	ShortPath   string
	ToolsLabel  string
	SelectLabel string
	Summary     model.ProjectSummary
	LowPriority bool
	Badge       string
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
}

type projectNodeVisibility struct {
	show            bool
	parentMatch     bool
	childMatched    bool
	visibleChildren int
	childCountLabel string
	children        []bool
}

type skillItem struct {
	Visible bool
	Key     string
	model.Skill
	LowerName   string
	RowID       gfx.ID
	RowLabel    string
	SwitchID    gfx.ID
	SwitchLabel string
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
	Visible bool
	Key     string
	model.Snippet
	LowerName   string
	LowerBody   string
	RowID       gfx.ID
	RowLabel    string
	SwitchID    gfx.ID
	SwitchLabel string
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

func projectBadge(summary model.ProjectSummary) string {
	if summary.Configured() {
		return "已配置"
	}
	return ""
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
		ShortPath:   shortPath,
		ToolsLabel:  tools,
		SelectLabel: "选择项目 " + proj.Path,
		Summary:     summary,
		LowPriority: lowPriority,
		Badge:       projectBadge(summary),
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

func compareRecencyDesc(a, b time.Time) int {
	if a.Equal(b) {
		return 0
	}
	if a.IsZero() {
		return 1
	}
	if b.IsZero() {
		return -1
	}
	if a.After(b) {
		return -1
	}
	return 1
}

func sortProjectTree(nodes []projectNode) {
	for i := range nodes {
		if len(nodes[i].Children) > 1 {
			slices.SortFunc(nodes[i].Children, compareProjectChildren)
		}
	}
	slices.SortFunc(nodes, func(a, b projectNode) int {
		if a.LowPriority != b.LowPriority {
			if !a.LowPriority {
				return -1
			}
			return 1
		}
		if cmp := compareRecencyDesc(a.SubtreeLastActive, b.SubtreeLastActive); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Path, b.Path)
	})
}

func compareProjectChildren(a, b projectItem) int {
	if cmp := compareRecencyDesc(a.LastActive, b.LastActive); cmp != 0 {
		return cmp
	}
	if cmp := strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.Path, b.Path)
}

func computeNodeVisibility(node projectNode, filter projectFilter, query string, dst *projectNodeVisibility) {
	n := len(node.Children)
	if cap(dst.children) < n {
		dst.children = make([]bool, n)
	} else {
		dst.children = dst.children[:n]
	}
	*dst = projectNodeVisibility{children: dst.children}

	switch {
	case query != "":
		dst.parentMatch = strings.Contains(node.SearchBlob, query)
		anyChildMatch := false
		for j, child := range node.Children {
			match := strings.Contains(child.SearchBlob, query)
			if match {
				anyChildMatch = true
			}
			if dst.parentMatch {
				dst.children[j] = true
			} else {
				dst.children[j] = match
			}
			if dst.children[j] {
				dst.visibleChildren++
			}
		}
		dst.childMatched = anyChildMatch
		dst.show = dst.parentMatch || dst.visibleChildren > 0
	case filter == projectFilterConfigured:
		dst.parentMatch = node.Summary.Configured()
		for j, child := range node.Children {
			if child.Summary.Configured() {
				dst.children[j] = true
				dst.visibleChildren++
			} else {
				dst.children[j] = false
			}
		}
		dst.childMatched = dst.visibleChildren > 0
		dst.show = dst.parentMatch || dst.visibleChildren > 0
	case filter == projectFilterCommon:
		if !node.LowPriority {
			dst.parentMatch = true
			dst.show = true
			for j := range node.Children {
				dst.children[j] = true
			}
			dst.visibleChildren = n
		} else {
			dst.parentMatch = node.Summary.Configured()
			for j, child := range node.Children {
				if !child.LowPriority || child.Summary.Configured() {
					dst.children[j] = true
					dst.visibleChildren++
				} else {
					dst.children[j] = false
				}
			}
			dst.show = dst.parentMatch || dst.visibleChildren > 0
		}
	default:
		dst.parentMatch = true
		dst.show = true
		for j := range node.Children {
			dst.children[j] = true
		}
		dst.visibleChildren = n
	}

	if dst.visibleChildren > 0 {
		dst.childCountLabel = fmt.Sprintf("%d", dst.visibleChildren)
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
				Key: "src:" + sk.Source, Source: sk.Source,
				Label: sk.SourceLabel, LowerLabel: strings.ToLower(sk.SourceLabel),
				HeaderID: p.tree.ID(headers, sk.Source),
			})
		}
		g := &groups[i]
		src := p.tree.Name(sk.Source)
		if sk.Selected && !sk.Global {
			g.AddedCount++
		}
		if sk.Enabled {
			g.EnabledCount++
		}
		g.Skills = append(g.Skills, skillItem{
			Key:         "sk:" + sk.Source + "/" + sk.Name,
			Skill:       sk,
			LowerName:   strings.ToLower(sk.Name),
			RowID:       p.tree.ID(p.tree.Sub(rows, src), sk.Name),
			RowLabel:    "查看技能 " + g.Label + "/" + sk.Name,
			SwitchID:    p.tree.ID(p.tree.Sub(toggles, src), sk.Name),
			SwitchLabel: "项目技能 " + sk.Source + "/" + sk.Name,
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
		if s.Selected && !s.Global {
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
		query := p.itemSearch.Query()
		for i := range p.snippets {
			sn := &p.snippets[i]
			sn.Visible = matchSnippet(*sn, p.statusFilter, query)
		}
		for i := range p.retained {
			r := &p.retained[i]
			r.Visible = matchRetained(*r, p.statusFilter, query)
		}
		return
	}
	for i := range p.groups {
		group := &p.groups[i]
		group.Visible = false
		for j := range group.Skills {
			skill := &group.Skills[j]
			skill.Visible = p.statusFilter.accepts(skill.Enabled, skill.Selected && !skill.Global) &&
				p.itemSearch.MatchesSkill(group.LowerLabel, skill.LowerName)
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
			Key:         "sn:" + sn.ID,
			Snippet:     sn,
			LowerName:   strings.ToLower(sn.Name),
			LowerBody:   strings.ToLower(sn.Body),
			RowID:       p.tree.ID(rows, sn.ID),
			RowLabel:    "查看片段 " + sn.Name,
			SwitchID:    p.tree.ID(toggles, sn.ID),
			SwitchLabel: "项目片段 " + sn.Name,
		})
	}
	return items, enabled
}

func matchSnippet(sn snippetItem, filter statusFilter, query string) bool {
	return filter.accepts(sn.Enabled, sn.Selected && !sn.Global) && (strings.Contains(sn.LowerName, query) || strings.Contains(sn.LowerBody, query))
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

func matchRetained(r retainedItem, filter statusFilter, query string) bool {
	return filter.accepts(r.Enabled, false) && (strings.Contains(r.LowerName, query) || strings.Contains(r.LowerBody, query))
}
