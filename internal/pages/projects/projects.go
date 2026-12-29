// Package projects presents project additions, not the complete agent context.
package projects

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/icons"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/kit"
	"github.com/lizhian/vam/internal/pages"
	model "github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

const (
	paneWidth      = 244
	paneMin        = 196
	paneInset      = 12
	defaultPreview = 240
)

type pageIDs struct {
	settings        gfx.ID
	refreshPane     gfx.ID
	projectSearch   gfx.ID
	filterCommon    gfx.ID
	filterConfig    gfx.ID
	filterAll       gfx.ID
	revealFolder    gfx.ID
	refreshHeader   gfx.ID
	tabSkills       gfx.ID
	tabInstructions gfx.ID
	fold            gfx.ID
	itemSearch      gfx.ID
	statusAll       gfx.ID
	statusEnabled   gfx.ID
	statusAdded     gfx.ID
	settingsName    gfx.ID
	settingsPath    gfx.ID
}

type Page struct {
	pages.Base
	tree        *gfx.Tree
	scope       gfx.Scope
	manager     *model.Manager
	invalidator *app.Invalidator
	home        string
	ids         pageIDs

	projListScope      gfx.Scope
	projToggleScope    gfx.Scope
	sourceScope        gfx.Scope
	skillRowScope      gfx.Scope
	skillSwitchScope   gfx.Scope
	snippetRowScope    gfx.Scope
	snippetSwitchScope gfx.Scope
	retainedScope      gfx.Scope
	tempEditScope      gfx.Scope
	tempDeleteScope    gfx.Scope

	loadErr, errorText, discoveryErr string
	viewErr                          error
	view                             model.View
	results                          map[string]model.SyncResult

	nodes                 []projectNode
	visibleNodes          []projectNodeVisibility
	totalProjectCount     int
	visibleProjectCount   int
	projectCountLabel     string
	selected              string
	selectedItem          projectItem
	projectFilter         projectFilter
	projectSearch         ui.Field
	projectQuery          string
	projectsDirty         bool
	projectExpanded       map[string]bool
	projectFilterExpanded map[string]bool

	tab               tabKind
	statusFilter      statusFilter
	itemSearch        ui.Field
	itemQuery         string
	groups            []sourceGroup
	snippets          []snippetItem
	retained          []retainedItem
	skillCountLabel   string
	snippetCountLabel string
	expanded          map[string]bool
	foldOverride      bool

	split        ui.SplitterState
	pane         pages.Pane
	previewSplit ui.SplitterState
	bodyBox      ui.Box
	bodyHeight   float32
	preview      previewReader

	modal       *kit.Modal
	pending     string
	observation instructions.Observation
	resolving   bool

	entered         bool
	settingsOpen    bool
	settingsEditing string
	settingsName    ui.Field
	settingsPath    ui.Field
	settingsErr     string
	tempDirs        []model.TempConversationDir
	tempDirExists   map[string]bool
	folder          pages.FolderOpener
}

func New(tree *gfx.Tree, scope gfx.Scope, config model.Config, library domain.SkillReader, invalidator *app.Invalidator) *Page {
	m, err := model.Open(config, library)
	home, _ := os.UserHomeDir()
	p := &Page{
		tree:        tree,
		scope:       scope,
		manager:     m,
		invalidator: invalidator,
		home:        home,
		results:     map[string]model.SyncResult{},
		modal:       kit.NewModal(tree, scope, "project-confirm"),
		ids: pageIDs{
			settings:        tree.ID(scope, "settings"),
			refreshPane:     tree.ID(scope, "refresh-pane"),
			projectSearch:   tree.ID(scope, "project-search"),
			filterCommon:    tree.ID(scope, "filter-common"),
			filterConfig:    tree.ID(scope, "filter-configured"),
			filterAll:       tree.ID(scope, "filter-all"),
			revealFolder:    tree.ID(scope, "reveal-folder"),
			refreshHeader:   tree.ID(scope, "refresh-header"),
			tabSkills:       tree.ID(scope, "tab-skills"),
			tabInstructions: tree.ID(scope, "tab-instructions"),
			fold:            tree.ID(scope, "fold"),
			itemSearch:      tree.ID(scope, "item-search"),
			statusAll:       tree.ID(scope, "status-all"),
			statusEnabled:   tree.ID(scope, "status-enabled"),
			statusAdded:     tree.ID(scope, "status-added"),
			settingsName:    tree.ID(scope, "settings-name"),
			settingsPath:    tree.ID(scope, "settings-path"),
		},
		projListScope:      tree.Sub(scope, tree.Name("proj-list")),
		projToggleScope:    tree.Sub(scope, tree.Name("proj-toggles")),
		sourceScope:        tree.Sub(scope, tree.Name("sources")),
		skillRowScope:      tree.Sub(scope, tree.Name("skill-rows")),
		skillSwitchScope:   tree.Sub(scope, tree.Name("skill-switches")),
		snippetRowScope:    tree.Sub(scope, tree.Name("snippet-rows")),
		snippetSwitchScope: tree.Sub(scope, tree.Name("snippet-switches")),
		retainedScope:      tree.Sub(scope, tree.Name("retained-rows")),
		tempEditScope:      tree.Sub(scope, tree.Name("temp-dir-edit")),
		tempDeleteScope:    tree.Sub(scope, tree.Name("temp-dir-delete")),
	}
	p.preview.links = tree.Sub(scope, tree.Name("preview-links"))
	if err != nil {
		p.loadErr = err.Error()
	} else {
		p.results = m.Sync()
	}
	p.split.Pos = paneWidth
	p.pane = pages.Pane{Split: &p.split, Min: paneMin, Draw: p.drawPane}
	return p
}

