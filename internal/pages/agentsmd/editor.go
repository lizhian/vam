package agentsmd

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lizhian/vam/internal/icons"
	"github.com/lizhian/vam/internal/kit"
	"github.com/lizhian/vam/internal/previewimage"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/markdown"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/text/find"
	"github.com/vivaui/viva/ui"
)

// Draft text persists across selections, but native event handlers belong
// only to the current binding. Revisiting a draft creates a new binding.
type editorBinding struct {
	*draft
	titleInput, bodyInput app.TextInput
}

type editorIDs struct {
	title, body, find, tags                           gfx.ID
	sourceScroll, previewThumb, previewText, splitter gfx.ID
	library, loadImages                               kit.IconButtonSpec
}

type editorView struct {
	p                     *Page
	highlights            map[string][]components.CodeEditorRun
	highlightSource       string
	highlight             func(string, string, []components.CodeEditorRun) []components.CodeEditorRun
	cachedTags            []string
	tagLabels             []string
	showTags              bool
	selected, mode        string
	ids                   editorIDs
	titleField, findField ui.Field
	binding               *editorBinding
	code                  components.CodeEditor
	doc                   markdown.Document
	rendered              components.MarkdownView
	slot                  ui.Box
	slotted               bool
	bodyWidth             float32
	source, preview       gfx.Rect
	cachedSource          string
	parsed                bool
	requests              previewimage.Batch
	ready                 bool
	width, height         float32
	previewScroll         float32
	previewArea           components.ScrollArea
	previewDrag           bool
	previewGrab           float32
	selection             ui.TextRange
	selecting             bool
	find                  find.Session
	findOpen              bool
	focusFind             bool
	links, copies         gfx.Scope
	formats               gfx.Scope
	modePainter           func(*ui.DrawContext)
	modeOptions           [len(workspaceModes)]components.ButtonGroupOption
	tagRemoves            gfx.Scope
	splitDragging         bool
	split                 ui.SplitterState
	images                imageState
	updatedLabel          string
	updatedAt             time.Time
}

func newEditor(p *Page, scope gfx.Scope) *editorView {
	v := &editorView{p: p, mode: modeSource}
	v.ids = editorIDs{
		title: p.tree.ID(scope, "title"), body: p.tree.ID(scope, "body"),
		find: p.tree.ID(scope, "find"), tags: p.tree.ID(scope, "tags"),
		sourceScroll: p.tree.ID(scope, "source-scroll"),
		previewThumb: p.tree.ID(scope, "preview-thumb"),
		previewText:  p.tree.ID(scope, "preview-text"),
		splitter:     p.tree.ID(scope, "splitter"),
		library:      kit.IconButtonSpec{ID: p.tree.ID(scope, "library"), Label: "显示 / 隐藏片段列表", Icon: icons.PanelLeft},
		loadImages:   kit.IconButtonSpec{ID: p.tree.ID(scope, "load-images"), Label: "加载图片", Icon: icons.Image},
	}
	for i, m := range workspaceModes {
		v.modeOptions[i].ID = p.tree.ID(scope, m.mode)
	}
	v.links = p.tree.Sub(scope, p.tree.Name("links"))
	v.copies = p.tree.Sub(scope, p.tree.Name("copy-code"))
	v.formats = p.tree.Sub(scope, p.tree.Name("formats"))
	v.tagRemoves = p.tree.Sub(scope, p.tree.Name("tag-removes"))
	v.modePainter = v.drawModes
	v.findField.Bind(&v.find.Query)
	v.highlight = func(_ string, line string, dst []components.CodeEditorRun) []components.CodeEditorRun {
		return append(dst, v.highlights[line]...)
	}
	return v
}
func (v *editorView) bind() {
	v.code = components.CodeEditor{}
	v.selection = ui.TextRange{}
	v.clearImages()
	v.binding = nil
	if d := v.p.buffer(v.selected); d != nil {
		v.binding = &editorBinding{draft: d}
		v.binding.titleInput = v.newTextInput(d.title)
		v.binding.bodyInput = v.newTextInput(d.body)
		v.titleField.Bind(d.title)
	}
}

