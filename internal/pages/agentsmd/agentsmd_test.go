package agentsmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lizhian/vam/internal/instructions"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
)

func testPage(t testing.TB) (*Page, app.Config) { return testPageTheme(t, gfx.LightTheme()) }
func testPageTheme(t testing.TB, theme gfx.Theme) (*Page, app.Config) {
	t.Helper()
	root := t.TempDir()
	var tree gfx.Tree
	invalidator := &app.Invalidator{}
	p := New(&tree, tree.Feature("instructions"), Options{Invalidator: invalidator, Storage: instructions.Config{Root: filepath.Join(root, "library"), Target: filepath.Join(root, "agents", "AGENTS.md")}})
	p.Enter()
	if p.loadErr != "" {
		t.Fatal(p.loadErr)
	}
	id := p.store.Data.Add("中文回复", "# 回答规范\n\n请使用中文。\n\n```go\nfmt.Println(\"hello\")\n```\n")
	p.store.Data.Snippet(id).Enabled = true
	p.save(true)
	p.selectSnippet(id)
	page := ui.NewPage(ui.PageConfig{Tree: &tree, Theme: &theme})
	config := app.Config{Invalidator: invalidator, Tree: &tree, Width: 1100, Height: 720, MinWidth: 520, MinHeight: 400}
	config.Paint = func(c *gfx.Canvas, size gfx.Size) {
		bounds := gfx.Rect{Width: size.Width, Height: size.Height}
		c.Fill(bounds, theme.Background)
		page.Draw(c, bounds, func(f ui.C) {
			ui.Row(f).Fill().Children(func() {
				p.drawPane(f, theme, p.split.Pos)
				ui.Column(f).Grow(1).FillWidth().Children(func() { p.Content(f, theme) })
			})
			p.Dialog(f, theme)
		})
		p.Overlay(c, theme)
	}
	config.TextInput = p.TextInput
	config.OnKey = p.Key
	config.OnShortcut = p.Shortcut
	config.OnPointer = func(e gfx.PointerEvent) gfx.EventResult {
		if r := page.Pointer(e); r.Handled {
			return r
		}
		return p.Pointer(e)
	}
	config.OnScroll = func(e gfx.ScrollEvent) gfx.EventResult {
		if r := page.RouteWheel(e); r.Handled {
			return r
		}
		return p.Scroll(e)
	}
	return p, config
}
func click(t testing.TB, d *app.Driver, label string) {
	t.Helper()
	for _, h := range d.Snapshot().Hits {
		if h.Label == label {
			if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("missing control %q", label)
}
func switchTrackColor(t *testing.T, d *app.Driver, label string) gfx.Color {
	t.Helper()
	trackW, trackH := components.SwitchExtent(gfx.LightTheme(), true)
	for _, h := range d.Snapshot().Hits {
		if h.Label != label {
			continue
		}
		for _, p := range d.Snapshot().Primitives {
			if p.Kind == app.RectanglePrimitive && p.Bounds.Width == trackW && p.Bounds.Height == trackH &&
				p.Bounds.X >= h.Bounds.X && p.Bounds.Y >= h.Bounds.Y &&
				p.Bounds.X+p.Bounds.Width <= h.Bounds.X+h.Bounds.Width &&
				p.Bounds.Y+p.Bounds.Height <= h.Bounds.Y+h.Bounds.Height {
				return p.Color
			}
		}
		t.Fatalf("missing track primitive for %q", label)
	}
	t.Fatalf("missing control %q", label)
	return gfx.Color{}
}
func TestPageEditsGeneratesAndSwitches(t *testing.T) {
	p, config := testPage(t)
	var canvas gfx.Canvas
	d, err := app.NewDriver(config, &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	theme := gfx.LightTheme()
	if got := switchTrackColor(t, d, "启用片段 中文回复"); got != theme.Success {
		t.Fatalf("enabled snippet track = %+v, want Success %+v", got, theme.Success)
	}
	click(t, d, "Markdown 源码")
	if err := d.Type("\n新增指令"); err != nil {
		t.Fatal(err)
	}
	if !p.flush() {
		t.Fatal(p.errorText)
	}
	b, _ := os.ReadFile(p.store.Config.Target)
	if string(b) != p.store.Data.Merge() {
		t.Fatal("editor did not regenerate")
	}
	click(t, d, "启用片段 中文回复")
	if err := d.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	if got := switchTrackColor(t, d, "启用片段 中文回复"); got != theme.Input {
		t.Fatalf("disabled snippet track = %+v, want Input %+v", got, theme.Input)
	}
	b, _ = os.ReadFile(p.store.Config.Target)
	if len(b) != 0 {
		t.Fatal("switch did not disable output")
	}
	click(t, d, "预览")
	if p.editor.mode != "preview" {
		t.Fatal("mode not switched")
	}
}
func TestEditorCompositionNotSavedUntilCommit(t *testing.T) {
	p, _ := testPage(t)
	v := p.editor
	d := p.buffer(v.selected)
	input := p.TextInput(app.TextInputContext{ID: v.ids.body})
	input.OnEvent(app.TextEvent{Kind: app.TextSetMarked, Text: "输入", MarkedSelection: app.TextRange{Start: 2, End: 2}})
	if p.flush() {
		t.Fatal("saved composing text")
	}
	input.OnEvent(app.TextEvent{Kind: app.TextUnmark})
	if !p.flush() {
		t.Fatal("committed text not saved")
	}
	if p.store.Data.Snippet(v.selected).Body != d.body.String() {
		t.Fatal("editor body not persisted")
	}
}

func TestSaveFailureRetryStillGeneratesBody(t *testing.T) {
	p, _ := testPage(t)
	d := p.buffer(p.editor.selected)
	d.body.Insert("changed")
	d.dirty = true
	original := p.store.Config.Root
	p.store.Config.Root = p.store.Config.Target
	if p.flush() {
		t.Fatal("expected failure")
	}
	p.store.Config.Root = original
	if !p.flush() {
		t.Fatal(p.errorText)
	}
	b, _ := os.ReadFile(p.store.Config.Target)
	if string(b) != p.store.Data.Merge() {
		t.Fatal("retry saved source without generating")
	}
}
func TestSearchFiltersFlatSnippets(t *testing.T) {
	p, config := testPage(t)
	id := p.store.Data.Add("match", "A")
	p.store.Data.Add("hidden", "B")
	p.save(false)
	var canvas gfx.Canvas
	d, err := app.NewDriver(config, &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	click(t, d, "搜索标题、正文和标签")
	d.Type("match")
	for _, hit := range d.Snapshot().Hits {
		if hit.Label == "hidden" {
			t.Fatal("search did not filter")
		}
	}
	click(t, d, "启用片段 match")
	if !p.store.Data.Snippet(id).Enabled {
		t.Fatal("filtered snippet switch did not work")
	}
}

func TestLayoutAndScreenshots(t *testing.T) {
	p, config := testPageTheme(t, gfx.DarkTheme())
	config.Width = 1269
	config.Height = 870
	p.store.Data.Snippet(p.editor.selected).Tags = []string{"编码规范"}
	p.save(false)
	session, err := headless.Open(config, nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if problems := headless.CheckLayout(session.Snapshot()); len(problems) > 0 {
		for _, problem := range problems {
			t.Logf("layout: %+v", problem)
		}
		t.Fail()
	}
	if dir := os.Getenv("VAM_AGENTSMd_SHOTS"); dir != "" {
		os.MkdirAll(dir, 0700)
		if err := session.Screenshot(filepath.Join(dir, "agentsmd-source.png")); err != nil {
			t.Fatal(err)
		}
		p.editor.mode = "split"
		config.Invalidator.Invalidate()
		session.Driver().Pump()
		if err := session.Screenshot(filepath.Join(dir, "agentsmd-split.png")); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"source", "preview", "split"} {
		p.editor.mode = mode
		config.Invalidator.Invalidate()
		session.Driver().Pump()
		if err := session.Driver().Resize(720, 600); err != nil {
			t.Fatal(err)
		}
		for _, problem := range headless.CheckLayout(session.Snapshot()) {
			t.Errorf("narrow %s: %+v", mode, problem)
		}
	}
}
func BenchmarkWorkspacePaint(b *testing.B) {
	_, config := testPage(b)
	var canvas gfx.Canvas
	d, err := app.NewDriver(config, &canvas)
	if err != nil {
		b.Fatal(err)
	}
	defer d.Close()
	config.Invalidator.Invalidate()
	d.Pump()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		config.Invalidator.Invalidate()
		if err := d.Pump(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDragReordersSnippets(t *testing.T) {
	p, config := testPage(t)
	id := p.store.Data.Add("第二个片段", "second")
	p.store.Data.Enable(id, true)
	p.save(true)
	var canvas gfx.Canvas
	d, err := app.NewDriver(config, &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	bounds := func(label string) gfx.Rect {
		for _, hit := range d.Snapshot().Hits {
			if hit.Label == label {
				return hit.Bounds
			}
		}
		t.Fatalf("missing %s", label)
		return gfx.Rect{}
	}
	from, to := bounds("拖动排序 第二个片段"), bounds("中文回复")
	d.Press(from.X+from.Width/2, from.Y+from.Height/2, gfx.PointerButtonPrimary)
	d.Move(to.X+to.Width/2, to.Y+to.Height/2)
	if err := d.Release(to.X+to.Width/2, to.Y+to.Height/2, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if p.store.Data.Ordered()[0].ID != id {
		t.Fatal("drag did not reorder")
	}
	b, _ := os.ReadFile(p.store.Config.Target)
	if !strings.HasPrefix(string(b), "second\n") {
		t.Fatal("drag did not regenerate output")
	}
	restored, err := instructions.Open(p.store.Config)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Data.Ordered()[0].ID != id {
		t.Fatal("drag order was not persisted")
	}
	// Dropping the first item into the list's empty space moves it to the end.
	from, to = bounds("拖动排序 第二个片段"), bounds("片段列表")
	x, y := to.X+to.Width/2, to.Y+to.Height-8
	if err := d.Press(from.X+from.Width/2, from.Y+from.Height/2, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := d.Move(x, y); err != nil {
		t.Fatal(err)
	}
	if err := d.Release(x, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if p.store.Data.Ordered()[1].ID != id {
		t.Fatal("drag to end failed")
	}
	b, _ = os.ReadFile(p.store.Config.Target)
	if !strings.HasSuffix(string(b), "second\n") {
		t.Fatal("drag to end did not regenerate")
	}

}

func TestExternalModificationResolutionInPage(t *testing.T) {
	p, config := testPage(t)
	var canvas gfx.Canvas
	d, err := app.NewDriver(config, &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := os.WriteFile(p.store.Config.Target, []byte("external instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	p.save(true)
	config.Invalidator.Invalidate()
	d.Pump()
	click(t, d, "处理外部修改")
	for _, problem := range headless.CheckLayout(d.Snapshot()) {
		t.Errorf("resolve layout: %+v", problem)
	}
	click(t, d, "导入为关闭片段后重新生成")
	if p.store.Data.Paused || len(p.store.Data.Snippets) != 2 || p.store.Data.Snippets[1].Enabled {
		t.Fatal("resolution failed")
	}
}

func TestTagsPopoverFiltersTogglesAndAdds(t *testing.T) {
	p, config := testPage(t)
	selected := p.editor.selected
	p.store.Data.Snippet(selected).Tags = []string{"333"}
	other := p.store.Data.Add("标签来源", "")
	p.store.Data.Snippet(other).Tags = []string{"1", "2"}
	p.save(false)
	session, err := headless.Open(config, nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := session.ClickLabel("管理标签"); err != nil {
		t.Fatal(err)
	}
	if err := session.Driver().Advance(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, problem := range headless.CheckLayout(session.Snapshot()) {
		t.Errorf("tag popover: %+v", problem)
	}
	if dir := os.Getenv("VAM_AGENTSMd_SHOTS"); dir != "" {
		if err := session.Screenshot(filepath.Join(dir, "tags-popover.png")); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.Type("1"); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.store.Data.Snippet(selected).Tags, "1") || !p.tagsOpen {
		t.Fatal("tag choice should toggle immediately and leave popover open")
	}
	if err := session.ClickLabel("搜索或添加"); err != nil {
		t.Fatal(err)
	}
	session.Driver().Shortcut('a')
	if err := session.Type("new, second"); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("新增"); err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"new", "second"} {
		if !slices.Contains(p.store.Data.Snippet(selected).Tags, tag) {
			t.Fatalf("new tag missing: %s", tag)
		}
	}
	if p.tagQuery.Text() != "" || !p.tagsOpen {
		t.Fatal("adding should clear query without closing popover")
	}
	if err := session.Type("enter-tag"); err != nil {
		t.Fatal(err)
	}
	if err := session.Driver().Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.store.Data.Snippet(selected).Tags, "enter-tag") {
		t.Fatal("Enter did not add tag")
	}

	if err := session.ClickLabel("✓ 1"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p.store.Data.Snippet(selected).Tags, "1") {
		t.Fatal("tag did not deselect")
	}
	if err := session.Driver().Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if p.tagsOpen {
		t.Fatal("Escape did not close popover")
	}
	restored, err := instructions.Open(p.store.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(restored.Data.Snippet(selected).Tags, "new") {
		t.Fatal("tag edits not persisted")
	}
}

func TestDetailScrollDirection(t *testing.T) {
	for _, mode := range []string{"source", "preview", "split"} {
		panes := []string{mode}
		if mode == "split" {
			panes = []string{"source", "preview"}
		}
		for _, pane := range panes {
			t.Run(mode+"/"+pane, func(t *testing.T) {
				p, config := testPage(t)
				id := p.store.Data.Add("长文档", strings.Repeat("一段用于滚动的正文。\n\n", 100))
				p.selectSnippet(id)
				p.editor.mode = mode
				var canvas gfx.Canvas
				driver, err := app.NewDriver(config, &canvas)
				if err != nil {
					t.Fatal(err)
				}
				defer driver.Close()
				v := p.editor
				v.code.SetScrollY(0)
				v.previewScroll = 0
				config.Invalidator.Invalidate()
				if err := driver.Pump(); err != nil {
					t.Fatal(err)
				}
				area := v.source
				offset := func() float32 { return v.code.ScrollY() }
				if pane == "preview" {
					area = v.preview
					offset = func() float32 { return v.previewScroll }
				}
				event := gfx.ScrollEvent{X: area.X + area.Width/2, Y: area.Y + area.Height/2, DeltaY: 120, Precise: true}
				if err := driver.Scroll(event); err != nil {
					t.Fatal(err)
				}
				if offset() <= 0 {
					t.Fatalf("scroll down left offset at %v; want > 0", offset())
				}
				if mode == "split" && (v.code.ScrollY() <= 0 || v.previewScroll <= 0) {
					t.Fatal("split panes did not scroll together")
				}
				event.DeltaY = -120
				if err := driver.Scroll(event); err != nil {
					t.Fatal(err)
				}
				if offset() > 0.01 {
					t.Fatalf("scroll up left offset at %v; want 0", offset())
				}
			})
		}
	}
}

func TestResolutionCommitsOnlyOnceWhenOutputIsReadOnly(t *testing.T) {
	p, _ := testPage(t)
	target := p.store.Config.Target
	if err := os.WriteFile(target, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	if !p.save(true) || !p.store.Data.Paused {
		t.Fatal("missing external conflict")
	}
	p.resolveDialog()
	dir := filepath.Dir(target)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("test account can write to read-only directories")
	}
	before := len(p.store.Data.Snippets)
	changes := 0
	p.opts.OnChange = func() { changes++ }
	p.resolve(true)
	if len(p.store.Data.Snippets) != before+1 || p.store.Data.Paused || p.errorText == "" {
		t.Fatalf("missing saved import or generation error: %s", p.errorText)
	}
	if p.modal.Open || changes != 1 {
		t.Errorf("saved resolution still offered for import, open=%v, notifications=%d", p.modal.Open, changes)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "external" {
		t.Fatal("overwrote external file", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Simulate another delivery of the original action after the import was saved.
	reopened, err := instructions.Open(p.store.Config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Resolve(p.observed, true); err != nil {
		t.Fatal(err)
	}
	if len(reopened.Data.Snippets) != before+1 {
		t.Error("retry imported the same observed body twice")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != reopened.Data.Merge() {
		t.Fatalf("output never caught up: %s, %v", b, err)
	}
}

func TestDraftInputEventsCannotReachAnotherBinding(t *testing.T) {
	p, _ := testPage(t)
	v := p.editor
	first := v.selected
	other := p.store.Data.Add("other", "second")
	d := p.buffer(first)
	want := d.body.String()
	old := p.TextInput(app.TextInputContext{ID: v.ids.body}).OnEvent
	p.selectSnippet(other)
	late := app.TextEvent{Kind: app.TextInsert, Text: "late"}
	old(late)
	if d.body.String() != want || p.buffer(other).body.String() != "second" {
		t.Error("stale input edited a different selection")
	}
	p.selectSnippet(first)
	p.TextInput(app.TextInputContext{ID: v.ids.body})
	old(late)
	if d.body.String() != want {
		t.Error("an obsolete binding was revived by revisiting its snippet")
	}
}

func BenchmarkFocusedEditorPaint(b *testing.B) {
	for _, label := range []string{"片段名称", "Markdown 源码"} {
		b.Run(label, func(b *testing.B) {
			_, config := testPage(b)
			d, err := app.NewDriver(config, new(gfx.Canvas))
			if err != nil {
				b.Fatal(err)
			}
			defer d.Close()
			click(b, d, label)
			config.Invalidator.Invalidate()
			if err := d.Pump(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				config.Invalidator.Invalidate()
				if err := d.Pump(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestDraftProvidersReuseTheBindingWithoutMixingOverlays(t *testing.T) {
	p, _ := testPage(t)
	body := app.TextInputContext{ID: p.editor.ids.body}
	title := app.TextInputContext{ID: p.editor.ids.title}
	b, n := p.TextInput(body), p.TextInput(title)
	if !b.HideNativeOverlays || n.HideNativeOverlays || n.State.Value == b.State.Value {
		t.Fatal("the two editors shared their presentation")
	}
	if got := testing.AllocsPerRun(100, func() {
		if p.TextInput(body) != b || p.TextInput(title) != n {
			t.Fatal("replaced an active binding")
		}
	}); got != 0 {
		t.Errorf("provider allocs per pair = %.1f", got)
	}
}

func TestFormattingToolbarAppliesToTheSelectedRunes(t *testing.T) {
	for _, tc := range []struct{ action, expected string }{
		{"标题", "# 回答"}, {"加粗", "**回答**"}, {"斜体", "*回答*"},
		{"行内代码", "`回答`"}, {"代码块", "```\n回答\n```"},
		{"无序列表", "- 回答"}, {"有序列表", "1. 回答"}, {"任务项", "- [ ] 回答"},
		{"引用", "> 回答"}, {"链接", "[回答](https://)"},
		{"表格", "\n| 列1 | 列2 |\n| --- | --- |\n| 回答 |  |\n"},
		{"分隔线", "\n\n---\n\n回答"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			p, cfg := testPage(t)
			driver, err := app.NewDriver(cfg, new(gfx.Canvas))
			if err != nil {
				t.Fatal(err)
			}
			defer driver.Close()
			body := p.editor.binding.body
			expected := strings.Replace(body.String(), "回答", tc.expected, 1)
			body.SetSelection(text.Range{Start: 4, End: 2})
			click(t, driver, tc.action)
			if got := body.String(); got != expected {
				t.Fatalf("formatted body %q, want %q", got, expected)
			}
		})
	}
}

func TestWorkspaceModesKeepStableSelectionAndStoredNames(t *testing.T) {
	p, cfg := testPage(t)
	driver, err := app.NewDriver(cfg, new(gfx.Canvas))
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	seen := map[gfx.ID]string{}
	labels := map[string]string{"源码": "source", "分栏": "split", "预览": "preview"}
	for _, label := range []string{"分栏", "预览", "源码"} {
		click(t, driver, label)
		if p.editor.mode != labels[label] || p.store.LoadView().Mode != labels[label] {
			t.Errorf("%s: selected %s, persisted %s", label, p.editor.mode, p.store.LoadView().Mode)
		}
		count := 0
		for _, hit := range driver.Snapshot().Hits {
			if _, ok := labels[hit.Label]; !ok {
				continue
			}
			count++
			if hit.ID.IsZero() || hit.Selected != (hit.Label == label) || hit.Hint != hit.Label {
				t.Errorf("invalid mode hit: %+v", hit)
			}
			if prior := seen[hit.ID]; prior != "" && prior != hit.Label {
				t.Errorf("%s and %s share an ID", prior, hit.Label)
			}
			seen[hit.ID] = hit.Label
		}
		if count != 3 || len(seen) != 3 {
			t.Fatalf("unstable mode controls: %d hits, %v", count, seen)
		}
	}
}

func TestEditorViewRestoredBeforeFirstLayout(t *testing.T) {
	for _, tc := range []struct {
		input        string
		hidden       bool
		mode         string
		width, split float32
	}{
		{`{"hidden":true,"mode":"split","width":264,"editor_split":320,"selected":"lost"}`, true, "split", 264, 320},
		{`{"mode":"preview","width":182}`, false, "preview", 182, 0},
		{`{"mode":"unknown","width":120}`, false, "source", 244, 0},
		{`{"mode":"split","width":`, false, "source", 244, 0},
	} {
		t.Run(tc.input, func(t *testing.T) {
			root := t.TempDir()
			cfg := instructions.Config{Root: filepath.Join(root, "library"), Target: filepath.Join(root, "AGENTS.md")}
			if err := os.Mkdir(cfg.Root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cfg.Root, "view.json"), []byte(tc.input), 0600); err != nil {
				t.Fatal(err)
			}
			tree := new(gfx.Tree)
			p := New(tree, tree.Feature("page"), Options{Storage: cfg})
			if _, err := os.Stat(filepath.Join(cfg.Root, "library.json")); !os.IsNotExist(err) {
				t.Fatal("constructed page claimed the output")
			}
			p.Enter()
			if p.store == nil {
				t.Fatal("editor was not opened on enter")
			}
			if (p.Pane() == nil) != tc.hidden || p.split.Pos != tc.width || p.editor.mode != tc.mode || p.editor.split.Pos != tc.split || p.editor.selected != "" {
				t.Fatalf("restored hidden=%v width=%v mode=%q split=%v selection=%q", p.Pane() == nil, p.split.Pos, p.editor.mode, p.editor.split.Pos, p.editor.selected)
			}
			p.toggleLibrary()
			p.Enter()
			if (p.Pane() == nil) == tc.hidden {
				t.Error("editor reset its active view on re-entry")
			}
			saved := p.store.LoadView()
			if saved.Hidden == tc.hidden || saved.Width != tc.width || saved.EditorSplit != tc.split || saved.Mode != tc.mode {
				t.Errorf("persisted %+v", saved)
			}
		})
	}
}
