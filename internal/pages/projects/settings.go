package projects

import (
	"errors"
	"os"
	"strings"

	"github.com/lizhian/vam/internal/icons"
	"github.com/lizhian/vam/internal/kit"
	model "github.com/lizhian/vam/internal/projects"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func (p *Page) openSettings() {
	p.settingsOpen = true
	p.preview.close()
	p.resetSettingsForm()
	p.reloadTempDirs()
}

func (p *Page) closeSettings() {
	p.settingsOpen = false
	p.resetSettingsForm()
}

func (p *Page) toggleSettings() {
	if p.settingsOpen {
		p.closeSettings()
		return
	}
	p.openSettings()
}

func (p *Page) resetSettingsForm() {
	p.settingsEditing = ""
	p.settingsErr = ""
	p.settingsName.SetText("")
	p.settingsPath.SetText("")
}

func (p *Page) reloadTempDirs() {
	p.tempDirs = p.manager.TempConversationDirs()
	exists := make(map[string]bool, len(p.tempDirs))
	for _, td := range p.tempDirs {
		info, err := os.Stat(td.Path)
		exists[td.Path] = err == nil && info.IsDir()
	}
	p.tempDirExists = exists
}

func (p *Page) drawSettingsHeader(f ui.C, theme gfx.Theme) {
	ui.Column(f).Height(32).Shrink(0).FillWidth().Children(func() {
		ui.Row(f).Basis(0).Grow(1).FillWidth().PadSides(0, 8, 0, 16).Gap(8).Items(ui.Center).MovesWindow().Children(func() {
			ui.Text(f, "Projects 设置").FontSize(12).Bold().Basis(0).Grow(1).Ellipsis()
			if ui.Button(f.Key("settings-back"), "返回").Outline().XSmall().Shrink(0).Clicked() {
				p.closeSettings()
			}
		})
		ui.Row(f).Height(1).Shrink(0).FillWidth().Background(theme.Border)
	})
}

func (p *Page) drawSettingsContent(f ui.C, theme gfx.Theme) {
	ui.Column(f).Grow(1).FillWidth().PadSides(12, 16, 12, 16).Children(func() {
		if p.loadErr != "" {
			ui.Paragraph(f, p.loadErr, 6).FontSize(13).Color(theme.Danger).FillWidth()
			return
		}
		ui.Scroll(f.Key("projects-settings-scroll")).Grow(1).FillWidth().PadSides(0, 4, 0, 0).Gap(12).Children(func() {
			ui.Column(f).FillWidth().Gap(4).Children(func() {
				ui.Text(f, "临时对话目录").FontSize(14).Bold()
				ui.Paragraph(f, "配置的目录及其各级子目录会归属到对应分组，可直接为根目录统一配置技能与指令；删除配置仅取消归组，不会删除已有项目配置。", 3).
					FontSize(12).Muted().FillWidth()
			})

			if p.settingsErr != "" {
				p.alertBanner(f, theme, p.settingsErr, "", true)
			}

			if len(p.tempDirs) == 0 {
				ui.Paragraph(f, "暂未配置临时对话目录。", 2).FontSize(12).Muted().FillWidth()
			} else {
				ui.Column(f).FillWidth().Gap(6).Children(func() {
					for _, td := range p.tempDirs {
						p.drawTempDirRow(f, theme, td)
					}
				})
			}

			p.drawTempDirForm(f, theme)
		})
	})
}

func (p *Page) drawTempDirRow(f ui.C, theme gfx.Theme, td model.TempConversationDir) {
	ui.Row(f.Key("td:"+td.Path)).FillWidth().PadSides(8, 10, 8, 10).Radius(6).
		Background(theme.Card).Border(1, theme.Border).Items(ui.Center).Gap(8).Children(func() {
		ui.Column(f).Basis(0).Grow(1).Gap(2).Children(func() {
			ui.Row(f).FillWidth().Items(ui.Center).Gap(6).Children(func() {
				ui.Text(f, td.Name).FontSize(12).Bold().Basis(0).Grow(1).Ellipsis()
				if !p.tempDirExists[td.Path] {
					ui.Text(f, "目录不存在").FontSize(10).Muted().Shrink(0)
				}
			})
			ui.Text(f, shortenPath(td.Path, p.home)).FontSize(11).Muted().FillWidth().Ellipsis()
		})
		ui.Row(f).Shrink(0).Items(ui.Center).Gap(4).Children(func() {
			editingThis := p.settingsEditing == td.Path
			edit := ui.Row(f).PadSides(4, 8, 4, 8).Radius(6).Center().
				Border(1, theme.Border).
				Hover(ui.Look{}.Background(theme.Hover)).
				HitWith(p.tree.ID(p.tempEditScope, td.Path), "编辑临时对话目录 "+td.Name, gfx.HitOptions{
					Role:     gfx.RoleButton,
					Cursor:   gfx.PointerCursorHand,
					Selected: editingThis,
				})
			if editingThis {
				edit = edit.Background(theme.Secondary)
			}
			if edit.Children(func() {
				ui.Text(f, "编辑").FontSize(11)
			}).Clicked() {
				p.settingsEditing = td.Path
				p.settingsName.SetText(td.Name)
				p.settingsPath.SetText(shortenPath(td.Path, p.home))
				p.settingsErr = ""
			}
			if kit.IconButton(f, theme, kit.IconButtonSpec{
				ID:    p.tree.ID(p.tempDeleteScope, td.Path),
				Label: "删除临时对话目录 " + td.Name,
				Icon:  icons.Trash,
			}) {
				p.deleteTempDir(td.Path)
			}
		})
	})
}

func (p *Page) drawTempDirForm(f ui.C, theme gfx.Theme) {
	heading := "添加临时对话目录"
	submitLabel := "添加"
	if p.settingsEditing != "" {
		heading = "编辑临时对话目录"
		submitLabel = "保存修改"
	}
	ui.Column(f).FillWidth().Pad(12).Radius(8).Background(theme.Card).Border(1, theme.Border).Gap(8).Children(func() {
		ui.Text(f, heading).FontSize(12).Bold()
		ui.Column(f).FillWidth().Gap(4).Children(func() {
			ui.Text(f, "组名").FontSize(11).Muted()
			ui.TextField(f, &p.settingsName, "组名", "例如：codex临时对话", ui.WithID(p.ids.settingsName)).FillWidth()
		})
		ui.Column(f).FillWidth().Gap(4).Children(func() {
			ui.Text(f, "目录路径").FontSize(11).Muted()
			ui.Row(f).FillWidth().Items(ui.Center).Gap(6).Children(func() {
				ui.TextField(f, &p.settingsPath, "目录路径", "例如：~/Documents/Codex", ui.WithID(p.ids.settingsPath)).Basis(0).Grow(1)
				if ui.Button(f.Key("settings-browse"), "选择目录").Outline().Small().Shrink(0).Clicked() {
					f.After(func() { p.pickTempDir() })
				}
			})
		})
		ui.Row(f).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			if ui.Button(f.Key("settings-submit"), submitLabel).Small().Clicked() {
				p.saveTempDir()
			}
			if p.settingsEditing != "" && ui.Button(f.Key("settings-cancel"), "取消编辑").Outline().Small().Clicked() {
				p.resetSettingsForm()
			}
		})
	})
}

