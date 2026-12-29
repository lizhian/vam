package skills

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/icons"
	"github.com/lizhian/vam/internal/kit"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// A row keeps its own controls, lookup text and stable identity. The catalog
// is detached, so sorting it for display cannot mutate the library.
type sourceRow struct {
	name, label, lowerLabel string
	id, hoverID             gfx.ID
	toggle                  kit.EnableSwitchSpec
	update                  kit.IconButtonSpec
	skills                  []skillRow
	visible                 bool
}

type skillRow struct {
	domain.SkillRef
	lowerName        string
	id               gfx.ID
	expired, visible bool
	toggle           kit.EnableSwitchSpec
}

func (p *Page) reloadSources() {
	catalog := p.store.Catalog()
	if p.notice.text == "" && catalog.Err != nil && !errors.Is(catalog.Err, domain.ErrLibraryUnavailable) {
		p.notice = notice{text: "读取技能库失败：" + catalog.Err.Error(), failed: true}
	}
	tree := p.tree
	branches := tree.Sub(p.scope, tree.Name("branches"))
	hovers := tree.Sub(p.scope, tree.Name("branch-hovers"))
	switches := tree.Sub(p.scope, tree.Name("source-switches"))
	leaves := tree.Sub(p.scope, tree.Name("leaves"))
	var selected *skillRow
	enabled, total := 0, 0
	p.sources = make([]sourceRow, len(catalog.Sources))
	for i, source := range catalog.Sources {
		slices.SortFunc(source.Skills, compareSkills)
		name, label := source.Name, source.Label()
		branch := &p.sources[i]
		*branch = sourceRow{
			name: name, label: label, lowerLabel: strings.ToLower(label),
			id: tree.ID(branches, name), hoverID: tree.ID(hovers, name),
			toggle: kit.EnableSwitchSpec{ID: tree.ID(switches, name), Label: "启用来源 " + label},
			skills: make([]skillRow, len(source.Skills)),
		}
		if source.Repo != "" {
			scope := tree.Sub(branches, tree.Name(name))
			branch.update = kit.IconButtonSpec{ID: tree.ID(scope, "update"), Label: "更新来源 " + label, Icon: icons.RefreshCw}
		}
		rows := tree.Sub(leaves, tree.Name(name))
		toggles := tree.Sub(switches, tree.Name(name))
		// The source toggle includes all usable children, even those hidden by search.
		available, on := 0, 0
		for j, skill := range source.Skills {
			r := &branch.skills[j]
			*r = skillRow{
				SkillRef:  domain.SkillRef{Source: name, Name: skill.Name},
				id:        tree.ID(rows, skill.Name),
				expired:   skill.Expired,
				lowerName: strings.ToLower(skill.Name),
				toggle: kit.EnableSwitchSpec{
					ID: tree.ID(toggles, skill.Name), Label: "启用技能 " + label + "/" + skill.Name,
					State: kit.EnableStateOf(skill.Enabled),
				},
			}
			if selected == nil || (p.chosen != nil && p.chosen.SkillRef == r.SkillRef) {
				selected = r
			}
			if !skill.Expired {
				available++
				if skill.Enabled {
					on++
				}
			}
		}
		branch.toggle.Disabled = available == 0
		switch {
		case on == 0:
			branch.toggle.State = kit.EnableOff
		case on == available:
			branch.toggle.State = kit.EnableAll
		default:
			branch.toggle.State = kit.EnablePartial
		}
		enabled += on
		total += len(branch.skills)
	}
	p.chosen = selected
	p.skillCount = fmt.Sprintf("%d/%d", enabled, total)
	p.filterSources()
}

func (p *Page) filterSources() {
	for i := range p.sources {
		source := &p.sources[i]
		source.visible = false
		for j := range source.skills {
			skill := &source.skills[j]
			skill.visible = p.search.MatchesEither(source.lowerLabel, skill.lowerName)
			source.visible = source.visible || skill.visible
		}
	}
}

func (p *Page) branchOpen(name string) bool {
	return p.search.Query() != "" && !p.foldOverride || !p.collapsed[name]
}

func (p *Page) toggleBranch(name string) {
	open := p.branchOpen(name)
	if p.search.Query() != "" && !p.foldOverride {
		clear(p.collapsed)
	}
	p.foldOverride = true
	p.collapsed[name] = open
}