func (p *Page) Name() string      { return "Projects" }
func (p *Page) Pane() *pages.Pane { return &p.pane }
func (p *Page) Fields() []*ui.Field {
	return []*ui.Field{&p.projectSearch, &p.itemSearch, &p.settingsName, &p.settingsPath}
}

func (p *Page) Enter() {
	p.entered = true
	p.refresh()
}

func (p *Page) BeforeLeave() bool {
	p.closeSettings()
	return true
}

func (p *Page) Sync() {
	if p.manager == nil {
		return
	}
	p.results = p.manager.Sync()
	p.refreshSummaries()
	p.reloadView()
}

// The manager has already applied a local edit. Only refresh the affected
// view. Other projects reconcile on explicit refresh or a shared asset change.
func (p *Page) selectionChanged(kind tabKind, err error) {
	p.errorText = ""
	result := p.results[p.selected]
	if kind == tabSkills {
		result.Skills = err
	} else {
		result.Instructions = err
	}
	p.results[p.selected] = result
	p.refreshSummaries()
	p.reloadView()
}

func (p *Page) refreshAndSync() {
	if p.manager == nil {
		return
	}
	p.results = p.manager.Sync()
	p.refresh()
	if p.settingsOpen {
		p.reloadTempDirs()
	}
}

func (p *Page) Wake() {
	if err := p.folder.Wake(); err != nil {
		p.result(err)
	}
}

func (p *Page) refresh() {
	if p.manager == nil {
		return
	}
	list, err := p.manager.Discover()
	p.discoveryErr = ""
	if err != nil {
		p.discoveryErr = err.Error()
	}
	p.nodes = buildProjectTree(
		list,
		p.home,
		p.manager.Summary,
		func(path string) gfx.ID { return p.tree.ID(p.projListScope, path) },
		func(path string) gfx.ID { return p.tree.ID(p.projToggleScope, path) },
	)
	total := 0
	for _, node := range p.nodes {
		total += 1 + len(node.Children)
	}
	p.totalProjectCount = total
	p.projectsDirty = true
	p.recomputeVisibleProjects()

	if item, ok := p.findProjectItem(p.selected); ok {
		p.selectedItem = item
	} else {
		p.selectInitialProject()
	}
	p.reloadView()
}

func (p *Page) findProjectItem(path string) (projectItem, bool) {
	for _, node := range p.nodes {
		if node.Path == path {
			return node.projectItem, true
		}
		for _, child := range node.Children {
			if child.Path == path {
				return child, true
			}
		}
	}
	return projectItem{}, false
}

func (p *Page) selectInitialProject() {
	p.selected = ""
	p.selectedItem = projectItem{}
	for i, node := range p.nodes {
		if i >= len(p.visibleNodes) || !p.visibleNodes[i].show {
			continue
		}
		vis := p.visibleNodes[i]
		if vis.parentMatch {
			p.selected = node.Path
			p.selectedItem = node.projectItem
			return
		}
		for j, child := range node.Children {
			if j < len(vis.children) && vis.children[j] {
				p.selected = child.Path
				p.selectedItem = child
				return
			}
		}
		p.selected = node.Path
		p.selectedItem = node.projectItem
		return
	}
}

func (p *Page) refreshSummaries() {
	if p.manager == nil || len(p.nodes) == 0 {
		return
	}
	for i := range p.nodes {
		p.nodes[i].Summary = p.manager.Summary(p.nodes[i].Path)
		p.nodes[i].Badge = projectBadge(p.nodes[i].Summary)
		for j := range p.nodes[i].Children {
			c := &p.nodes[i].Children[j]
			c.Summary = p.manager.Summary(c.Path)
			c.Badge = projectBadge(c.Summary)
		}
	}
	refreshProjectTreeFlags(p.nodes)
	sortProjectTree(p.nodes)
	if item, ok := p.findProjectItem(p.selected); ok {
		p.selectedItem = item
	}
	p.projectsDirty = true
	p.recomputeVisibleProjects()
}

func (p *Page) selectProject(path string) {
	if p.settingsOpen {
		p.closeSettings()
	}
	if p.selected == path {
		return
	}
	p.selected = path
	if item, ok := p.findProjectItem(path); ok {
		p.selectedItem = item
	} else {
		p.selectedItem = projectItem{}
	}
	p.errorText = ""
	p.expanded = nil
	p.foldOverride = false
	p.preview.close()
	p.reloadView()
}

func (p *Page) reloadView() {
	if p.manager == nil || p.selected == "" {
		p.view = model.View{}
		p.viewErr = nil
		p.groups = nil
		p.snippets = nil
		p.retained = nil
		p.skillCountLabel = "0/0"
		p.snippetCountLabel = "0/0"
		return
	}
	v, err := p.manager.View(p.selected)
	p.view = v
	p.viewErr = err
	if err != nil {
		p.groups = nil
		p.snippets = nil
		p.retained = nil
		p.skillCountLabel = "0/0"
		p.snippetCountLabel = "0/0"
		return
	}
	groups, enabledSkills := buildSourceGroups(
		v.Skills,
		func(source string) gfx.ID { return p.tree.ID(p.sourceScope, source) },
		func(source, name string) gfx.ID {
			return p.tree.ID(p.tree.Sub(p.skillRowScope, p.tree.Name(source)), name)
		},
		func(source, name string) gfx.ID {
			return p.tree.ID(p.tree.Sub(p.skillSwitchScope, p.tree.Name(source)), name)
		},
	)
	p.groups = groups
	p.skillCountLabel = fmt.Sprintf("%d/%d", enabledSkills, len(v.Skills))

	snippets, enabledSnippets := buildSnippetItems(
		v.Snippets,
		func(id string) gfx.ID { return p.tree.ID(p.snippetRowScope, id) },
		func(id string) gfx.ID { return p.tree.ID(p.snippetSwitchScope, id) },
	)
	p.snippets = snippets
	p.snippetCountLabel = fmt.Sprintf("%d/%d", enabledSnippets, len(v.Snippets))

	p.retained = buildRetainedItems(
		v.Retained,
		func(id string) gfx.ID { return p.tree.ID(p.retainedScope, id) },
	)
}

