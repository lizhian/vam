package kit

import (
	"github.com/lizhian/vam/internal/icons"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// The icon button: a glyph in a square that lights up under the pointer. The
// side is the theme toggle's, so every icon button in the window is the same
// target, and the glyph is the 16 a Lucide icon is drawn at.
const (
	// IconButtonSide is the size of the icon button's hit region.
	IconButtonSide   = 24
	iconButtonRadius = 6
	iconGlyphSide    = 16
)

// IconButtonSpec is what one icon button shows and does.
type IconButtonSpec struct {
	// ID names the button in the identity tree, and Label is what a screen
	// reader announces: a glyph says nothing on its own, and these buttons carry
	// no text.
	ID    gfx.ID
	Label string
	Icon  gfx.Icon
	// Disabled draws the glyph at half strength and takes away both the hover
	// and the press, keeping the label: a control that cannot be used yet is
	// still announced.
	Disabled bool
	// Active marks an icon button representing an open mode or active view.
	Active bool
}

// IconButton draws one and reports a click on it. Viva's buttons carry text and
// no icon, so an icon button is a row that is its own hit target.
func IconButton(f ui.C, theme gfx.Theme, spec IconButtonSpec) bool {
	row := ui.Row(f).Size(IconButtonSide, IconButtonSide).Radius(iconButtonRadius).Center().
		HitWith(spec.ID, spec.Label, gfx.HitOptions{Cursor: gfx.PointerCursorHand, Disabled: spec.Disabled, Selected: spec.Active})
	if spec.Active && !spec.Disabled {
		row = row.Background(theme.Secondary)
	}
	if !spec.Disabled {
		row = row.Hover(ui.Look{}.Background(theme.Hover))
	}
	pressed := row.Children(func() {
		ui.Icon(f, spec.Icon).Size(iconGlyphSide, iconGlyphSide).Color(spec.tint(theme))
	}).Clicked()
	return pressed && !spec.Disabled
}

// tint is the glyph's colour: the muted foreground, at half strength when the
// button cannot be used, which is how Viva dims a disabled control.
func (spec IconButtonSpec) tint(theme gfx.Theme) gfx.Color {
	if spec.Active && !spec.Disabled {
		return theme.Foreground
	}
	color := theme.MutedForeground
	if spec.Disabled {
		color.Alpha *= 0.5
	}
	return color
}

// FoldButton takes one observation per visible group. An empty result
// disables the action, and one open group makes the next action collapse.
type FoldButton struct{ visible, open bool }

func (b *FoldButton) Include(open bool) {
	b.visible = true
	b.open = b.open || open
}

func (b FoldButton) Draw(f ui.C, theme gfx.Theme, id gfx.ID) (expand, clicked bool) {
	spec := IconButtonSpec{ID: id, Label: "全部展开", Icon: icons.ChevronsUpDown, Disabled: !b.visible}
	if b.open {
		spec.Label, spec.Icon = "全部收起", icons.ChevronsDownUp
	}
	return !b.open, IconButton(f, theme, spec)
}