func (p *Page) pickTempDir() {
	initialDir := p.home
	if expanded, err := model.ExpandTempDirPath(p.settingsPath.Text()); err == nil {
		if info, statErr := os.Stat(expanded); statErr == nil && info.IsDir() {
			initialDir = expanded
		}
	}
	chosen, err := app.OpenDirectoryPath(app.OpenDirectoryOptions{
		Title:            "选择临时对话目录",
		InitialDirectory: initialDir,
	})
	if errors.Is(err, app.ErrCanceled) {
		return
	}
	if err != nil {
		p.settingsErr = "选择目录失败：" + err.Error()
		if p.invalidator != nil {
			p.invalidator.Invalidate()
		}
		return
	}
	if chosen == "" {
		return
	}
	p.settingsErr = ""
	p.settingsPath.SetText(shortenPath(chosen, p.home))
	if strings.TrimSpace(p.settingsName.Text()) == "" {
		p.settingsName.SetText(projectTitle(chosen, p.home))
	}
	if p.invalidator != nil {
		p.invalidator.Invalidate()
	}
}

func (p *Page) saveTempDir() {
	err := p.manager.SaveTempConversationDir(p.settingsEditing, model.TempConversationDir{
		Name: p.settingsName.Text(),
		Path: p.settingsPath.Text(),
	})
	if err != nil {
		p.settingsErr = err.Error()
		return
	}
	p.resetSettingsForm()
	p.reloadTempDirs()
	p.refresh()
}

func (p *Page) deleteTempDir(path string) {
	if err := p.manager.DeleteTempConversationDir(path); err != nil {
		p.settingsErr = err.Error()
		return
	}
	if p.settingsEditing == path {
		p.resetSettingsForm()
	} else {
		p.settingsErr = ""
	}
	p.reloadTempDirs()
	p.refresh()
}