func (p *Page) result(err error) {
	p.errorText = ""
	if err != nil {
		p.errorText = err.Error()
	}
}

func (p *Page) filterProjects() {
	query := strings.ToLower(strings.TrimSpace(p.projectSearch.Text()))
	if query != p.projectQuery {
		p.projectQuery = query
		p.projectFilterExpanded = nil
		p.recomputeVisibleProjects()
	} else if p.projectsDirty {
		p.recomputeVisibleProjects()
	}
}

func (p *Page) recomputeVisibleProjects() {
	p.projectsDirty = false
	if cap(p.visibleNodes) < len(p.nodes) {
		p.visibleNodes = make([]projectNodeVisibility, len(p.nodes))
	} else {
		p.visibleNodes = p.visibleNodes[:len(p.nodes)]
	}
	visible := 0
	for i, node := range p.nodes {
		computeNodeVisibility(node, p.projectFilter, p.projectQuery, &p.visibleNodes[i])
		if p.visibleNodes[i].show {
			visible += 1 + p.visibleNodes[i].visibleChildren
		}
	}
	p.visibleProjectCount = visible
	if visible == p.totalProjectCount {
		p.projectCountLabel = fmt.Sprintf("%d", p.totalProjectCount)
	} else {
		p.projectCountLabel = fmt.Sprintf("%d/%d", visible, p.totalProjectCount)
	}
}

func (p *Page) inProjectFilterMode() bool {
	return p.projectQuery != "" || p.projectFilter == projectFilterConfigured
}

func (p *Page) isProjectNodeOpen(node projectNode, vis projectNodeVisibility) bool {
	if p.inProjectFilterMode() {
		if open, ok := p.projectFilterExpanded[node.Path]; ok {
			return open
		}
		if vis.childMatched {
			return true
		}
	}
	if open, ok := p.projectExpanded[node.Path]; ok {
		return open
	}
	return node.HasConfiguredChild
}

func (p *Page) toggleProjectNode(path string, open bool) {
	if p.inProjectFilterMode() {
		if p.projectFilterExpanded == nil {
			p.projectFilterExpanded = map[string]bool{}
		}
		p.projectFilterExpanded[path] = !open
		return
	}
	if p.projectExpanded == nil {
		p.projectExpanded = map[string]bool{}
	}
	p.projectExpanded[path] = !open
}

func (p *Page) filterItems() {
	query := strings.ToLower(strings.TrimSpace(p.itemSearch.Text()))
	if query != p.itemQuery {
		p.itemQuery = query
		p.foldOverride = false
	}
}

func (p *Page) drawPane(f ui.C, theme gfx.Theme, width float32) {
	if !p.entered {
		p.Enter()
	}
	p.filterProjects()
	ui.Column(f).Width(width).Background(theme.Card).Children(func() {
		ui.Row(f).Height(kit.Titlebar).PadSides(0, paneInset, 0, paneInset).Items(ui.Center).Gap(6).MovesWindow().Children(func() {
			ui.Text(f, p.projectCountLabel).FontSize(11).Muted().Basis(0).Grow(1).Ellipsis()
			if kit.IconButton(f, theme, kit.IconButtonSpec{
				ID:     p.ids.settings,
				Label:  "项目设置",
				Icon:   icons.Settings,
				Active: p.settingsOpen,
			}) {
				p.toggleSettings()
			}
			if kit.IconButton(f, theme, kit.IconButtonSpec{
				ID:    p.ids.refreshPane,
				Label: "刷新项目",
				Icon:  icons.RefreshCw,
			}) {
				p.refreshAndSync()
			}
		})
		ui.Column(f).PadSides(0, paneInset, 8, paneInset).Children(func() {
			ui.TextField(f, &p.projectSearch, "搜索项目", "搜索项目名称或路径…", ui.WithID(p.ids.projectSearch)).FillWidth()
		})
		ui.Row(f).PadSides(0, paneInset, 8, paneInset).Gap(4).Items(ui.Center).Children(func() {
			p.projectFilterButton(f, theme, p.ids.filterCommon, projectFilterCommon, "常用")
			p.projectFilterButton(f, theme, p.ids.filterConfig, projectFilterConfigured, "已配置")
			p.projectFilterButton(f, theme, p.ids.filterAll, projectFilterAll, "全部")
		})
		ui.Scroll(f.Key("projects-list")).Grow(1).FillWidth().PadSides(2, 8, 12, 8).Gap(2).Children(func() {
			for i, node := range p.nodes {
				vis := p.visibleNodes[i]
				if !vis.show {
					continue
				}
				if vis.visibleChildren == 0 {
					p.drawProjectCard(f.Key(node.Path), theme, node.projectItem, "", false, false)
					continue
				}
				open := p.isProjectNodeOpen(node, vis)
				marker := "▶"
				toggleLabel := node.ExpandLabel
				if open {
					marker = "▼"
					toggleLabel = node.CollapseLabel
				}
				ui.Row(f.Key(node.Path)).FillWidth().Items(ui.Center).Gap(2).Children(func() {
					toggle := ui.Row(f).Width(18).Height(24).Radius(4).Center().Shrink(0).
						Hover(ui.Look{}.Background(theme.Hover)).
						HitWith(node.ToggleID, toggleLabel, gfx.HitOptions{
							Role:       gfx.RoleButton,
							Cursor:     gfx.PointerCursorHand,
							Expandable: true,
							Expanded:   open,
						})
					if toggle.Children(func() {
						ui.Text(f, marker).FontSize(8).Muted()
					}).Clicked() {
						p.toggleProjectNode(node.Path, open)
					}
					p.drawProjectCard(f, theme, node.projectItem, vis.childCountLabel, true, false)
				})
				if !open {
					continue
				}
				for j, child := range node.Children {
					if !vis.children[j] {
						continue
					}
					ui.Row(f.Key(child.Path)).FillWidth().PadSides(0, 0, 0, 20).Children(func() {
						p.drawProjectCard(f, theme, child, "", true, true)
					})
				}
			}
			if len(p.nodes) == 0 {
				ui.Paragraph(f, "未发现可用的本地项目。", 3).FontSize(12).Muted().Pad(8)
			} else if p.visibleProjectCount == 0 {
				msg := "没有匹配的项目。"
				if p.projectQuery == "" && p.projectFilter == projectFilterCommon {
					msg = "当前“常用”视图无可显示项目，可搜索或切至“全部”。"
				}
				ui.Paragraph(f, msg, 3).FontSize(12).Muted().Pad(8)
			}
		})
	})
}

