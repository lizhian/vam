package projects

import (
	"strings"

	"github.com/lizhian/vam/internal/domain"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/base"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/markdown"
	"github.com/vivaui/viva/ui"
)

type previewTargetKind uint8

const (
	previewNone previewTargetKind = iota
	previewSkill
	previewSnippet
	previewRetained
)

const (
	previewBodySize    = 13
	previewBodyLeading = 19
	previewMinHeight   = 120
)

type previewReader struct {
	open      bool
	kind      previewTargetKind
	key       string
	title     string
	subtitle  string
	err       error
	parsed    markdown.Document
	view      components.MarkdownView
	scroll    ui.ScrollState
	links     gfx.Scope
	slot      ui.Box
	slotted   bool
	width     float32
	height    float32
	area      gfx.Rect
	selection base.TextRange
	selecting bool
}

func (r *previewReader) show(kind previewTargetKind, key, title, subtitle, md string, err error) {
	links := r.links
	*r = previewReader{
		open:     true,
		kind:     kind,
		key:      key,
		title:    title,
		subtitle: subtitle,
		err:      err,
		links:    links,
	}
	if err == nil {
		r.parsed.Parse(domain.RewriteLinks(md))
	}
}

func (r *previewReader) close() {
	*r = previewReader{links: r.links}
}

func (r *previewReader) paint(canvas *gfx.Canvas, theme gfx.Theme) {
	if !r.slotted || !r.open || r.err != nil {
		return
	}
	area := r.slot.Rect()
	if area.Width <= 0 || area.Height <= 0 {
		return
	}
	r.area = area
	r.scroll.Viewport = area.Height
	if r.width != area.Width {
		r.height = r.view.Layout(canvas, components.MarkdownStyle{Size: previewBodySize, LineHeight: previewBodyLeading}, &r.parsed, area.Width)
		r.width = area.Width
	}
	r.scroll.Content = r.height
	if r.scroll.Offset > r.scroll.Max() {
		r.scroll.Offset = r.scroll.Max()
	}
	r.view.Paint(canvas, components.MarkdownPaint{
		Look:      components.MarkdownLookFor(theme),
		X:         area.X,
		Y:         area.Y - r.scroll.Offset,
		Clip:      area,
		Links:     r.links,
		Selection: r.selection,
	})
	if index, ok := canvas.ClickedIn(r.links); ok {
		target := r.view.Link(index)
		if target != "" {
			if _, local := domain.LinkTarget(target); !local {
				_ = app.OpenURL(target)
			}
		}
	}
}

func (r *previewReader) handleScroll(event gfx.ScrollEvent) gfx.EventResult {
	if !r.slotted || !r.open || !covers(r.area, event.X, event.Y) {
		return gfx.EventResult{}
	}
	return r.scroll.Wheel(event)
}

func (r *previewReader) handlePointer(event gfx.PointerEvent) gfx.EventResult {
	point := gfx.Point{X: event.X, Y: event.Y}
	switch event.Kind {
	case gfx.PointerDown:
		if !r.slotted || !r.open || !covers(r.area, event.X, event.Y) {
			return gfx.EventResult{}
		}
		offset, ok := r.view.OffsetAt(point)
		if !ok {
			return gfx.EventResult{}
		}
		r.selection = base.TextRange{Anchor: offset, Focus: offset}
		r.selecting = true
		return gfx.EventResult{Repaint: true}
	case gfx.PointerMove:
		if !r.selecting {
			return gfx.EventResult{}
		}
		if offset, ok := r.view.OffsetAt(point); ok {
			r.selection.Focus = offset
		}
		return gfx.EventResult{Repaint: true}
	case gfx.PointerUp:
		if !r.selecting {
			return gfx.EventResult{}
		}
		if offset, ok := r.view.OffsetAt(point); ok {
			r.selection.Focus = offset
		}
		r.selecting = false
		if r.selection.Anchor != r.selection.Focus {
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		return gfx.EventResult{Repaint: true}
	}
	return gfx.EventResult{}
}

func (r *previewReader) handleShortcut(event gfx.KeyEvent) gfx.EventResult {
	if !r.open || event.Text != "c" || event.Modifiers&(gfx.ModifierMeta|gfx.ModifierControl) == 0 {
		return gfx.EventResult{}
	}
	if r.selection.Anchor == r.selection.Focus {
		return gfx.EventResult{}
	}
	text := r.view.SelectedText(r.selection)
	if text == "" {
		return gfx.EventResult{}
	}
	return gfx.EventResult{Handled: true, ClipboardText: text}
}

func formatSkillMarkdown(doc domain.Document, fallbackName string) string {
	var b strings.Builder
	name := doc.Name
	if name == "" {
		name = fallbackName
	}
	if name != "" {
		b.WriteString("# ")
		b.WriteString(name)
		b.WriteString("\n\n")
	}
	if doc.Description != "" {
		b.WriteString(doc.Description)
		b.WriteString("\n\n")
	}
	b.WriteString(doc.Body)
	return b.String()
}

func covers(area gfx.Rect, x, y float32) bool {
	return x >= area.X && x < area.X+area.Width && y >= area.Y && y < area.Y+area.Height
}
