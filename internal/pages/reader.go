package pages

import (
	"slices"

	"github.com/lizhian/vam/internal/domain"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/markdown"
	"github.com/vivaui/viva/ui"
)

// Reader owns the layout, viewport and text selection of one read-only
// Markdown document. Choice of document and split geometry belong to the page.
type Reader struct {
	Title, ErrorText string
	links            gfx.Scope
	parsed           markdown.Document
	view             components.MarkdownView
	scroll           ui.ScrollState
	slot             ui.Box
	area             gfx.Rect
	layoutWidth      float32
	selection        ui.TextRange
	selecting        bool
}

// NewReader registers the document once, in paint order. The last reader
// under the pointer gets the event. All readers on a page share one selection.
func (b *Base) NewReader(links gfx.Scope) *Reader {
	r := &Reader{links: links}
	b.readers = append(b.readers, r)
	return r
}

// Show replaces all state from the previous document, including scroll,
// layout and selection. Pages choose where to present the title and error.
func (r *Reader) Show(title, body string, err error) {
	r.Clear()
	r.Title = title
	if err != nil {
		r.ErrorText = err.Error()
		return
	}
	r.parsed.Parse(domain.RewriteLinks(body))
}

func (r *Reader) Clear() { *r = Reader{links: r.links} }

// Place reserves the slot for this frame only. PaintReaders consumes it.
func (r *Reader) Place(slot ui.Box) { r.slot = slot }

func (r *Reader) Height() float32 { return r.area.Height }

func (r *Reader) paint(canvas *gfx.Canvas, theme gfx.Theme) {
	r.area = gfx.Rect{}
	if r.slot.Valid() {
		r.area = r.slot.Rect()
		r.slot = ui.Box{}
	}
	area := r.area
	if area.Width <= 0 || area.Height <= 0 {
		r.selecting = false
		return
	}
	r.scroll.Viewport = area.Height
	if r.layoutWidth != area.Width {
		style := components.MarkdownStyle{Size: 13, LineHeight: 19}
		r.scroll.Content = r.view.Layout(canvas, style, &r.parsed, area.Width)
		r.layoutWidth = area.Width
	}
	r.scroll.Offset = min(r.scroll.Offset, r.scroll.Max())
	r.view.Paint(canvas, components.MarkdownPaint{
		Look: components.MarkdownLookFor(theme),
		X:    area.X, Y: area.Y - r.scroll.Offset, Clip: area,
		Links: r.links, Selection: r.selection,
	})
}

// PaintReaders opens external links and returns any local destination to the
// page. Only the Skills page has a local file navigation context.
func (b *Base) PaintReaders(canvas *gfx.Canvas, theme gfx.Theme) string {
	for _, r := range b.readers {
		r.paint(canvas, theme)
	}
	for _, r := range slices.Backward(b.readers) {
		if r.area.Width <= 0 || r.area.Height <= 0 {
			continue
		}
		index, ok := canvas.ClickedIn(r.links)
		if !ok {
			continue
		}
		target := r.view.Link(index)
		if target == "" {
			continue
		}
		if file, local := domain.LinkTarget(target); local {
			return file
		}
		_ = app.OpenURL(target)
		break
	}
	return ""
}

func (b *Base) readerAt(x, y float32) *Reader {
	for _, r := range slices.Backward(b.readers) {
		a := r.area
		if x >= a.X && x < a.X+a.Width && y >= a.Y && y < a.Y+a.Height {
			return r
		}
	}
	return nil
}

func (b *Base) Scroll(event gfx.ScrollEvent) gfx.EventResult {
	if r := b.readerAt(event.X, event.Y); r != nil {
		return r.scroll.Wheel(event)
	}
	return gfx.EventResult{}
}

func (b *Base) Pointer(event gfx.PointerEvent) gfx.EventResult {
	point := gfx.Point{X: event.X, Y: event.Y}
	switch event.Kind {
	case gfx.PointerDown:
		r := b.readerAt(event.X, event.Y)
		if r == nil {
			break
		}
		offset, ok := r.view.OffsetAt(point)
		if !ok {
			break
		}
		for _, other := range b.readers {
			other.selection = ui.TextRange{}
			other.selecting = false
		}
		r.selection = ui.TextRange{Anchor: offset, Focus: offset}
		r.selecting = true
		return gfx.EventResult{Repaint: true}
	case gfx.PointerMove, gfx.PointerUp:
		for _, r := range b.readers {
			if !r.selecting {
				continue
			}
			if offset, ok := r.view.OffsetAt(point); ok {
				r.selection.Focus = offset
			}
			r.selecting = event.Kind != gfx.PointerUp
			// A drag across a link must not deliver a click on release.
			dragged := !r.selecting && r.selection.Anchor != r.selection.Focus
			return gfx.EventResult{Handled: dragged, Repaint: true}
		}
	}
	return gfx.EventResult{}
}

func (b *Base) Shortcut(event gfx.KeyEvent) gfx.EventResult {
	if event.Text == "c" && event.Modifiers&(gfx.ModifierMeta|gfx.ModifierControl) != 0 {
		for _, r := range b.readers {
			if r.area.Width > 0 && r.area.Height > 0 && r.selection.Anchor != r.selection.Focus {
				if text := r.view.SelectedText(r.selection); text != "" {
					return gfx.EventResult{Handled: true, ClipboardText: text}
				}
			}
		}
	}
	return gfx.EventResult{}
}