func (p *Page) drawProjectCard(f ui.C, theme gfx.Theme, item projectItem, countLabel string, inRow, compact bool) {
	selected := !p.settingsOpen && item.Path == p.selected
	card := ui.Column(f)
	if inRow {
		card = card.Basis(0).Grow(1)
	} else {
		card = card.FillWidth()
	}
	if compact {
		card = card.PadSides(5, 8, 5, 8)
	} else {
		card = card.PadSides(6, 8, 6, 8)
	}
	card = card.Radius(6).Gap(2).
		Hover(ui.Look{}.Background(theme.Hover)).
		HitWith(item.ID, item.SelectLabel, gfx.HitOptions{
			Role:     gfx.RoleButton,
			Cursor:   gfx.PointerCursorHand,
			Selected: selected,
		})
	if selected {
		card = card.Background(theme.Secondary)
	}
	if card.Children(func() {
		ui.Row(f).FillWidth().Items(ui.Center).Gap(6).Children(func() {
			title := ui.Text(f, item.Title).FontSize(12).Basis(0).Grow(1).Ellipsis()
			if selected {
				title.Bold()
			}
			if countLabel != "" {
				ui.Text(f, countLabel).FontSize(10).Muted().Shrink(0)
			}
			if item.Badge != "" {
				ui.Text(f, item.Badge).FontSize(10).Color(theme.Success).Shrink(0)
			}
		})
		ui.Row(f).FillWidth().Items(ui.Center).Gap(6).Children(func() {
			ui.Text(f, item.ShortPath).FontSize(10).Muted().Basis(0).Grow(1).Ellipsis()
			if item.ToolsLabel != "" {
				ui.Text(f, item.ToolsLabel).FontSize(10).Muted().Shrink(0)
			}
		})
	}).Clicked() {
		p.selectProject(item.Path)
	}
}

func (p *Page) projectFilterButton(f ui.C, theme gfx.Theme, id gfx.ID, kind projectFilter, label string) {
	active := p.projectFilter == kind
	chip := ui.Row(f).Radius(6).PadSides(4, 8, 4, 8).Center().
		Hover(ui.Look{}.Background(theme.Hover)).
		HitWith(id, "项目筛选 "+label, gfx.HitOptions{
			Role:     gfx.RoleRadio,
			Cursor:   gfx.PointerCursorHand,
			Checked:  active,
			Selected: active,
		})
	if active {
		chip = chip.Background(theme.Secondary)
	}
	if chip.Children(func() {
		text := ui.Text(f, label).FontSize(11)
		if active {
			text.Color(theme.Foreground)
		} else {
			text.Muted()
		}
	}).Clicked() {
		if p.projectFilter != kind {
			p.projectFilter = kind
			p.projectFilterExpanded = nil
			p.projectsDirty = true
			p.recomputeVisibleProjects()
		}
	}
}

func (p *Page) Header(f ui.C, theme gfx.Theme) {
	if p.settingsOpen {
		p.drawSettingsHeader(f, theme)
		return
	}
	ui.Column(f).Height(32).Shrink(0).FillWidth().Children(func() {
		ui.Row(f).Basis(0).Grow(1).FillWidth().PadSides(0, 8, 0, 16).Gap(8).Items(ui.Center).MovesWindow().Children(func() {
			if p.selected == "" {
				ui.Text(f, p.Name()).FontSize(12).Bold().Basis(0).Grow(1).Ellipsis()
				return
			}
			title := p.selectedItem.Title
			if title == "" {
				title = filepath.Base(p.selected)
			}
			ui.Text(f, title).FontSize(12).Bold().Basis(0).Grow(1).Ellipsis()
			if p.selectedItem.ToolsLabel != "" {
				ui.Text(f, p.selectedItem.ToolsLabel).FontSize(11).Muted().Shrink(0)
			}
			if kit.IconButton(f, theme, kit.IconButtonSpec{
				ID:       p.ids.revealFolder,
				Label:    "打开项目目录",
				Icon:     icons.FolderOpen,
				Disabled: p.folder.Busy(),
			}) {
				target := p.selected
				p.folder.Open(p.invalidator, func() (string, error) { return target, nil })
			}
			if kit.IconButton(f, theme, kit.IconButtonSpec{
				ID:    p.ids.refreshHeader,
				Label: "同步项目",
				Icon:  icons.RefreshCw,
			}) {
				p.refreshAndSync()
			}
		})
		ui.Row(f).Height(1).Shrink(0).FillWidth().Background(theme.Border)
	})
}