func (v *editorView) paint(c *gfx.Canvas, theme gfx.Theme) {
	v.source = gfx.Rect{}
	v.preview = gfx.Rect{}
	if !v.slotted {
		return
	}
	d := v.binding
	if d == nil {
		return
	}
	b := v.slot.Rect()
	v.bodyWidth = b.Width
	if b.Width <= 0 || b.Height <= 0 {
		return
	}
	if v.focusFind {
		c.RequestFocus(v.ids.find)
		v.focusFind = false
	}
	mode := v.mode
	if mode == modeSplit && b.Width < 640 {
		mode = modeSource
	}
	switch mode {
	case modePreview:
		v.preview = b
	case modeSplit:
		if v.split.Pos <= 0 || v.split.Pos > b.Width-100 {
			v.split.Pos = b.Width / 2
		}
		v.source = b
		v.source.Width = v.split.Pos - 4
		v.preview = b
		v.preview.X += v.split.Pos + 4
		v.preview.Width -= v.split.Pos + 4
		c.HitWithOptions(v.ids.splitter, gfx.Rect{X: b.X + v.split.Pos - 3, Y: b.Y, Width: 6, Height: b.Height}, "调整编辑分栏", gfx.HitOptions{Cursor: gfx.PointerCursorResizeHorizontal})
	default:
		v.source = b
	}
	if v.source.Width > 0 {
		if v.highlights == nil || v.highlightSource != d.body.String() {
			v.highlightSource = d.body.String()
			v.highlights = map[string][]components.CodeEditorRun{}
			for _, line := range strings.Split(v.highlightSource, "\n") {
				if _, ok := v.highlights[line]; !ok {
					v.highlights[line] = highlightMarkdown("markdown", line, nil)
				}
			}
		}
		r := d.body.Selection()
		snap := components.CodeEditorSnapshot{ID: v.ids.body, Label: "Markdown 源码", Value: d.body.String(), Wrap: true, LineNumbers: true, Focused: c.Focused() == v.ids.body, ShowCaret: true, Caret: d.body.ByteOffset(r.End), SelectionStart: d.body.ByteOffset(r.Start), SelectionEnd: d.body.ByteOffset(r.End), FontSize: 13, TabWidth: 4, Language: "markdown", Highlight: v.highlight, CurrentLine: true, MatchBrackets: true, ScrollbarID: v.ids.sourceScroll}
		if composition, ok := d.body.Composition(); ok {
			snap.CompositionStart = d.body.ByteOffset(composition.Start)
			snap.CompositionEnd = d.body.ByteOffset(composition.End)
		}
		if v.findOpen {
			v.find.Update(d.body.String())
			snap.Marks = v.find.Matches()
		}
		v.code.Paint(c, theme, v.source, snap)
	}
	if v.preview.Width > 0 {
		v.paintPreview(c, theme, d.body.String())
	}
}

// Source-only editing needs no Markdown parse unless an image might be
// present. Resizing and new bitmaps require layout but never another parse.
func (v *editorView) updateDocument(source string, preview bool) {
	if v.cachedSource != source {
		v.clearImages()
		v.requests = previewimage.Batch{}
		v.selection = ui.TextRange{}
		v.cachedSource = source
		v.parsed = false
		if !preview && !strings.Contains(source, "![") {
			return
		}
	} else if !preview {
		return
	}
	if !v.parsed {
		v.doc.Parse(source)
		v.parsed = true
		v.requests = imageReferences(&v.doc)
	}
}

