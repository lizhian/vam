package projects

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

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
	Summary     model.ProjectSummary
	LowPriority bool
	Badge       string
	SearchBlob  string
	ID          gfx.ID
}

type skillItem struct {
	model.Skill
	LowerName   string
	RowID       gfx.ID
	RowLabel    string
	SwitchID    gfx.ID
	SwitchLabel string
}

type sourceGroup struct {
	Source       string
	Label        string
	LowerLabel   string
	HeaderID     gfx.ID
	Skills       []skillItem
	AddedCount   int
	GlobalCount  int
	EnabledCount int
	SummaryLabel string
}

type snippetItem struct {
	model.Snippet
	LowerName   string
	LowerBody   string
	RowID       gfx.ID
	RowLabel    string
	SwitchID    gfx.ID
	SwitchLabel string
}

type retainedItem struct {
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

func buildProjectItems(list []model.Project, home string, summaryOf func(string) model.ProjectSummary, idOf func(string) gfx.ID) []projectItem {
	items := make([]projectItem, 0, len(list))
	for _, proj := range list {
		title := projectTitle(proj.Path, home)
		shortPath := shortenPath(proj.Path, home)
		tools := strings.Join(proj.Tools, " · ")
		summary := summaryOf(proj.Path)
		var id gfx.ID
		if idOf != nil {
			id = idOf(proj.Path)
		}
		items = append(items, projectItem{
			Project:     proj,
			Title:       title,
			ShortPath:   shortPath,
			ToolsLabel:  tools,
			Summary:     summary,
			LowPriority: isLowPriorityPath(proj.Path, home),
			Badge:       projectBadge(summary),
			SearchBlob:  strings.ToLower(title + "\n" + shortPath + "\n" + proj.Path + "\n" + tools),
			ID:          id,
		})
	}
	sortProjectItems(items)
	return items
}

func sortProjectItems(items []projectItem) {
	slices.SortFunc(items, func(a, b projectItem) int {
		if a.Summary.Configured() != b.Summary.Configured() {
			if a.Summary.Configured() {
				return -1
			}
			return 1
		}
		if a.LowPriority != b.LowPriority {
			if !a.LowPriority {
				return -1
			}
			return 1
		}
		if cmp := strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Path, b.Path)
	})
}

func projectVisible(item projectItem, filter projectFilter, query string) bool {
	if query != "" {
		return strings.Contains(item.SearchBlob, query)
	}
	switch filter {
	case projectFilterConfigured:
		return item.Summary.Configured()
	case projectFilterCommon:
		return !item.LowPriority || item.Summary.Configured()
	default:
		return true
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
		if sk.Global {
			g.GlobalCount++
		}
		if sk.Enabled {
			g.EnabledCount++
		}
		g.Skills = append(g.Skills, skillItem{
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

func matchSkill(g sourceGroup, sk skillItem, filter statusFilter, query string) bool {
	switch filter {
	case statusFilterEnabled:
		if !sk.Enabled {
			return false
		}
	case statusFilterAdded:
		if !sk.Selected || sk.Global {
			return false
		}
	}
	if query == "" {
		return true
	}
	return strings.Contains(g.LowerLabel, query) || strings.Contains(sk.LowerName, query)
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
	switch filter {
	case statusFilterEnabled:
		if !sn.Enabled {
			return false
		}
	case statusFilterAdded:
		if !sn.Selected || sn.Global {
			return false
		}
	}
	if query == "" {
		return true
	}
	return strings.Contains(sn.LowerName, query) || strings.Contains(sn.LowerBody, query)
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
	switch filter {
	case statusFilterEnabled:
		if !r.Enabled {
			return false
		}
	case statusFilterAdded:
		return false
	}
	if query == "" {
		return true
	}
	return strings.Contains(r.LowerName, query) || strings.Contains(r.LowerBody, query)
}