func (p *Page) Content(f ui.C, theme gfx.Theme) {
	p.preview.slotted = false
	p.bodyBox = ui.Box{}
	if !p.entered {
		p.Enter()
	}
	if p.settingsOpen {
		p.drawSettingsContent(f, theme)
		return
	}
	p.filterItems()

	ui.Column(f).Grow(1).FillWidth().PadSides(10, 16, 10, 16).Gap(8).Children(func() {
		if p.loadErr != "" {
			ui.Paragraph(f, p.loadErr, 6).FontSize(13).Color(theme.Danger)
			return
		}
		if p.selected == "" {
			if p.discoveryErr != "" {
				p.alertBanner(f, theme, "项目发现部分失败："+p.discoveryErr, "", false)
			}
			ui.Paragraph(f, "从左侧选择一个本地项目。", 3).FontSize(13).Muted()
			return
		}

		pathText := p.selectedItem.ShortPath
		if pathText == "" {
			pathText = shortenPath(p.selected, p.home)
		}
		ui.Text(f, pathText).FontSize(11).Muted().FillWidth().Ellipsis()

		if p.discoveryErr != "" {
			p.alertBanner(f, theme, "项目发现部分失败："+p.discoveryErr, "", false)
		}
		if p.errorText != "" {
			p.alertBanner(f, theme, p.errorText, "", true)
		}
		if syncErr := p.results[p.selected].Err(); syncErr != nil {
			if p.alertBanner(f, theme, "项目更新失败："+syncErr.Error(), "重试项目更新", true) {
				p.results[p.selected] = p.manager.Retry(p.selected)
				p.refreshSummaries()
				p.reloadView()
			}
		}
		if p.viewErr != nil {
			p.alertBanner(f, theme, p.viewErr.Error(), "", true)
			return
		}
		if p.view.Paused {
			if p.alertBanner(f, theme, "项目 AGENTS.md 已被外部修改，已暂停自动生成。", "处理项目外部修改", true) {
				p.resolve()
			}
		}

		ui.Row(f).FillWidth().Items(ui.Center).Gap(6).Children(func() {
			p.tabButton(f, theme, p.ids.tabSkills, tabSkills, "项目技能", p.skillCountLabel)
			p.tabButton(f, theme, p.ids.tabInstructions, tabInstructions, "项目指令", p.snippetCountLabel)
			ui.Spacer(f)
			if p.tab == tabSkills {
				p.drawFoldButton(f, theme)
			}
		})

		placeholder := "搜索技能或来源…"
		if p.tab == tabInstructions {
			placeholder = "搜索指令片段…"
		}
		ui.Flow(f).FillWidth().Gap(6).LineGap(6).Children(func() {
			ui.Row(f).Basis(0).Grow(1).MinWidth(160).Children(func() {
				ui.TextField(f, &p.itemSearch, "搜索项目内容", placeholder, ui.WithID(p.ids.itemSearch)).FillWidth()
			})
			ui.Row(f).Shrink(0).Gap(4).Items(ui.Center).Children(func() {
				p.statusFilterButton(f, theme, p.ids.statusAll, statusFilterAll, "全部")
				p.statusFilterButton(f, theme, p.ids.statusEnabled, statusFilterEnabled, "已启用")
				p.statusFilterButton(f, theme, p.ids.statusAdded, statusFilterAdded, "项目追加")
			})
		})

		body := ui.Column(f).Grow(1).FillWidth().Children(func() {
			if !p.preview.open {
				p.drawListScroll(f, theme, false)
				return
			}
			if p.previewSplit.Pos <= 0 {
				p.previewSplit.Pos = p.initialListHeight()
			}
			p.drawListScroll(f, theme, true)
			ui.Splitter(f, &p.previewSplit).Mins(previewMinHeight, previewMinHeight)
			p.drawPreviewPanel(f, theme)
		})
		p.bodyBox = body

		ui.Divider(f).Background(theme.Border)
		ui.Paragraph(f, "仅管理全局继承与本项目追加；父目录规则也可能生效。全局指令需由工具配置加载，开启不代表已加载。", 3).
			FontSize(11).Muted().FillWidth()
	})
}

func (p *Page) initialListHeight() float32 {
	if p.bodyHeight <= previewMinHeight+defaultPreview+kit.SplitterWidth {
		return previewMinHeight
	}
	return p.bodyHeight - defaultPreview - kit.SplitterWidth
}

func (p *Page) drawListScroll(f ui.C, theme gfx.Theme, split bool) {
	key := "project-skills-scroll"
	if p.tab == tabInstructions {
		key = "project-instructions-scroll"
	}
	scroll := ui.Scroll(f.Key(key)).FillWidth().PadSides(2, 4, 4, 0).Gap(2)
	if split {
		scroll = scroll.Height(p.previewSplit.Pos)
	} else {
		scroll = scroll.Grow(1)
	}
	scroll.Children(func() {
		if p.tab == tabInstructions {
			p.instructions(f, theme)
		} else {
			p.skills(f, theme)
		}
	})
}

func (p *Page) drawPreviewPanel(f ui.C, theme gfx.Theme) {
	ui.Column(f).Grow(1).FillWidth().Gap(6).PadSides(6, 0, 0, 0).Children(func() {
		ui.Row(f).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(f, p.preview.title).FontSize(12).Bold().Shrink(1).Ellipsis()
			if p.preview.subtitle != "" {
				ui.Text(f, p.preview.subtitle).FontSize(11).Muted().Basis(0).Grow(1).Ellipsis()
			} else {
				ui.Spacer(f)
			}
			if ui.Button(f, "关闭预览").Outline().XSmall().Shrink(0).Clicked() {
				p.preview.close()
			}
		})
		if p.preview.err != nil {
			ui.Paragraph(f, p.preview.err.Error(), 4).FontSize(12).Color(theme.Danger).FillWidth()
			return
		}
		p.preview.slot = ui.Slot(f).Grow(1).FillWidth()
		p.preview.slotted = true
	})
}

