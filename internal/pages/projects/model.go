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

func buildProjectItem(proj model.Project, home string, summaryOf func(string) model.ProjectSummary, idOf func(string) gfx.ID) projectItem {
	dirTitle := projectTitle(proj.Path, home)
	title := dirTitle
	lowPriority := isLowPriorityPath(proj.Path, home)
	switch {
	case proj.TempDirName != "":
		title = proj.TempDirName
		lowPriority = false
	case proj.TempDirParent != "":
		title = proj.TempDirRel
	case proj.MainRepo != "" && proj.Branch != "":
		title = proj.Branch
	}
	shortPath := shortenPath(proj.Path, home)
	tools := strings.Join(proj.Tools, " · ")
	var summary model.ProjectSummary
	if summaryOf != nil {
		summary = summaryOf(proj.Path)
	}
	var id gfx.ID
	if idOf != nil {
		id = idOf(proj.Path)
	}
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
		ID:          id,
	}
}

func makeProjectNode(proj model.Project, home string, summaryOf func(string) model.ProjectSummary, idOf, toggleIDOf func(string) gfx.ID) projectNode {
	var toggleID gfx.ID
	if toggleIDOf != nil {
		toggleID = toggleIDOf(proj.Path)
	}
	expandPrefix := "展开工作树 "
	collapsePrefix := "收起工作树 "
	if proj.TempDirName != "" {
		expandPrefix = "展开分组 "
		collapsePrefix = "收起分组 "
	}
	return projectNode{
		projectItem:   buildProjectItem(proj, home, summaryOf, idOf),
		ToggleID:      toggleID,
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

func buildProjectTree(list []model.Project, home string, summaryOf func(string) model.ProjectSummary, idOf, toggleIDOf func(string) gfx.ID) []projectNode {
	nodes := make([]projectNode, 0, len(list))
	byPath := make(map[string]int, len(list))
	for _, proj := range list {
		if projectParent(proj) != "" {
			continue
		}
		byPath[proj.Path] = len(nodes)
		nodes = append(nodes, makeProjectNode(proj, home, summaryOf, idOf, toggleIDOf))
	}
	for _, proj := range list {
		parent := projectParent(proj)
		if parent == "" {
			continue
		}
		if parentIdx, ok := byPath[parent]; ok && parent != proj.Path {
			nodes[parentIdx].Children = append(nodes[parentIdx].Children, buildProjectItem(proj, home, summaryOf, idOf))
			continue
		}
		orphan := proj
		orphan.TempDirParent = ""
		orphan.TempDirRel = ""
		orphan.MainRepo = ""
		byPath[orphan.Path] = len(nodes)
		nodes = append(nodes, makeProjectNode(orphan, home, summaryOf, idOf, toggleIDOf))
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

func buildSourceGroups(skills []model.Skill, headerID func(string) gfx.ID, rowID, switchID func(string, string) gfx.ID) ([]sourceGroup, int) {
	bySource := map[string]*sourceGroup{}
	var order []string
	enabledTotal := 0
	for _, sk := range skills {
		if sk.Enabled {
			enabledTotal++
		}
		g := bySource[sk.Source]
		if g == nil {
			label := sk.SourceLabel
			if label == "" {
				label = sk.Source
			}
			var hid gfx.ID
			if headerID != nil {
				hid = headerID(sk.Source)
			}
			g = &sourceGroup{
				Key:        "src:" + sk.Source,
				Source:     sk.Source,
				Label:      label,
				LowerLabel: strings.ToLower(label),
				HeaderID:   hid,
			}
			bySource[sk.Source] = g
			order = append(order, sk.Source)
		}
		var rid, sid gfx.ID
		if rowID != nil {
			rid = rowID(sk.Source, sk.Name)
		}
		if switchID != nil {
			sid = switchID(sk.Source, sk.Name)
		}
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
			RowID:       rid,
			RowLabel:    "查看技能 " + g.Label + "/" + sk.Name,
			SwitchID:    sid,
			SwitchLabel: "项目技能 " + sk.Source + "/" + sk.Name,
		})
	}
	groups := make([]sourceGroup, 0, len(order))
	for _, src := range order {
		g := bySource[src]
		slices.SortFunc(g.Skills, compareSkillItems)
		if g.AddedCount > 0 {
			g.SummaryLabel = fmt.Sprintf("追加 %d · %d/%d", g.AddedCount, g.EnabledCount, len(g.Skills))
		} else {
			g.SummaryLabel = fmt.Sprintf("%d/%d", g.EnabledCount, len(g.Skills))
		}
		groups = append(groups, *g)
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

func buildSnippetItems(snippets []model.Snippet, rowID, switchID func(string) gfx.ID) ([]snippetItem, int) {
	items := make([]snippetItem, 0, len(snippets))
	enabled := 0
	for _, sn := range snippets {
		if sn.Enabled {
			enabled++
		}
		var rid, sid gfx.ID
		if rowID != nil {
			rid = rowID(sn.ID)
		}
		if switchID != nil {
			sid = switchID(sn.ID)
		}
		items = append(items, snippetItem{
			Key:         "sn:" + sn.ID,
			Snippet:     sn,
			LowerName:   strings.ToLower(sn.Name),
			LowerBody:   strings.ToLower(sn.Body),
			RowID:       rid,
			RowLabel:    "查看片段 " + sn.Name,
			SwitchID:    sid,
			SwitchLabel: "项目片段 " + sn.Name,
		})
	}
	return items, enabled
}

func matchSnippet(sn snippetItem, filter statusFilter, query string) bool {
	return filter.accepts(sn.Enabled, sn.Selected && !sn.Global) && (strings.Contains(sn.LowerName, query) || strings.Contains(sn.LowerBody, query))
}

func buildRetainedItems(retained []instructions.Snippet, rowID func(string) gfx.ID) []retainedItem {
	items := make([]retainedItem, 0, len(retained))
	for _, n := range retained {
		var rid gfx.ID
		if rowID != nil {
			rid = rowID(n.ID)
		}
		status := "未启用"
		if n.Enabled {
			status = "已启用"
		}
		items = append(items, retainedItem{
			Key:         "ret:" + n.ID,
			Snippet:     n,
			LowerName:   strings.ToLower(n.Name),
			LowerBody:   strings.ToLower(n.Body),
			RowID:       rid,
			RowLabel:    "查看保留内容 " + n.Name,
			StatusLabel: status,
		})
	}
	return items
}

func matchRetained(r retainedItem, filter statusFilter, query string) bool {
	return filter.accepts(r.Enabled, false) && (strings.Contains(r.LowerName, query) || strings.Contains(r.LowerBody, query))
}
