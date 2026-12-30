package agentsmd

import (
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/lizhian/vam/internal/previewimage"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func imageEditor(t *testing.T, source string) (*Page, *app.Driver) {
	t.Helper()
	p, cfg := testPage(t)
	p.buffer(p.editor.selected).body.Insert("\n\n" + source + "\n")
	p.editor.mode = "preview"
	cfg.OnWake = p.Wake
	driver, err := app.NewDriver(cfg, new(gfx.Canvas))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return p, driver
}

func awaitImage(t *testing.T, p *Page, d *app.Driver, url string) gfx.Bitmap {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
		if bitmap, ok := p.editor.images.lookup(url); ok {
			return bitmap
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("no image for %q: %s", url, p.errorText)
	return gfx.Bitmap{}
}

func TestPreviewImagesRequireExplicitLoad(t *testing.T) {
	pixel := image.NewRGBA(image.Rect(0, 0, 2, 1))
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_ = png.Encode(w, pixel)
	}))
	defer server.Close()
	url := server.URL + "/image"
	p, driver := imageEditor(t, "![photo]("+url+")")
	if requests.Load() != 0 || len(p.editor.images.bitmaps) > 0 {
		t.Fatal("fetched without consent")
	}
	click(t, driver, "加载图片")
	bitmap := awaitImage(t, p, driver, url)
	if bitmap.Width != 2 || bitmap.Height != 1 || bitmap.Version != 1 || bitmap.ID == 0 || requests.Load() != 1 {
		t.Errorf("image=%+v requests=%d", bitmap, requests.Load())
	}
}

func TestCodeExampleDoesNotOfferRemoteImageRequests(t *testing.T) {
	_, driver := imageEditor(t, "```md\n![example](https://example.invalid/in-code)\n```\n\n`![example](https://example.invalid/inline)`")
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "加载图片" {
			t.Fatal("offered to load a URL that only appears in code")
		}
	}
}

func TestPreviewImageResultsCannotCrossADraftChange(t *testing.T) {
	for _, change := range []string{"edited", "switched"} {
		t.Run(change, func(t *testing.T) {
			p, _ := imageEditor(t, "![photo](https://example.invalid/image)")
			v := p.editor
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			results := make(chan previewimage.Result, 2)
			results <- previewimage.Result{URL: "old", Pixels: image.NewRGBA(image.Rect(0, 0, 2, 1))}
			results <- previewimage.Result{URL: "old", Err: errors.New("stale result")}
			close(results)
			v.images.cancel = cancel
			v.images.results = results
			if change == "edited" {
				p.buffer(v.selected).body.Insert("updated")
			} else {
				id := p.store.Data.Add("another", v.cachedSource)
				p.selectSnippet(id)
			}
			p.Wake()
			if ctx.Err() == nil || len(v.images.bitmaps) != 0 || v.images.results != nil || p.errorText != "" {
				t.Errorf("stale result after %s: %+v, %v", change, v.images, p.errorText)
			}
		})
	}
}

func TestPreviewImageReferencesFollowTheRenderedMarkdown(t *testing.T) {
	pixel := image.NewRGBA(image.Rect(0, 0, 1, 1))
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/table" {
			t.Errorf("unexpected image request %q", r.URL.Path)
		}
		_ = png.Encode(w, pixel)
	}))
	defer server.Close()
	url := server.URL + "/table"
	p, d := imageEditor(t, "[ordinary link]("+server.URL+"/link)\n\n| image | value |\n| --- | --- |\n| ![cell]("+url+") | 1 |\n\n`![ignored]("+server.URL+"/inline)`")
	if p.editor.requests.Empty() {
		t.Fatal("missed image inside a table")
	}
	click(t, d, "加载图片")
	awaitImage(t, p, d, url)
	if err := d.Resize(930, 620); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.editor.images.lookup(url); !ok || calls.Load() != 1 {
		t.Fatalf("layout lost the image or fetched again: %d", calls.Load())
	}
}