func (p *Page) alertBanner(f ui.C, theme gfx.Theme, message, action string, danger bool) bool {
	clicked := false
	color := theme.MutedForeground
	if danger {
		color = theme.Danger
	}
	ui.Row(f).FillWidth().PadSides(6, 10, 6, 10).Radius(6).Background(theme.Card).Border(1, theme.Border).
		Items(ui.Center).Gap(8).Children(func() {
		ui.Paragraph(f, message, 3).FontSize(11).Color(color).Basis(0).Grow(1)
		if action != "" && ui.Button(f, action).XSmall().Shrink(0).Clicked() {
			clicked = true
		}
	})
	return clicked
}

func (p *Page) tabButton(f ui.C, theme gfx.Theme, id gfx.ID, kind tabKind, label, count string) {
	active := p.tab == kind
	tab := ui.Row(f).PadSides(5, 10, 5, 10).Radius(6).Items(ui.Center).
		Hover(ui.Look{}.Background(theme.Hover)).
		HitWith(id, label, gfx.HitOptions{
			Role:     gfx.RoleTab,
			Value:    label,
			Selected: active,
			Cursor:   gfx.PointerCursorHand,
		})
	if active {
		tab = tab.Background(theme.Secondary)
	}
	if tab.Children(func() {
		ui.Row(f).Items(ui.Center).Gap(6).Children(func() {
			txt := ui.Text(f, label).FontSize(12)
			if active {
				txt.Bold()
			} else {
				txt.Muted()
			}
			ui.Text(f, count).FontSize(11).Muted()
		})
	}).Clicked() && p.tab != kind {
		p.tab = kind
		p.foldOverride = false
		p.preview.close()
	}
}

func (p *Page) statusFilterButton(f ui.C, theme gfx.Theme, id gfx.ID, kind statusFilter, label string) {
	active := p.statusFilter == kind
	chip := ui.Row(f).Radius(6).PadSides(4, 8, 4, 8).Center().
		Hover(ui.Look{}.Background(theme.Hover)).
		HitWith(id, "状态筛选 "+label, gfx.HitOptions{
			Role:     gfx.RoleRadio,
			Cursor:   gfx.PointerCursorHand,
			Checked:  active,
			Selected: active,
		})
	if active {
		chip = chip.Background(theme.Secondary)
	}
	if chip.Children(func() {
		text := ui.Text(f, label).FontSize(11)
		if active {
			text.Color(theme.Foreground)
		} else {
			text.Muted()
		}
	}).Clicked() && p.statusFilter != kind {
		p.statusFilter = kind
		p.foldOverride = false
	}
}

func (p *Page) drawFoldButton(f ui.C, theme gfx.Theme) {
	hasVisible := false
	anyOpen := false
	for _, g := range p.groups {
		if !p.groupHasVisibleSkills(g) {
			continue
		}
		hasVisible = true
		if p.isGroupOpen(g) {
			anyOpen = true
			break
		}
	}
	spec := kit.IconButtonSpec{
		ID:       p.ids.fold,
		Label:    "全部展开",
		Icon:     icons.ChevronsUpDown,
		Disabled: !hasVisible,
	}
	if anyOpen {
		spec.Label = "全部收起"
		spec.Icon = icons.ChevronsDownUp
	}
	if kit.IconButton(f, theme, spec) {
		p.foldOverride = true
		if p.expanded == nil {
			p.expanded = map[string]bool{}
		}
		for _, g := range p.groups {
			p.expanded[g.Source] = !anyOpen
		}
	}
}

func (p *Page) groupHasVisibleSkills(g sourceGroup) bool {
	for _, sk := range g.Skills {
		if matchSkill(g, sk, p.statusFilter, p.itemQuery) {
			return true
		}
	}
	return false
}

func (p *Page) isGroupOpen(g sourceGroup) bool {
	if open, ok := p.expanded[g.Source]; ok {
		return open
	}
	if (p.itemQuery != "" || p.statusFilter != statusFilterAll) && !p.foldOverride {
		return true
	}
	return g.AddedCount > 0
}

func (p *Page) toggleGroup(g sourceGroup) {
	open := p.isGroupOpen(g)
	if p.expanded == nil {
		p.expanded = map[string]bool{}
	}
	if (p.itemQuery != "" || p.statusFilter != statusFilterAll) && !p.foldOverride {
		for _, item := range p.groups {
			if p.groupHasVisibleSkills(item) {
				p.expanded[item.Source] = true
			}
		}
	}
	p.foldOverride = true
	p.expanded[g.Source] = !open
}

func projectSwitch(f ui.C, theme gfx.Theme, id gfx.ID, label string, enabled, global bool) bool {
	_, hitHeight := components.SwitchHitExtent(theme, true)
	var toggle ui.Box
	ui.Row(f).Shrink(0).Height(hitHeight).Items(ui.Center).PadSides(0, 8, 0, 2).Clip().Children(func() {
		toggle = kit.EnableSwitch(f, theme, kit.EnableSwitchSpec{
			ID:       id,
			Label:    label,
			State:    kit.EnableStateOf(enabled),
			Disabled: global,
		})
	})
	return !global && toggle.Clicked()
}