func (p *Page) drawTree(f ui.C, theme gfx.Theme, resetScroll bool) {
	scroll := ui.Scroll(f.Key("skill-list")).Grow(1).FillWidth().PadSides(0, 0, 12, 8).Gap(1)
	if resetScroll {
		scroll.ScrollState().ScrollTo(0)
		scroll.N().Scroll = 0
	}
	scroll.Children(func() {
		drawn := false
		for i := range p.sources {
			source := &p.sources[i]
			if !source.visible {
				continue
			}
			drawn = true
			ui.Column(f).FillWidth().Gap(1).Children(func() {
				open := p.branchOpen(source.name)
				p.drawSource(f, theme, source, open)
				if !open {
					return
				}
				for j := range source.skills {
					row := &source.skills[j]
					if row.visible {
						p.drawSkill(f, theme, row)
					}
				}
			})
		}
		if !drawn {
			message := "没有匹配的来源或技能"
			if len(p.sources) == 0 {
				message = "还没有安装任何技能来源"
			}
			ui.Text(f, message).FontSize(12).Muted().Pad(8)
		}
	})
}

func (p *Page) drawSource(f ui.C, theme gfx.Theme, source *sourceRow, open bool) {
	marker := "▶"
	if open {
		marker = "▼"
	}
	row := ui.Row(f).Sticky().FillWidth().Background(theme.Card).Items(ui.Center).
		HitWith(source.hoverID, "", gfx.HitOptions{SkipFocus: true})
	row.Children(func() {
		label := ui.Row(f).Basis(0).Grow(1).PadSides(6, 0, 6, 8).Radius(6).Items(ui.Center).
			Hover(ui.Look{}.Background(theme.Hover)).Hit(source.id, source.label)
		if label.Children(func() {
			ui.Text(f, marker).FontSize(8).Muted().Width(14)
			ui.Text(f, source.label).FontSize(12).Bold().FillWidth().Ellipsis()
		}).Clicked() {
			p.toggleBranch(source.name)
		}
		state := label.State()
		state.Hovered = state.Hovered || row.State().Hovered
		p.drawSourceActions(f, theme, source, state)
	})
}

func (p *Page) drawSourceActions(f ui.C, theme gfx.Theme, source *sourceRow, row gfx.State) {
	update := source.update
	update.Disabled = p.Busy()
	spec := source.toggle
	spec.Disabled = spec.Disabled || p.Busy()
	ui.Row(f).Shrink(0).Items(ui.Center).Children(func() {
		toggle := kit.ListSwitch(f, theme, searchInset, spec)
		switchState, updateState := toggle.State(), f.Canvas().StateOf(update.ID)
		if !update.ID.IsZero() && (row.Hovered || row.FocusVisible || switchState.Hovered ||
			switchState.FocusVisible || updateState.Hovered || updateState.Pressed || updateState.FocusVisible) {
			ui.Row(f).Absolute().Left(-kit.IconButtonSide - 2).Self(ui.Center).Radius(6).Background(theme.Card).Children(func() {
				if kit.IconButton(f, theme, update) {
					f.After(func() { p.startUpdate(source.name) })
				}
			})
		}
		if !spec.Disabled && toggle.Clicked() {
			enable := spec.State != kit.EnableAll
			f.After(func() { p.setEnabled(source.name, "", enable) })
		}
	})
}

func (p *Page) drawSkill(f ui.C, theme gfx.Theme, skill *skillRow) {
	ui.Row(f).FillWidth().Items(ui.Center).Children(func() {
		item := ui.Row(f).Basis(0).Grow(1).PadSides(5, 0, 5, 30).Radius(6).
			Hover(ui.Look{}.Background(theme.Hover)).Hit(skill.id, skill.Name)
		if p.chosen == skill {
			item.Background(theme.Secondary)
		}
		if item.Children(func() {
			label := ui.Text(f, skill.Name).FontSize(12).FillWidth().Ellipsis()
			if skill.expired {
				label.Muted().Label(skill.Name).DrawOver(drawExpiredName)
			}
		}).Clicked() {
			p.chosen = skill
			p.load()
		}
		spec := skill.toggle
		spec.Disabled = skill.expired || p.Busy()
		toggle := kit.ListSwitch(f, theme, searchInset, spec)
		if !spec.Disabled && toggle.Clicked() {
			f.After(func() { p.setEnabled(skill.Source, skill.Name, spec.State != kit.EnableAll) })
		}
	})
}

func drawExpiredName(d *ui.DrawContext) {
	width := min(d.Rect.Width, d.Canvas.TextWidth(d.Label, 12))
	d.Canvas.Fill(gfx.Rect{X: d.Rect.X, Y: d.Rect.Y + d.Rect.Height/2, Width: width, Height: 1}, d.Theme.MutedForeground)
}

// compareSkills keeps actionable skills first and expired skills last.
func compareSkills(a, b domain.Skill) int {
	rank := func(s domain.Skill) int {
		if s.Expired {
			return 2
		}
		if s.Enabled {
			return 0
		}
		return 1
	}
	if delta := rank(a) - rank(b); delta != 0 {
		return delta
	}
	return strings.Compare(a.Name, b.Name)
}
