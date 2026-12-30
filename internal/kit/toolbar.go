package kit

import (
	"cmp"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// ToolbarSpec keeps the controls beside the title. Skills leaves more space
// between its controls and a smaller inset after the final icon.
type ToolbarSpec struct {
	Title         string
	Gap, EndInset float32
}

// Toolbar keeps window dragging, truncation and the divider consistent.
// The shell reserves the platform titlebar inset outside this content.
func Toolbar(f ui.C, theme gfx.Theme, spec ToolbarSpec, controls func()) {
	ui.Column(f).Height(32).Shrink(0).FillWidth().Children(func() {
		ui.Row(f).Basis(0).Grow(1).FillWidth().PadSides(0, cmp.Or(spec.EndInset, 8), 0, 16).
			Gap(cmp.Or(spec.Gap, 8)).Items(ui.Center).MovesWindow().Children(func() {
			ui.Text(f, spec.Title).FontSize(12).Bold().Basis(0).Grow(1).Ellipsis()
			if controls != nil {
				controls()
			}
		})
		ui.Row(f).Height(1).Shrink(0).FillWidth().Background(theme.Border)
	})
}