func (p *Page) skills(f ui.C, theme gfx.Theme) {
	if len(p.view.Skills) == 0 {
		ui.Paragraph(f, "暂无可用技能（过期技能已隐藏）。", 3).FontSize(12).Muted().Pad(6)
		return
	}
	drawnGroups := 0
	for _, g := range p.groups {
		if !p.groupHasVisibleSkills(g) {
			continue
		}
		drawnGroups++
		open := p.isGroupOpen(g)
		marker := "▶"
		if open {
			marker = "▼"
		}
		header := ui.Row(f.Key("src:"+g.Source)).FillWidth().PadSides(6, 8, 6, 8).Radius(6).
			Items(ui.Center).Gap(6).
			Hover(ui.Look{}.Background(theme.Hover)).
			HitWith(g.HeaderID, g.Label, gfx.HitOptions{
				Role:       gfx.RoleButton,
				Cursor:     gfx.PointerCursorHand,
				Expandable: true,
				Expanded:   open,
			})
		if header.Children(func() {
			ui.Text(f, marker).FontSize(8).Muted().Width(12)
			ui.Text(f, g.Label).FontSize(12).Bold().Basis(0).Grow(1).Ellipsis()
			ui.Text(f, g.SummaryLabel).FontSize(11).Muted().Shrink(0)
		}).Clicked() {
			p.toggleGroup(g)
		}
		if !open {
			continue
		}
		for _, sk := range g.Skills {
			if !matchSkill(g, sk, p.statusFilter, p.itemQuery) {
				continue
			}
			key := sk.Source + "/" + sk.Name
			active := p.preview.open && p.preview.kind == previewSkill && p.preview.key == key
			ui.Row(f.Key("sk:" + key)).FillWidth().Items(ui.Center).Gap(4).Children(func() {
				row := ui.Row(f).Basis(0).Grow(1).PadSides(5, 8, 5, 24).Radius(6).Items(ui.Center).Gap(6).
					Hover(ui.Look{}.Background(theme.Hover)).
					HitWith(sk.RowID, sk.RowLabel, gfx.HitOptions{
						Role:     gfx.RoleButton,
						Cursor:   gfx.PointerCursorHand,
						Selected: active,
					})
				if active {
					row = row.Background(theme.Secondary)
				}
				if row.Children(func() {
					ui.Text(f, sk.Name).FontSize(12).Basis(0).Grow(1).Ellipsis()
					if sk.Global {
						ui.Text(f, "全局").FontSize(11).Muted().Shrink(0)
					} else if sk.Selected {
						ui.Text(f, "追加").FontSize(11).Color(theme.Success).Shrink(0)
					}
				}).Clicked() {
					p.openSkillPreview(g.Label, sk.Skill)
				}
				if projectSwitch(f, theme, sk.SwitchID, sk.SwitchLabel, sk.Enabled, sk.Global) {
					if p.expanded == nil {
						p.expanded = map[string]bool{}
					}
					p.expanded[g.Source] = true
					p.selectionChanged(tabSkills, p.manager.SetSkill(p.selected, sk.Source, sk.Name, !sk.Enabled))
				}
			})
		}
	}
	if drawnGroups == 0 {
		ui.Paragraph(f, "没有匹配的技能。", 3).FontSize(12).Muted().Pad(6)
	}
}

func (p *Page) instructions(f ui.C, theme gfx.Theme) {
	statusText := "项目 AGENTS.md 状态：未接管（首次追加片段时确认）"
	statusColor := theme.MutedForeground
	if p.view.Paused {
		statusText = "项目 AGENTS.md 状态：外部修改 · 已暂停生成"
		statusColor = theme.Danger
	} else if p.view.Initialized {
		statusText = "项目 AGENTS.md 状态：已接管自动生成"
	}
	ui.Paragraph(f, statusText, 2).FontSize(11).Color(statusColor).PadSides(2, 4, 4, 4).FillWidth()

	if len(p.snippets) == 0 && len(p.retained) == 0 {
		ui.Paragraph(f, "请先在 AGENTS.md 页面创建指令片段。", 3).FontSize(12).Muted().Pad(6)
		return
	}

	shownSnippets := 0
	for _, sn := range p.snippets {
		if !matchSnippet(sn, p.statusFilter, p.itemQuery) {
			continue
		}
		shownSnippets++
		active := p.preview.open && p.preview.kind == previewSnippet && p.preview.key == sn.ID
		ui.Row(f.Key("sn:" + sn.ID)).FillWidth().Items(ui.Center).Gap(4).Children(func() {
			row := ui.Row(f).Basis(0).Grow(1).PadSides(5, 8, 5, 8).Radius(6).Items(ui.Center).Gap(6).
				Hover(ui.Look{}.Background(theme.Hover)).
				HitWith(sn.RowID, sn.RowLabel, gfx.HitOptions{
					Role:     gfx.RoleButton,
					Cursor:   gfx.PointerCursorHand,
					Selected: active,
				})
			if active {
				row = row.Background(theme.Secondary)
			}
			if row.Children(func() {
				ui.Text(f, sn.Name).FontSize(12).Basis(0).Grow(1).Ellipsis()
				if sn.Global {
					ui.Text(f, "全局").FontSize(11).Muted().Shrink(0)
				} else if sn.Selected {
					ui.Text(f, "追加").FontSize(11).Color(theme.Success).Shrink(0)
				}
			}).Clicked() {
				subtitle := "项目片段"
				if sn.Global {
					subtitle = "全局继承"
				} else if sn.Selected {
					subtitle = "项目追加"
				}
				p.preview.show(previewSnippet, sn.ID, sn.Name, subtitle, sn.Body, nil)
			}
			if projectSwitch(f, theme, sn.SwitchID, sn.SwitchLabel, sn.Enabled, sn.Global) {
				err := p.manager.SetSnippet(p.selected, sn.ID, !sn.Enabled)
				if errors.Is(err, model.ErrTakeover) {
					p.pending = sn.ID
					p.resolving = false
					obs, obsErr := p.manager.Observe(p.selected)
					if obsErr == nil {
						p.observation = obs
						p.modal.Open = true
					}
					p.result(obsErr)
				} else {
					p.selectionChanged(tabInstructions, err)
				}
			}
		})
	}

	var matchedRetained []retainedItem
	for _, r := range p.retained {
		if matchRetained(r, p.statusFilter, p.itemQuery) {
			matchedRetained = append(matchedRetained, r)
		}
	}
	if len(matchedRetained) > 0 {
		ui.Slot(f).Height(6)
		ui.Divider(f).Background(theme.Border)
		ui.Text(f, "本项目保留内容").FontSize(11).Bold().Muted().PadSides(6, 4, 2, 4)
		for _, r := range matchedRetained {
			active := p.preview.open && p.preview.kind == previewRetained && p.preview.key == r.ID
			row := ui.Row(f.Key("ret:"+r.ID)).FillWidth().PadSides(5, 8, 5, 8).Radius(6).Items(ui.Center).Gap(6).
				Hover(ui.Look{}.Background(theme.Hover)).
				HitWith(r.RowID, r.RowLabel, gfx.HitOptions{
					Role:     gfx.RoleButton,
					Cursor:   gfx.PointerCursorHand,
					Selected: active,
				})
			if active {
				row = row.Background(theme.Secondary)
			}
			if row.Children(func() {
				ui.Text(f, r.Name).FontSize(12).Basis(0).Grow(1).Ellipsis()
				ui.Text(f, r.StatusLabel).FontSize(11).Muted().Shrink(0)
			}).Clicked() {
				p.preview.show(previewRetained, r.ID, r.Name, "本项目保留内容 · "+r.StatusLabel, r.Body, nil)
			}
		}
	}

	if shownSnippets == 0 && len(matchedRetained) == 0 {
		msg := "没有匹配的指令片段。"
		if len(p.snippets) == 0 && p.statusFilter == statusFilterAdded {
			msg = "请先在 AGENTS.md 页面创建指令片段。"
		}
		ui.Paragraph(f, msg, 3).FontSize(12).Muted().Pad(6)
	}
}

