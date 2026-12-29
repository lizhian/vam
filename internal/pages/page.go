// Package pages defines what a page of the window is, so the shell can show one
// without knowing which one it is.
package pages

import (
	"github.com/lizhian/vam/internal/kit"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// Page is one section of the window: what the navigation selects, and what the
// shell gives room to.
type Page interface {
	// Name is the navigation label.
	Name() string
	// Enter runs after navigation, BeforeLeave may keep an unsaved page active.
	Enter()
	BeforeLeave() bool
	// Busy defers idle close while work is still in progress.
	Busy() bool
	// NeedsAttention holds idle exit while the page awaits a decision.
	NeedsAttention() bool
	Key(gfx.KeyEvent) gfx.EventResult
	// Pane is the page's own column beside the content, or nil.
	Pane() *Pane
	// TextInput supplies only this page's controls, including custom editors.
	TextInput(app.TextInputContext) *app.TextInput
	Header(f ui.C, theme gfx.Theme)
	// Content paints the page body in the column the shell opened for it.
	Content(f ui.C, theme gfx.Theme)
	// Dialog paints the page's modal over the window, if it has one open.
	Dialog(f ui.C, theme gfx.Theme)
	// Overlay paints what the page draws itself, after the layout its Content
	// declared. A component that draws straight to the canvas is not a flex node,
	// so the rectangle Content reserved for it is only known once the page is laid
	// out; the shell calls this then.
	Overlay(canvas *gfx.Canvas, theme gfx.Theme)
	// Scroll gives the wheel to the page, so what it draws itself can move.
	Scroll(event gfx.ScrollEvent) gfx.EventResult
	// Pointer gives a pointer event to the page, so what it draws itself can be
	// selected.
	Pointer(event gfx.PointerEvent) gfx.EventResult
	// Shortcut gives a Control- or Meta-modified chord to the page, so what it
	// draws itself can be copied.
	Shortcut(event gfx.KeyEvent) gfx.EventResult
	// Wake runs on the window thread before a repaint that background work asked
	// for, and is where a page moves what that work published into its own state.
	Wake()
}

// CloseGuard returns true if closing can proceed immediately. If blocked,
// a later user approval calls resume once. Dismissal discards it.
type CloseGuard interface {
	BeforeClose(resume func()) bool
}

// Every list pane leaves enough space for a search field and row controls.
// Skills intentionally opens narrower than the editor and project lists.
const (
	MinPaneWidth     = 196
	DefaultPaneWidth = 244
)

// Pane is a page's own column beside the content. The page owns the width, the
// shell owns the splitter that changes it.
type Pane struct {
	Split *ui.SplitterState
	Draw  func(f ui.C, theme gfx.Theme, width float32)
}

// Base answers for the parts a page does not have, so a page declares only what
// it uses.
type Base struct {
	fields  app.TextInputProvider
	readers []*Reader
	modals  []*kit.Modal
}

func (Base) Enter()                           {}
func (Base) BeforeLeave() bool                { return true }
func (Base) Busy() bool                       { return false }
func (Base) Key(gfx.KeyEvent) gfx.EventResult { return gfx.EventResult{} }

// Pane reports that the page has no column of its own.
func (Base) Pane() *Pane { return nil }

// NewModal registers a page dialog with idle exit. Manual close still goes
// through BeforeClose, which can save a draft or request confirmation.
func (b *Base) NewModal(tree *gfx.Tree, scope gfx.Scope, name string) *kit.Modal {
	m := kit.NewModal(tree, scope, name)
	b.modals = append(b.modals, m)
	return m
}

func (b *Base) NeedsAttention() bool {
	for _, m := range b.modals {
		if m.Open {
			return true
		}
	}
	return false
}

// BindFields registers this page's Viva fields once during construction.
func (b *Base) BindFields(fields ...*ui.Field) { b.fields = ui.Fields(fields...) }

func (b *Base) TextInput(ctx app.TextInputContext) *app.TextInput {
	if b.fields == nil {
		return nil
	}
	return b.fields(ctx)
}

// Dialog reports that the page has no modal.
func (Base) Dialog(ui.C, gfx.Theme) {}

// Overlay reports that the page draws nothing itself.
func (Base) Overlay(*gfx.Canvas, gfx.Theme) {}

// Wake reports that the page has no background work to apply.
func (Base) Wake() {}

// Header leaves a drag strip on pages without a toolbar.
func (Base) Header(f ui.C, _ gfx.Theme) {
	ui.Row(f).Height(kit.DragStrip).MovesWindow()
}
