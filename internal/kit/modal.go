package kit

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// Modal is one dialog: the identities it needs, and whether it is open.
//
// The identities are separate on purpose. A scrim that shares the cancel
// button's identity swallows that button's click, because the scrim covers the
// whole frame and is painted over everything else — the dialog then cannot be
// closed by the button it offers.
type Modal struct {
	scope   gfx.ID // the focus scope Tab stays inside
	dismiss gfx.ID // the scrim and Escape
	close   gfx.ID // the corner button

	Open bool
}

// NewModal names a dialog inside parent, so two dialogs of two pages never
// collide.
func NewModal(tree *gfx.Tree, parent gfx.Scope, name string) *Modal {
	scope := tree.Sub(parent, tree.Name(name))
	return &Modal{
		scope:   tree.ID(scope, "scope"),
		dismiss: tree.ID(scope, "dismiss"),
		close:   tree.ID(scope, "close"),
	}
}

// ModalSpec is what a dialog says. Focus, when set, takes the keyboard as the
// dialog opens.
type ModalSpec struct {
	Title string
	Width float32
	Focus gfx.ID
}

// Draw paints the dialog while it is open. body and footer declare what is
// inside. The dialog closes itself on the scrim, corner button or Escape.
func (m *Modal) Draw(f ui.C, spec ModalSpec, body, footer func()) {
	if !m.Open {
		return
	}
	dialog := ui.Dialog(f, ui.DialogSpec{
		Title:          spec.Title,
		Width:          spec.Width,
		Scope:          m.scope,
		DismissID:      m.dismiss,
		CloseID:        m.close,
		InitialFocusID: spec.Focus,
	})
	if body != nil {
		dialog.Body(body)
	}
	if footer != nil {
		dialog.Footer(footer)
	}
	if dialog.Dismissed() {
		m.Open = false
	}
}
