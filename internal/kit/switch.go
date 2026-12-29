package kit

import (
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// EnableState represents the enablement state of a switch: off, partial, or all.
type EnableState uint8

const (
	EnableOff EnableState = iota
	EnablePartial
	EnableAll
)

// EnableStateOf maps a boolean enablement flag to EnableAll or EnableOff.
func EnableStateOf(enabled bool) EnableState {
	if enabled {
		return EnableAll
	}
	return EnableOff
}

// EnableSwitchSpec configures a compact enablement switch.
type EnableSwitchSpec struct {
	ID       gfx.ID
	Label    string
	State    EnableState
	Disabled bool
}

// EnableSwitch renders a compact switch that highlights green (theme.Success)
// when fully enabled, blue (theme.Primary) when partially enabled, and grey
// when off, with a two-state thumb position (left off, right partial/all).
func EnableSwitch(f ui.C, theme gfx.Theme, spec EnableSwitchSpec) ui.Box {
	id := spec.ID
	if id.IsZero() {
		id = ui.ID(f)
	}
	width, height := components.SwitchExtent(theme, true)
	opts := gfx.HitOptions{
		Role:     gfx.RoleSwitch,
		Disabled: spec.Disabled,
		Checked:  spec.State == EnableAll,
		Mixed:    spec.State == EnablePartial,
	}
	box := ui.Row(f).Size(width, height).Shrink(0).HitOutset(8, 12, 8, 12).
		HitWith(id, spec.Label, opts).Disabled(spec.Disabled)

	target := float32(0)
	if spec.State != EnableOff {
		target = 1
	}
	progress := target
	if canvas := f.Canvas(); canvas != nil {
		progress = canvas.Animate(id, 0, target, theme.Transition)
	}
	switch {
	case progress <= 0:
		box = box.Draw(paintEnableOff)
	case progress >= 1 && spec.State == EnablePartial:
		box = box.Draw(paintEnablePartial)
	case progress >= 1:
		box = box.Draw(paintEnableAll)
	default:
		partial := spec.State == EnablePartial
		box = box.Draw(func(d *ui.DrawContext) { paintEnableSwitch(d, partial, progress) })
	}
	return box
}

func paintEnableOff(d *ui.DrawContext)     { paintEnableSwitch(d, false, 0) }
func paintEnablePartial(d *ui.DrawContext) { paintEnableSwitch(d, true, 1) }
func paintEnableAll(d *ui.DrawContext)     { paintEnableSwitch(d, false, 1) }

func paintEnableSwitch(d *ui.DrawContext, partial bool, progress float32) {
	theme := *d.Theme
	if !partial {
		theme.Primary = theme.Success
	}
	scale := theme.Metrics.ControlHeight / 32
	thumbSize := float32(12) * scale
	look := components.SwitchRecipe(theme, d.State, progress)
	radius := d.Rect.Height / 2
	d.Canvas.Elevate(d.Rect, radius, look.Shadow)
	if look.Bordered {
		ringRect := gfx.Rect{
			X:      d.Rect.X - look.RingWidth,
			Y:      d.Rect.Y - look.RingWidth,
			Width:  d.Rect.Width + look.RingWidth*2,
			Height: d.Rect.Height + look.RingWidth*2,
		}
		d.Canvas.Rounded(ringRect, radius+look.RingWidth, look.Ring)
		if theme.Background.Alpha < 1 {
			d.Canvas.Rounded(d.Rect, radius, look.Track)
			d.Canvas.RoundedOutline(d.Rect, radius, 1, look.Border)
		} else {
			d.Canvas.RoundedBorder(d.Rect, radius, 1, look.Border.Over(theme.Background), look.Track.Over(theme.Background))
		}
	} else {
		d.Canvas.Rounded(d.Rect, radius, look.Track)
	}
	inset := 1 * scale
	thumbX := gfx.Lerp(d.Rect.X+inset, d.Rect.X+d.Rect.Width-thumbSize-inset, progress)
	thumbY := d.Rect.Y + (d.Rect.Height-thumbSize)/2
	d.Canvas.Rounded(gfx.Rect{X: thumbX, Y: thumbY, Width: thumbSize, Height: thumbSize}, thumbSize/2, look.Thumb)
}

// ListSwitch clips the hit region to keep clicks on the label independent
// while preserving the clickable margin to the right of the track.
func ListSwitch(f ui.C, theme gfx.Theme, inset float32, spec EnableSwitchSpec) ui.Box {
	_, hitHeight := components.SwitchHitExtent(theme, true)
	var toggle ui.Box
	ui.Row(f).Shrink(0).Height(hitHeight).Items(ui.Center).PadSides(0, inset, 0, 2).Clip().Children(func() {
		toggle = EnableSwitch(f, theme, spec)
	})
	return toggle
}