// A non-empty Markdown layout holds a second reference to the decoded
// pixels. A weak reference tests lifetime without depending on Viva internals.
func bindTestImage(v *editorView, url string) weak.Pointer[byte] {
	pixels := make([]byte, 256*256*4)
	v.images.bitmaps = map[string]gfx.Bitmap{url: {Pix: pixels, Width: 256, Height: 256, Stride: 1024, ID: 123, Version: 1}}
	v.ready = false
	return weak.Make(&pixels[0])
}

func TestSwitchingDraftReleasesRenderedPixels(t *testing.T) {
	const url = "https://example.invalid/image"
	p, d := imageEditor(t, "![pic]("+url+")")
	paint := func() {
		p.invalidate()
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
	}
	pixels := bindTestImage(p.editor, url)
	paint()
	runtime.GC()
	if pixels.Value() == nil {
		t.Fatal("dropped active image")
	}
	id := p.store.Data.Add("next", "plain text")
	p.selectSnippet(id)
	for range 5 {
		paint()
	}
	if p.editor.rendered.PlainText() != "plain text" || len(p.editor.images.bitmaps) != 0 {
		t.Fatal("stale preview")
	}
	runtime.GC()
	if pixels.Value() != nil {
		t.Error("previous image still retained by a live editor")
	}
	runtime.KeepAlive(p)
	runtime.KeepAlive(d)
}

func TestImageErrorsStaySeparateFromDraftSaveFailures(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	p, d := imageEditor(t, "![bad]("+server.URL+"/missing)")
	id := p.store.Data.Add("next", "plain")
	if !p.flush() {
		t.Fatal(p.errorText)
	}
	const saveError = "写入指令库失败"
	p.result(errors.New(saveError))
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	visible := func(text string) bool {
		for _, label := range d.Snapshot().Labels {
			if label.Value == text {
				return true
			}
		}
		return false
	}
	click(t, d, "加载图片")
	until := time.Now().Add(3 * time.Second)
	for !visible("图片 HTTP 404") && time.Now().Before(until) {
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	if !visible("图片 HTTP 404") || !visible(saveError) || p.errorText != saveError {
		t.Errorf("image error masked the save state: %q", p.errorText)
	}
	p.selectSnippet(id)
	p.invalidate()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	if visible("图片 HTTP 404") || calls.Load() != 1 {
		t.Errorf("image error followed the next snippet or retried without consent, calls=%d", calls.Load())
	}
}

func TestImageRequestStopsAtBodyEditBeforeRepaint(t *testing.T) {
	for _, kind := range []string{"native", "format", "command"} {
		t.Run(kind, func(t *testing.T) {
			p, _ := imageEditor(t, "![image](https://example.invalid/old)")
			v := p.editor
			v.mode = modeSource
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			v.images.cancel = cancel
			v.images.results = make(chan previewimage.Result)
			title := p.TextInput(app.TextInputContext{ID: v.ids.title})
			title.OnEvent(app.TextEvent{Kind: app.TextInsert, Text: "new title"})
			body := p.TextInput(app.TextInputContext{ID: v.ids.body})
			body.OnEvent(app.TextEvent{Kind: app.TextCommandEvent, Command: app.TextSelectAll})
			if ctx.Err() != nil {
				t.Fatal("title or selection cancelled images")
			}
			before := v.binding.body.String()
			switch kind {
			case "native":
				body.OnEvent(app.TextEvent{Kind: app.TextInsert, Text: "plain"})
			case "format":
				v.format(&formatCommands[0])
			case "command":
				v.key(gfx.KeyEvent{Target: v.ids.body, Key: gfx.KeyTab})
			}
			if v.binding.body.String() == before {
				t.Fatal("fixture did not change the body")
			}
			if ctx.Err() == nil || v.images.results != nil {
				t.Fatal("draft editing kept the old download active until repaint")
			}
		})
	}
}