func (v *editorView) paintPreview(c *gfx.Canvas, theme gfx.Theme, source string) {
	b := v.preview
	width := max(1, b.Width-14)
	v.updateDocument(source, true)
	if !v.ready || v.width != width {
		v.height = v.rendered.Layout(c, components.MarkdownStyle{Size: 13, LineHeight: 19, CodeInset: 28, Image: v.images.lookup}, &v.doc, width)
		v.width = width
		v.ready = true
	}
	v.previewScroll = min(max(0, v.previewScroll), max(0, v.height-b.Height))
	area := components.BeginScrollArea(c, theme, b, gfx.Size{Width: b.Width, Height: v.height + 12}).Offset(0, v.previewScroll).VerticalScrollbar(v.ids.previewThumb, "滚动预览", "")
	v.previewArea = area
	geo := area.BeginContent()
	v.previewScroll = geo.OffsetY
	c.HitWithOptions(v.ids.previewText, b, "预览文本", gfx.HitOptions{Role: gfx.RoleGroup, SkipTab: true, ReadOnly: true, Cursor: gfx.PointerCursorText})
	origin := gfx.Point{X: b.X + 6, Y: geo.Content.Y + 6}
	v.rendered.Paint(c, components.MarkdownPaint{Look: components.MarkdownLookFor(theme), X: origin.X, Y: origin.Y, Clip: b, Links: v.links, Selection: v.selection})
	for i, code := range v.rendered.Codes() {
		bounds := code.Bounds
		bounds.X += origin.X
		bounds.Y += origin.Y
		button := gfx.Rect{X: bounds.X + bounds.Width - 30, Y: bounds.Y + 3, Width: 26, Height: 22}
		if contains(b, button.X, button.Y) && contains(b, button.X+button.Width, button.Y+button.Height) {
			components.BeginButton(c, theme, v.copies.At(i), button).Height(22).WithIcon(icons.Copy).IconSmall().Ghost("复制代码")
		}
	}
	area.EndContent()
	if index, ok := c.ClickedIn(v.links); ok {
		target := v.rendered.Link(index)
		c.AfterPaint(func() { v.p.result(app.OpenURL(target)) })
	}
	if index, ok := c.ClickedIn(v.copies); ok {
		var codes []string
		for _, block := range v.doc.Blocks {
			if block.Kind == markdown.Code {
				codes = append(codes, block.Text)
			}
		}
		if index < len(codes) {
			value := codes[index]
			c.AfterPaint(func() { v.p.result(app.SetClipboardText(value)) })
		}
	}
}
func contains(r gfx.Rect, x, y float32) bool {
	return x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height
}
func (v *editorView) scroll(e gfx.ScrollEvent) gfx.EventResult {
	if contains(v.source, e.X, e.Y) {
		r := v.code.Scroll(e)
		if v.mode == modeSplit && v.code.MaxScrollY() > 0 {
			v.previewScroll = v.code.ScrollY() / v.code.MaxScrollY() * max(0, v.height-v.preview.Height)
		}
		return r
	}
	if contains(v.preview, e.X, e.Y) {
		v.previewScroll = max(0, min(max(0, v.height-v.preview.Height), v.previewScroll+e.DeltaY))
		if v.mode == modeSplit && v.height > v.preview.Height {
			v.code.SetScrollY(v.previewScroll / (v.height - v.preview.Height) * v.code.MaxScrollY())
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}
func (v *editorView) pointer(e gfx.PointerEvent) gfx.EventResult {
	if e.Kind == gfx.PointerDown && (e.Target == v.ids.body || e.Target == v.ids.title) {
		if v.binding == nil {
			return gfx.EventResult{Handled: true}
		}
	}
	if r := v.code.Pointer(e); r.Handled {
		return r
	}
	if e.Kind == gfx.PointerDown && e.Target == v.ids.splitter {
		v.splitDragging = true
	}
	if v.splitDragging {
		if e.Kind == gfx.PointerMove || e.Kind == gfx.PointerUp {
			v.split.Pos = max(100, min(v.slot.Rect().Width-100, e.X-v.slot.Rect().X))
			if e.Kind == gfx.PointerUp {
				v.splitDragging = false
				v.p.persistView()
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	}
	if e.Kind == gfx.PointerDown && e.Target == v.ids.previewThumb {
		v.previewDrag = true
		v.previewGrab = e.Y - v.previewArea.Geometry().VerticalThumb.Y
	}
	if v.previewDrag {
		v.previewScroll = v.previewArea.Geometry().VerticalOffsetForThumb(e.Y - v.previewGrab)
		if e.Kind == gfx.PointerUp {
			v.previewDrag = false
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	point := gfx.Point{X: e.X, Y: e.Y}
	if e.Kind == gfx.PointerDown && contains(v.preview, e.X, e.Y) {
		if offset, ok := v.rendered.OffsetAt(point); ok {
			v.selection = ui.TextRange{Anchor: offset, Focus: offset}
			v.selecting = true
		}
	}
	if v.selecting && (e.Kind == gfx.PointerMove || e.Kind == gfx.PointerUp) {
		if offset, ok := v.rendered.OffsetAt(point); ok {
			v.selection.Focus = offset
		}
		if e.Kind == gfx.PointerUp {
			v.selecting = false
			return gfx.EventResult{Handled: v.selection.Anchor != v.selection.Focus, Repaint: true}
		}
		return gfx.EventResult{Repaint: true}
	}
	return gfx.EventResult{}
}

// Stop a pending batch before the next paint can observe the new source.
// Moving the caret and editing the title keep the current document intact.
func (v *editorView) edited() {
	if v.binding.body.String() != v.cachedSource {
		v.clearImages()
	}
	v.p.invalidate()
}

func (v *editorView) newTextInput(editor *text.Editor) app.TextInput {
	bound := v.binding
	body := editor == bound.body
	return app.TextInput{
		HideNativeOverlays: body,
		OnEvent: func(event app.TextEvent) (app.TextState, error) {
			if v.binding != bound || v.p.store.Data.Snippet(v.selected) == nil {
				return app.TextState{}, nil
			}
			event.Apply(editor)
			if body {
				v.code.Reveal(editor.ByteOffset(editor.Caret()))
			}
			v.edited()
			return app.TextStateOf(editor), nil
		},
	}
}

func (v *editorView) stepFind(forward bool) {
	if v.binding == nil {
		return
	}
	d := v.binding
	v.find.Update(d.body.String())
	v.find.Step(d.body, forward)
	v.code.Reveal(d.body.ByteOffset(d.body.Caret()))
}
func (v *editorView) key(e gfx.KeyEvent) gfx.EventResult {
	if e.Release || v.p.modal.Open || v.p.tagsOpen {
		return gfx.EventResult{}
	}
	command := e.Modifiers&(gfx.ModifierMeta|gfx.ModifierControl) != 0
	if command && strings.ToLower(e.Text) == "c" && v.selection.Anchor != v.selection.Focus {
		return gfx.EventResult{Handled: true, ClipboardText: v.rendered.SelectedText(v.selection)}
	}
	if command && strings.ToLower(e.Text) == "f" {
		v.findOpen = true
		v.focusFind = true
		if v.mode == modePreview {
			v.mode = modeSource
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if v.findOpen && e.Target == v.ids.find && e.Key == gfx.KeyEnter {
		v.stepFind(e.Modifiers&gfx.ModifierShift == 0)
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if v.findOpen && e.Key == gfx.KeyEscape {
		v.findOpen = false
		return gfx.EventResult{Handled: true, Repaint: true, Focus: v.ids.body}
	}
	if e.Target != v.ids.body || v.binding == nil {
		return gfx.EventResult{}
	}
	d := v.binding
	if _, composing := d.body.Composition(); composing {
		return gfx.EventResult{}
	}
	if command, ok := components.CodeEditorCommandForKey(e); ok {
		if command.Apply(d.body) {
			v.edited()
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	}
	if movement, extend := components.TextareaMovementForKey(e.Key, e.Modifiers); movement != components.TextareaMoveNone {
		value := d.body.String()
		offset := v.code.Move(value, d.body.ByteOffset(d.body.Caret()), movement)
		d.body.MoveTo(utf8.RuneCountInString(value[:offset]), extend)
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func (v *editorView) format(cmd *formatCommand) {
	if v.binding == nil {
		return
	}
	body := v.binding.body
	if _, composing := body.Composition(); composing {
		return
	}
	r := body.Selection()
	r.Start, r.End = min(r.Start, r.End), max(r.Start, r.End)
	selected := body.String()[body.ByteOffset(r.Start):body.ByteOffset(r.End)]
	body.ReplaceRange(r, cmd.prefix+selected+cmd.suffix)
	v.edited()
}

func (v *editorView) openTags() {
	if !v.p.flush() {
		return
	}
	v.p.target = v.selected
	v.p.tagQuery.SetText("")
	v.p.tagWords = nil
	v.p.tagsOpen = !v.p.tagsOpen
}
