// Package settings renders the application settings page.
package settings

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/lizhian/vam/internal/kit"
	"github.com/lizhian/vam/internal/pages"
	model "github.com/lizhian/vam/internal/settings"
)

type pageIDs struct {
	autoClose gfx.ID
	interval  gfx.ID
}

// Page presents application-level settings and persists edits immediately.
type Page struct {
	pages.Base
	store    *model.Store
	cfg      model.Settings
	onChange func(model.Settings)
	errText  string

	ids                           pageIDs
	intervalField                 ui.Field
	intervalHint, intervalDefault string
	intervalFocused               bool
}

// New constructs the settings page around an initial configuration and store.
func New(tree *gfx.Tree, scope gfx.Scope, store *model.Store, initial model.Settings, loadErr error, onChange func(model.Settings)) *Page {
	p := &Page{
		store:           store,
		cfg:             initial,
		intervalDefault: strconv.Itoa(model.DefaultIdleCloseMinutes),
		intervalHint:    fmt.Sprintf("软件内无操作达到设定时长后自动关闭（%d～%d 分钟，默认 %d 分钟）。", model.MinIdleCloseMinutes, model.MaxIdleCloseMinutes, model.DefaultIdleCloseMinutes),
		onChange:        onChange,
		ids: pageIDs{
			autoClose: tree.ID(scope, "auto-close"),
			interval:  tree.ID(scope, "idle-close-minutes"),
		},
	}
	if loadErr != nil {
		p.errText = loadErr.Error()
	}
	p.BindFields(&p.intervalField)
	p.syncIntervalText()
	return p
}

// Name is the page title.
func (p *Page) Name() string { return "软件设置" }

// Settings returns the settings active in this window.
func (p *Page) Settings() model.Settings { return p.cfg }

// BeforeLeave commits or reverts any pending interval text before leaving the page.
func (p *Page) BeforeLeave() bool {
	p.commitInterval()
	p.intervalFocused = false
	return true
}

// Key commits the interval text when Enter is pressed inside the field.
func (p *Page) Key(event gfx.KeyEvent) gfx.EventResult {
	if !event.Release && p.cfg.AutoCloseEnabled && event.Target == p.ids.interval && event.Key == gfx.KeyEnter {
		p.commitInterval()
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

// Header paints the page header bar.
func (p *Page) Header(f ui.C, theme gfx.Theme) {
	ui.Column(f).Height(32).Shrink(0).FillWidth().Children(func() {
		ui.Row(f).Basis(0).Grow(1).FillWidth().PadSides(0, 8, 0, 16).Gap(8).Items(ui.Center).MovesWindow().Children(func() {
			ui.Text(f, p.Name()).FontSize(12).Bold().Basis(0).Grow(1).Ellipsis()
		})
		ui.Row(f).Height(1).Shrink(0).FillWidth().Background(theme.Border)
	})
}

// Content paints the settings items.
func (p *Page) Content(f ui.C, theme gfx.Theme) {
	focused := p.cfg.AutoCloseEnabled && f.Canvas() != nil && f.Canvas().Focused() == p.ids.interval
	if p.intervalFocused && !focused {
		p.commitInterval()
	}
	p.intervalFocused = focused

	ui.Column(f).Grow(1).FillWidth().PadSides(16, 20, 16, 20).Children(func() {
		ui.Scroll(f.Key("app-settings-scroll")).Grow(1).FillWidth().Gap(12).Children(func() {
			if p.errText != "" {
				ui.Row(f).FillWidth().PadSides(8, 12, 8, 12).Radius(6).
					Background(theme.Card).Border(1, theme.Border).Items(ui.Center).Children(func() {
					ui.Paragraph(f, p.errText, 3).FontSize(11).Color(theme.Danger).Basis(0).Grow(1)
				})
			}

			ui.Column(f).FillWidth().Radius(8).Background(theme.Card).Border(1, theme.Border).Children(func() {
				ui.Row(f).FillWidth().PadSides(12, 14, 12, 14).Items(ui.Center).Gap(16).Children(func() {
					ui.Column(f).Basis(0).Grow(1).Gap(2).Children(func() {
						ui.Text(f, "空闲自动关闭软件").FontSize(13).Bold()
						ui.Paragraph(f, "开启后，软件内长时间无操作时自动退出以释放资源。", 2).
							FontSize(11).Muted().FillWidth()
					})
					toggle := kit.EnableSwitch(f, theme, kit.EnableSwitchSpec{
						ID:    p.ids.autoClose,
						Label: "空闲自动关闭软件",
						State: kit.EnableStateOf(p.cfg.AutoCloseEnabled),
					})
					if toggle.Clicked() {
						p.toggleAutoClose()
					}
				})

				if p.cfg.AutoCloseEnabled {
					ui.Row(f).Height(1).FillWidth().Background(theme.Border)
					ui.Row(f).FillWidth().PadSides(12, 14, 12, 14).Items(ui.Center).Gap(16).Children(func() {
						ui.Column(f).Basis(0).Grow(1).Gap(2).Children(func() {
							ui.Text(f, "空闲关闭软件间隔").FontSize(13).Bold()
							ui.Paragraph(f, p.intervalHint, 2).
								FontSize(11).Muted().FillWidth()
						})
						ui.Row(f).Shrink(0).Items(ui.Center).Gap(6).Children(func() {
							if ui.TextField(f, &p.intervalField, "空闲关闭软件间隔", p.intervalDefault, ui.WithID(p.ids.interval)).Width(84).Changed() {
								p.apply(p.editedInterval(false))
							}
							ui.Text(f, "分钟").FontSize(12).Muted().Shrink(0)
						})
					})
				}
			})
		})
	})
}

func (p *Page) toggleAutoClose() {
	next := p.cfg
	if next.AutoCloseEnabled {
		next = p.editedInterval(true)
		p.intervalFocused = false
	}
	next.AutoCloseEnabled = !next.AutoCloseEnabled
	p.apply(next)
	p.syncIntervalText()
}

// While typing, leave incomplete and out-of-range values in the field.
// On commit, clamp an explicit number or restore the last accepted value.
func (p *Page) editedInterval(commit bool) model.Settings {
	next := p.cfg
	n, err := strconv.Atoi(strings.TrimSpace(p.intervalField.Text()))
	if err == nil {
		clamped := model.ClampMinutes(n)
		if commit || n == clamped {
			next.IdleCloseMinutes = clamped
		}
	}
	return next
}

func (p *Page) commitInterval() {
	p.apply(p.editedInterval(true))
	p.syncIntervalText()
}

func (p *Page) syncIntervalText() {
	p.intervalField.SetText(strconv.Itoa(p.cfg.IdleCloseMinutes))
}

// Preferences apply to this session even if persistence fails. Surface the
// error until a later edit saves the full current settings successfully.
func (p *Page) apply(next model.Settings) {
	if next == p.cfg {
		return
	}
	p.cfg = next
	p.errText = ""
	if err := p.store.Save(next); err != nil {
		p.errText = "保存软件设置失败：" + err.Error()
	}
	if p.onChange != nil {
		p.onChange(next)
	}
}
