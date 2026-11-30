// Package projects presents project additions, not the complete agent context.
package projects

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/kit"
	"github.com/lizhian/vam/internal/pages"
	model "github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

type Page struct {
	pages.Base
	tree                             *gfx.Tree
	scope                            gfx.Scope
	manager                          *model.Manager
	loadErr, errorText, discoveryErr string
	list                             []model.Project
	selected, tab, detail, pending   string
	split                            ui.SplitterState
	pane                             pages.Pane
	modal                            *kit.Modal
	observation                      instructions.Observation
	resolving                        bool
	results                          map[string]error
	entered                          bool
}

func New(tree *gfx.Tree, scope gfx.Scope, config model.Config, library domain.Store) *Page {
	m, err := model.Open(config, library)
	p := &Page{tree: tree, scope: scope, manager: m, results: map[string]error{}, modal: kit.NewModal(tree, scope, "project-confirm")}
	if err != nil {
		p.loadErr = err.Error()
	} else {
		p.results = m.Sync()
	}
	p.split.Pos = 244
	p.pane = pages.Pane{Split: &p.split, Min: 196, Draw: p.drawPane}
	return p
}
func (p *Page) Name() string      { return "Projects" }
func (p *Page) Pane() *pages.Pane { return &p.pane }
func (p *Page) Enter()            { p.entered = true; p.refresh() }
func (p *Page) refresh() {
	if p.manager == nil {
		return
	}
	list, err := p.manager.Discover()
	p.list = list
	p.discoveryErr = ""
	if err != nil {
		p.discoveryErr = err.Error()
	}
	found := false
	for _, project := range list {
		if project.Path == p.selected {
			found = true
		}
	}
	if !found {
		p.selected = ""
		if len(list) > 0 {
			p.selected = list[0].Path
		}
	}
}
func (p *Page) Sync() {
	if p.manager != nil {
		p.results = p.manager.Sync()
	}
}
func (p *Page) result(err error) {
	p.errorText = ""
	if err != nil {
		p.errorText = err.Error()
	}
}
func (p *Page) drawPane(f ui.C, theme gfx.Theme, width float32) {
	if !p.entered {
		p.Enter()
	}
	ui.Column(f).Width(width).Background(theme.Card).Pad(8).Gap(8).Children(func() {
		ui.Row(f).Height(26).MovesWindow().Children(func() {
			ui.Text(f, "Projects").Bold()
			ui.Spacer(f)
			if ui.Button(f, "刷新项目").XSmall().Clicked() {
				p.refresh()
				p.Sync()
			}
		})
		ui.Scroll(f.Key("projects-list")).Grow(1).FillWidth().Children(func() {
			for _, project := range p.list {
				ui.Column(f.Key(project.Path)).FillWidth().Pad(6).Children(func() {
					if ui.Row(f).FillWidth().Pad(6).Radius(4).Hover(ui.Look{}.Background(theme.Hover)).HitWith(p.tree.ID(p.scope, project.Path), "选择项目 "+project.Path, gfx.HitOptions{Role: gfx.RoleButton}).Children(func() { ui.Text(f, filepath.Base(project.Path)).FillWidth().Ellipsis() }).Clicked() {
						p.selected = project.Path
						p.detail = ""
						p.errorText = ""
					}
					ui.Text(f, strings.Join(project.Tools, " · ")).FontSize(11).Muted()
					ui.Text(f, project.Path).FontSize(10).FillWidth().Ellipsis().Muted()
				})
			}
			if len(p.list) == 0 {
				ui.Paragraph(f, "未发现可用的本地项目。", 3).Muted()
			}
		})
	})
}
func (p *Page) Content(f ui.C, theme gfx.Theme) {
	ui.Scroll(f.Key("project-content")).Grow(1).FillWidth().Children(func() {
		ui.Column(f).FillWidth().Pad(20).Gap(10).Children(func() {
			if p.loadErr != "" {
				ui.Paragraph(f, p.loadErr, 6)
				return
			}
			if p.discoveryErr != "" {
				ui.Paragraph(f, "项目发现部分失败："+p.discoveryErr, 6).Muted()
			}
			if p.selected == "" {
				ui.Text(f, "选择一个项目")
				return
			}
			ui.Text(f, filepath.Base(p.selected)).FontSize(20).Bold()
			ui.Paragraph(f, p.selected, 3).FontSize(11).Muted()
			ui.Paragraph(f, "仅管理全局继承与本项目追加；父目录规则也可能生效。全局指令需由工具配置加载，开启不代表已加载。", 4).FontSize(11).Muted()
			ui.Row(f).Gap(8).Children(func() {
				if ui.Button(f, "项目技能").Clicked() {
					p.tab = ""
					p.detail = ""
				}
				if ui.Button(f, "项目指令").Clicked() {
					p.tab = "instructions"
					p.detail = ""
				}
			})
			view, err := p.manager.View(p.selected)
			if err != nil {
				ui.Paragraph(f, err.Error(), 5)
				return
			}
			if p.errorText != "" {
				ui.Paragraph(f, p.errorText, 5)
			}
			if err := p.results[p.selected]; err != nil {
				ui.Paragraph(f, "项目更新失败："+err.Error(), 5)
			}
			ui.Row(f).Gap(8).Children(func() {
				if ui.Button(f, "重试项目更新").XSmall().Clicked() {
					p.Sync()
				}
				if view.Paused {
					if ui.Button(f, "处理项目外部修改").XSmall().Clicked() {
						p.resolve()
					}
				}
			})
			if p.tab == "instructions" {
				p.instructions(f, theme, view)
			} else {
				p.skills(f, theme, view)
			}
			if p.detail != "" {
				ui.Divider(f)
				ui.Paragraph(f, p.detail, 1000).FontSize(13)
			}
		})
	})
}
func projectSwitch(f ui.C, theme gfx.Theme, label string, enabled, global bool) bool {
	toggle := kit.EnableSwitch(f, theme, kit.EnableSwitchSpec{
		Label:    label,
		State:    kit.EnableStateOf(enabled),
		Disabled: global,
	}).MarginSides(8, 12, 8, 12)
	return !global && toggle.Clicked()
}
func (p *Page) skills(f ui.C, theme gfx.Theme, v model.View) {
	for _, skill := range v.Skills {
		ui.Row(f.Key(skill.Source + "/" + skill.Name)).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			if ui.Button(f, skill.Name).Outline().Clicked() {
				p.detail = p.skillDocument(skill)
			}
			ui.Spacer(f)
			if skill.Global {
				ui.Text(f, "全局").FontSize(11).Muted()
			}
			if projectSwitch(f, theme, "项目技能 "+skill.Source+"/"+skill.Name, skill.Enabled, skill.Global) {
				p.result(p.manager.SetSkill(p.selected, skill.Source, skill.Name, !skill.Enabled))
				p.results = p.manager.Sync()
			}
		})
	}
	if len(v.Skills) == 0 {
		ui.Text(f, "暂无可用技能（过期技能已隐藏）").Muted()
	}
}
func (p *Page) instructions(f ui.C, theme gfx.Theme, v model.View) {
	for _, snippet := range v.Snippets {
		ui.Row(f.Key(snippet.ID)).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			if ui.Button(f, snippet.Name).Outline().Clicked() {
				p.detail = snippet.Body
			}
			ui.Spacer(f)
			if snippet.Global {
				ui.Text(f, "全局").FontSize(11).Muted()
			}
			if projectSwitch(f, theme, "项目片段 "+snippet.Name, snippet.Enabled, snippet.Global) {
				err := p.manager.SetSnippet(p.selected, snippet.ID, !snippet.Enabled)
				if errors.Is(err, model.ErrTakeover) {
					p.pending = snippet.ID
					p.resolving = false
					p.observation, err = p.manager.Observe(p.selected)
					if err == nil {
						p.modal.Open = true
					}
				}
				p.result(err)
			}
		})
	}
	for _, n := range v.Retained {
		label := n.Name
		if !n.Enabled {
			label += "（保留，未启用）"
		}
		if ui.Button(f.Key(n.ID), label).Outline().Clicked() {
			p.detail = n.Body
		}
	}
	if len(v.Snippets) == 0 {
		ui.Text(f, "请先在 AGENTS.md 页面创建指令片段。").Muted()
	}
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
func (p *Page) Dialog(f ui.C, _ gfx.Theme) {
	title := "确认接管项目 AGENTS.md"
	if p.resolving {
		title = "处理项目外部修改"
	}
	p.modal.Draw(f, kit.ModalSpec{Title: title, Width: 520}, func() {
		ui.Paragraph(f, "现有正文将保留在此项目，不进入公共片段库。外部修改会暂停后续生成。", 4)
		body := string(p.observation.Body)
		if p.observation.Missing {
			body = "（文件不存在）"
		}
		ui.Scroll(f.Key("project-confirm-body")).Height(260).FillWidth().Children(func() { ui.Paragraph(f, body, max(1, strings.Count(body, "\n")+1)+len([]rune(body))/20).FontSize(12) })
	}, func() {
		if ui.Button(f, "取消接管").Outline().Clicked() {
			p.modal.Open = false
		}
		if p.resolving {
			if ui.Button(f, "保留外部内容后重新生成").Clicked() {
				p.result(p.manager.Resolve(p.selected, p.observation, true))
				p.modal.Open = false
				p.Sync()
			}
			if ui.Button(f, "丢弃项目外部修改").Clicked() {
				p.result(p.manager.Resolve(p.selected, p.observation, false))
				p.modal.Open = false
				p.Sync()
			}
		} else if ui.Button(f, "确认接管").Clicked() {
			err := p.manager.TakeoverSnippet(p.selected, p.observation, p.pending)
			p.result(err)
			p.modal.Open = false
			p.Sync()
		}
	})
}

// skillDocument is supplied through the shared library, not a copied document.
func (p *Page) skillDocument(skill model.Skill) string {
	doc, err := p.manager.Document(skill.SkillRef)
	if err != nil {
		return fmt.Sprint(err)
	}
	return strings.Join([]string{doc.Name, doc.Description, doc.Body}, string(rune(10))+string(rune(10)))
}
