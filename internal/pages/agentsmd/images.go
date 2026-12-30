package agentsmd

import (
	"context"

	"github.com/lizhian/vam/internal/previewimage"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/markdown"
)

// Use exactly the image destinations the Markdown preview can render.
// Code examples and ordinary hyperlinks must not cause network requests.
func imageReferences(doc *markdown.Document) previewimage.Batch {
	var batch previewimage.Batch
	add := func(spans []markdown.Span) {
		for _, span := range spans {
			batch.Add(span.Image)
		}
	}
	for i := range doc.Blocks {
		block := &doc.Blocks[i]
		add(doc.Spans(block))
		for _, cell := range doc.Cells(block) {
			add(doc.CellSpans(cell))
		}
	}
	return batch
}

// The window only reads the channel belonging to its current request.
// Detaching it also discards results queued before a draft switch or edit.
type imageState struct {
	cancel    context.CancelFunc
	results   <-chan previewimage.Result
	bitmaps   map[string]gfx.Bitmap
	errorText string
}

func (v *editorView) clearImages() {
	if v.images.cancel != nil {
		v.images.cancel()
	}
	if len(v.images.bitmaps) > 0 {
		// Reusing MarkdownView's layout buffers keeps previous Bitmap.Pix
		// slices alive even after a layout with no images.
		v.rendered = components.MarkdownView{}
	}
	v.images = imageState{}
	v.ready = false
}

func (s *imageState) lookup(url string) (gfx.Bitmap, bool) {
	b, ok := s.bitmaps[url]
	return b, ok
}

func (v *editorView) loadImages() {
	v.clearImages()
	ctx, cancel := context.WithCancel(context.Background())
	v.images.cancel = cancel
	v.images.results = v.requests.Load(ctx, v.p.invalidate)
}

func (p *Page) Wake() {
	v := p.editor
	if v.images.results == nil {
		return
	}
	d := v.binding
	if d == nil || d.body.String() != v.cachedSource {
		v.clearImages()
		return
	}
	for {
		select {
		case result, ok := <-v.images.results:
			if !ok {
				v.images.cancel()
				v.images.cancel = nil
				v.images.results = nil
				return
			}
			if result.Err != nil {
				v.images.errorText = result.Err.Error()
				continue
			}
			if v.images.bitmaps == nil {
				v.images.bitmaps = make(map[string]gfx.Bitmap)
			}
			im := result.Pixels
			v.images.bitmaps[result.URL] = gfx.Bitmap{
				Pix: im.Pix, Stride: im.Stride,
				Width: im.Rect.Dx(), Height: im.Rect.Dy(),
				ID: result.ID, Version: 1,
			}
			v.ready = false
		default:
			return
		}
	}
}
