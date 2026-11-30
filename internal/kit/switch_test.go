package kit

import (
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func drawKitPage(page *ui.Page, canvas *gfx.Canvas, view func(ui.C)) {
	canvas.Reset()
	canvas.BeginFrame()
	page.Draw(canvas, gfx.Rect{Width: 200, Height: 80}, view)
	canvas.EndFrame()
}

func TestEnableSwitchColorsThumbAndAccessibility(t *testing.T) {
	themes := map[string]gfx.Theme{
		"light": gfx.LightTheme(),
		"dark":  gfx.DarkTheme(),
	}
	for themeName, theme := range themes {
		dark := themeName == "dark"
		darkOff := theme.Input
		darkOff.Alpha *= 0.80

		cases := []struct {
			name        string
			state       EnableState
			disabled    bool
			wantTrack   gfx.Color
			wantThumbOn bool
			wantChecked bool
			wantMixed   bool
		}{
			{
				name:      "off",
				state:     EnableOff,
				wantTrack: map[bool]gfx.Color{false: theme.Input, true: darkOff}[dark],
			},
			{
				name:        "partial",
				state:       EnablePartial,
				wantTrack:   theme.Primary,
				wantThumbOn: true,
				wantMixed:   true,
			},
			{
				name:        "all",
				state:       EnableAll,
				wantTrack:   theme.Success,
				wantThumbOn: true,
				wantChecked: true,
			},
			{
				name:        "disabled_all",
				state:       EnableAll,
				disabled:    true,
				wantTrack:   theme.Success.WithAlpha(theme.Success.Alpha * 0.50),
				wantThumbOn: true,
				wantChecked: true,
			},
		}

		thumbXByState := map[EnableState]float32{}
		for _, tc := range cases {
			t.Run(themeName+"/"+tc.name, func(t *testing.T) {
				var tree gfx.Tree
				id := tree.ID(tree.Feature("kit"), "switch")
				canvas := &gfx.Canvas{}
				canvas.SetTree(&tree)
				localTheme := theme
				page := ui.NewPage(ui.PageConfig{Tree: &tree, Theme: &localTheme})

				drawKitPage(page, canvas, func(f ui.C) {
					ui.Row(f).Fill().Children(func() {
						EnableSwitch(f, localTheme, EnableSwitchSpec{
							ID:       id,
							Label:    "启用技能",
							State:    tc.state,
							Disabled: tc.disabled,
						})
					})
				})

				rects := canvas.Rectangles()
				if len(rects) < 2 {
					t.Fatalf("rectangles = %d, want at least 2 (track + thumb)", len(rects))
				}
				track, thumb := rects[0], rects[1]
				if track.Color != tc.wantTrack {
					t.Fatalf("track color = %+v, want %+v", track.Color, tc.wantTrack)
				}
				trackMid := track.Bounds.X + track.Bounds.Width/2
				thumbMid := thumb.Bounds.X + thumb.Bounds.Width/2
				if tc.wantThumbOn {
					if thumbMid <= trackMid {
						t.Fatalf("thumb center = %v, want on right side (> %v)", thumbMid, trackMid)
					}
					if prev, ok := thumbXByState[EnablePartial]; ok && tc.state == EnableAll && !tc.disabled && thumb.Bounds.X != prev {
						t.Fatalf("all thumb X = %v, partial thumb X = %v, want equal", thumb.Bounds.X, prev)
					}
					if prev, ok := thumbXByState[EnableAll]; ok && tc.state == EnablePartial && thumb.Bounds.X != prev {
						t.Fatalf("partial thumb X = %v, all thumb X = %v, want equal", thumb.Bounds.X, prev)
					}
					if !tc.disabled {
						thumbXByState[tc.state] = thumb.Bounds.X
					}
				} else if thumbMid >= trackMid {
					t.Fatalf("thumb center = %v, want on left side (< %v)", thumbMid, trackMid)
				}

				hits := canvas.Hits()
				if len(hits) != 1 {
					t.Fatalf("hits = %d, want 1", len(hits))
				}
				hit := hits[0]
				if hit.Role != gfx.RoleSwitch || hit.Label != "启用技能" || hit.Disabled != tc.disabled || hit.Checked != tc.wantChecked || hit.Mixed != tc.wantMixed {
					t.Fatalf("hit = %+v, want role=switch label=启用技能 disabled=%v checked=%v mixed=%v", hit, tc.disabled, tc.wantChecked, tc.wantMixed)
				}
			})
		}
	}
}

func TestEnableSwitchSteadyStateZeroAllocs(t *testing.T) {
	var tree gfx.Tree
	scope := tree.Feature("kit")
	offID := tree.ID(scope, "off")
	partialID := tree.ID(scope, "partial")
	allID := tree.ID(scope, "all")
	theme := gfx.LightTheme()
	canvas := &gfx.Canvas{}
	canvas.SetTree(&tree)
	page := ui.NewPage(ui.PageConfig{Tree: &tree, Theme: &theme})

	view := func(f ui.C) {
		ui.Row(f).Gap(8).Children(func() {
			EnableSwitch(f, theme, EnableSwitchSpec{ID: offID, Label: "off", State: EnableOff})
			EnableSwitch(f, theme, EnableSwitchSpec{ID: partialID, Label: "partial", State: EnablePartial})
			EnableSwitch(f, theme, EnableSwitchSpec{ID: allID, Label: "all", State: EnableAll})
		})
	}
	drawKitPage(page, canvas, view)
	drawKitPage(page, canvas, view)

	if allocs := testing.AllocsPerRun(100, func() { drawKitPage(page, canvas, view) }); allocs != 0 {
		t.Fatalf("steady state EnableSwitch allocated %v times per frame, want 0", allocs)
	}
}