func (p *Page) openSkillPreview(sourceLabel string, skill model.Skill) {
	doc, err := p.manager.Document(skill.SkillRef)
	key := skill.Source + "/" + skill.Name
	subtitle := sourceLabel
	if skill.Global {
		subtitle += " · 全局继承"
	} else if skill.Selected {
		subtitle += " · 项目追加"
	}
	p.preview.show(previewSkill, key, skill.Name, subtitle, formatSkillMarkdown(doc, skill.Name), err)
}

func (p *Page) resolve() {
	var err error
	p.observation, err = p.manager.Observe(p.selected)
	p.result(err)
	if err == nil {
		p.resolving = true
		p.modal.Open = true
	}
}

func (p *Page) Overlay(canvas *gfx.Canvas, theme gfx.Theme) {
	if p.settingsOpen {
		return
	}
	if !p.preview.open && p.bodyBox.Valid() {
		p.bodyHeight = p.bodyBox.Rect().Height
	}
	p.preview.paint(canvas, theme)
}

func (p *Page) Scroll(event gfx.ScrollEvent) gfx.EventResult {
	if p.settingsOpen {
		return gfx.EventResult{}
	}
	return p.preview.handleScroll(event)
}

func (p *Page) Pointer(event gfx.PointerEvent) gfx.EventResult {
	if p.settingsOpen {
		return gfx.EventResult{}
	}
	return p.preview.handlePointer(event)
}

func (p *Page) Shortcut(event gfx.KeyEvent) gfx.EventResult {
	if p.settingsOpen {
		return gfx.EventResult{}
	}
	return p.preview.handleShortcut(event)
}

func (p *Page) Dialog(f ui.C, theme gfx.Theme) {
	title := "确认接管项目 AGENTS.md"
	if p.resolving {
		title = "处理项目外部修改"
	}
	p.modal.Draw(f, kit.ModalSpec{Title: title, Width: 520}, func() {
		ui.Paragraph(f, "现有正文将保留在此项目，不进入公共片段库。外部修改会暂停后续生成。", 4).FontSize(12).Muted()
		body := string(p.observation.Body)
		if p.observation.Missing {
			body = "（文件不存在）"
		}
		ui.Scroll(f.Key("project-confirm-body")).Height(260).FillWidth().Pad(10).Radius(6).
			Background(theme.Card).Border(1, theme.Border).Children(func() {
			ui.Paragraph(f, body, max(1, strings.Count(body, "\n")+1)+len([]rune(body))/20).FontSize(12)
		})
	}, func() {
		cancelLabel := "取消接管"
		if p.resolving {
			cancelLabel = "取消"
		}
		if ui.Button(f, cancelLabel).Outline().Clicked() {
			p.modal.Open = false
		}
		if p.resolving {
			if ui.Button(f, "保留外部内容后重新生成").Clicked() {
				p.selectionChanged(tabInstructions, p.manager.Resolve(p.selected, p.observation, true))
				p.modal.Open = false
			}
			if ui.Button(f, "丢弃项目外部修改").Clicked() {
				p.selectionChanged(tabInstructions, p.manager.Resolve(p.selected, p.observation, false))
				p.modal.Open = false
			}
		} else if ui.Button(f, "确认接管").Clicked() {
			err := p.manager.TakeoverSnippet(p.selected, p.observation, p.pending)
			p.selectionChanged(tabInstructions, err)
			p.modal.Open = false
		}
	})
}
