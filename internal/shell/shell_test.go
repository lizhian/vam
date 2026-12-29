package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/kit"
	"github.com/lizhian/vam/internal/library"
	"github.com/lizhian/vam/internal/pages"
	"github.com/lizhian/vam/internal/projects"
	"github.com/lizhian/vam/internal/settings"
	"github.com/lizhian/vam/internal/storage"
)

func isolatedWindow(t testing.TB, store domain.Store, root string) (*Shell, string) {
	t.Helper()
	config := projects.Config{
		Home:   root,
		Root:   filepath.Join(root, "projects"),
		Skills: filepath.Join(root, "skills"),
		Instructions: instructions.Config{
			Root: filepath.Join(root, "agentsmd"), Target: filepath.Join(root, "AGENTS.md"),
		},
	}
	settingsPath := filepath.Join(root, settings.FileName)
	return New(store, config, settings.NewStore(settingsPath)), settingsPath
}

// newWindow builds the window over the placeholder store, driven without a
// window: the driver runs the real painter and input router.
func newWindow(t *testing.T) (*Shell, *app.Driver) {
	t.Helper()
	return newWindowWith(t, domain.NewMemory())
}

// newWindowWith builds the window over a store of the test's own.
func newWindowWith(t *testing.T, store domain.Store) (*Shell, *app.Driver) {
	t.Helper()
	window, _ := isolatedWindow(t, store, t.TempDir())
	var canvas gfx.Canvas
	driver, err := app.NewDriver(window.Config(), &canvas)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return window, driver
}

// emptyStore is a store with nothing installed, which is what a first run sees.
type emptyStore struct{ *domain.Memory }

// Catalog reports an empty library.
func (emptyStore) Catalog() domain.Catalog { return domain.Catalog{} }

// stubInstaller fetches a repository the way the skills CLI would, without a
// network: two skills, one of which declares itself and is long enough to need
// scrolling.
type stubInstaller struct{}

// stubDeclared is the body of the skill that declares a name and a description.
func stubDeclared() string {
	var body strings.Builder
	body.WriteString("---\nname: Test Skill\ndescription: A skill the tests install.\n---\n\n# Test Skill\n\nSee [DEEPENING.md](DEEPENING.md).\n\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&body, "Paragraph %d of the body.\n\n", i)
	}
	body.WriteString("## The last heading\n")
	return body.String()
}

func (stubInstaller) Prepare(ctx context.Context, repo, dir string) ([]domain.PreparedSkill, error) {
	written := []struct {
		name  string
		files map[string]string
	}{
		{"alpha", map[string]string{
			"SKILL.md":     stubDeclared(),
			"DEEPENING.md": "# Deeper\n\nA file the skill links to.\n",
		}},
		{"long", map[string]string{
			"SKILL.md": "---\nname: Long\ndescription: " + strings.Repeat("A description long enough to want more room than the window has. ", 8) + "\n---\n\n# Long\n",
		}},
		{"tdd", map[string]string{
			"SKILL.md": "# tdd\n\nThe plain body.\n",
		}},
	}
	prepared := make([]domain.PreparedSkill, 0, len(written))
	for _, skill := range written {
		root := filepath.Join(dir, ".agents", "skills", skill.name)
		for name, body := range skill.files {
			if err := os.MkdirAll(root, 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				return nil, err
			}
		}
		prepared = append(prepared, domain.PreparedSkill{Name: skill.name, Path: root})
	}
	return prepared, nil
}

// newLibraryWindow builds the window over a real library in a throwaway folder,
// so a test drives the same install path the application does. It returns the
// library's root, for tests that reach into the files.
func newLibraryWindow(t *testing.T) (*Shell, *app.Driver, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := library.New(library.Config{
		Root:       filepath.Join(dir, "skills"),
		EnabledDir: filepath.Join(dir, "enabled"),
		Tmp:        filepath.Join(dir, ".tmp"),
		DBPath:     filepath.Join(dir, "sqlite.db"),
		Installer:  stubInstaller{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	window, driver := newWindowWith(t, store)
	return window, driver, filepath.Join(dir, "skills")
}

// settle pumps the driver until the window has applied what a background
// install published, the way a window's next loop turn would.
func settle(t *testing.T, driver *app.Driver, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		if done() {
			return
		}
		select {
		case <-driver.Wakes():
		case <-time.After(time.Millisecond):
		}
	}
	t.Fatal("the install did not finish")
}

// drag moves the pointer from one x to another along the splitter row.
func drag(t *testing.T, driver *app.Driver, from, to float32) {
	t.Helper()
	if err := driver.Press(from, 300, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(to, 300); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(to, 300, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
}

// clickLabel presses the centre of the first hit region with that accessible
// label, which keeps these tests out of the pages' private identities.
func clickLabel(t *testing.T, driver *app.Driver, label string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == label {
			centre := hit.Bounds
			if err := driver.Click(centre.X+centre.Width/2, centre.Y+centre.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no hit region labelled %q", label)
}

// hitByLabel returns the first hit region with that accessible label.
func hitByLabel(t *testing.T, driver *app.Driver, label string) gfx.Hit {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == label {
			return hit
		}
	}
	t.Fatalf("no hit region labelled %q", label)
	return gfx.Hit{}
}

// hitBounds is the rectangle of the first hit region with that label.
func hitBounds(t *testing.T, driver *app.Driver, label string) gfx.Rect {
	t.Helper()
	return hitByLabel(t, driver, label).Bounds
}

// switchPrimitives locates the painted track and thumb primitives inside a small switch's hit region.
func switchPrimitives(t *testing.T, driver *app.Driver, label string) (track, thumb app.Primitive) {
	t.Helper()
	hit := hitByLabel(t, driver, label)
	trackW, trackH := components.SwitchExtent(gfx.LightTheme(), true)
	const thumbSize = float32(12)
	contains := func(outer, inner gfx.Rect) bool {
		return inner.X >= outer.X && inner.Y >= outer.Y &&
			inner.X+inner.Width <= outer.X+outer.Width &&
			inner.Y+inner.Height <= outer.Y+outer.Height
	}
	var hasTrack, hasThumb bool
	for _, p := range driver.Snapshot().Primitives {
		if p.Kind != app.RectanglePrimitive || !contains(hit.Bounds, p.Bounds) {
			continue
		}
		if p.Bounds.Width == trackW && p.Bounds.Height == trackH {
			track, hasTrack = p, true
		} else if p.Bounds.Width == thumbSize && p.Bounds.Height == thumbSize {
			thumb, hasThumb = p, true
		}
	}
	if !hasTrack || !hasThumb {
		t.Fatalf("missing switch primitives for %q (track=%v thumb=%v)", label, hasTrack, hasThumb)
	}
	return track, thumb
}

// horizontalBar is the divider that splits a column in two: the one labelled
// "Resize panes" that is a strip rather than a full-height line.
func horizontalBar(t *testing.T, driver *app.Driver) gfx.Rect {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "Resize panes" && hit.Bounds.Height < 20 {
			return hit.Bounds
		}
	}
	t.Fatal("no horizontal divider is drawn")
	return gfx.Rect{}
}

// drawn reports whether the frame draws that text.
func drawn(t *testing.T, driver *app.Driver, value string) bool {
	t.Helper()
	for _, label := range driver.Snapshot().Labels {
		if label.Value == value {
			return true
		}
	}
	return false
}

func labelBounds(t *testing.T, driver *app.Driver, value string) gfx.Rect {
	t.Helper()
	for _, label := range driver.Snapshot().Labels {
		if label.Value == value {
			return label.Bounds
		}
	}
	t.Fatalf("no text labelled %q", value)
	return gfx.Rect{}
}

// TestSplitterDrag drives the divider the way a pointer would: dragging moves the
// first pane, and the pane stops at the width its labels need.
func TestSplitterDrag(t *testing.T) {
	window, driver := newWindow(t)

	start := window.split.Pos
	drag(t, driver, start+4, start+104)
	if want := start + 100; window.split.Pos != want {
		t.Fatalf("splitter pos after drag = %v, want %v", window.split.Pos, want)
	}

	drag(t, driver, window.split.Pos+4, 0)
	if want := window.natural; window.split.Pos != want {
		t.Fatalf("splitter pos after dragging past the minimum = %v, want %v", window.split.Pos, want)
	}
}

// TestPageSplitterDrag drives the Skills page's own divider, which sits after the
// navigation column and the page column.
func TestPageSplitterDrag(t *testing.T) {
	window, driver := newWindow(t)
	pane := window.page().Pane()
	if pane == nil {
		t.Fatal("the first page has no column")
	}

	start := pane.Split.Pos
	from := window.split.Pos + kit.SplitterWidth + start + 4
	drag(t, driver, from, from+60)
	if want := start + 60; pane.Split.Pos != want {
		t.Fatalf("page splitter pos after drag = %v, want %v", pane.Split.Pos, want)
	}
}

// TestSearchFilters types into the search box and checks that the tree narrows to
// the matching skill.
func TestSearchFilters(t *testing.T) {
	_, driver := newWindow(t)

	clickLabel(t, driver, "搜索 Skills")
	if err := driver.Type("tdd"); err != nil {
		t.Fatal(err)
	}
	if !drawn(t, driver, "tdd") {
		t.Fatal("tdd is not drawn after searching for it")
	}
	for _, gone := range []string{"code-review", "research", "diagnosing-bugs"} {
		if drawn(t, driver, gone) {
			t.Fatalf("%q is still drawn after searching for tdd", gone)
		}
	}
}

// TestBranchCollapse clicks a branch and checks that its leaves stop being drawn,
// then clicks it again to bring them back.
func TestBranchCollapse(t *testing.T) {
	_, driver := newWindow(t)

	branch := "开发"
	if !drawn(t, driver, "tdd") {
		t.Fatal("tdd is not drawn before the branch is folded")
	}
	clickLabel(t, driver, branch)
	if drawn(t, driver, "tdd") {
		t.Fatal("tdd is still drawn after the branch is folded")
	}
	clickLabel(t, driver, branch)
	if !drawn(t, driver, "tdd") {
		t.Fatal("tdd is not drawn after the branch opens again")
	}
}

// TestThemeToggle clicks the sidebar's theme button: the appearance switches and
// the frame is painted in the other theme. The application starts light.
func TestThemeToggle(t *testing.T) {
	window, driver := newWindow(t)

	if window.theme.Dark() {
		t.Fatal("the application did not start in the light theme")
	}
	clickLabel(t, driver, window.nav.Theme.Label())
	if !window.theme.Dark() {
		t.Fatal("the click did not switch to the dark theme")
	}
	if got, want := driver.Snapshot().Primitives[0].Color, gfx.DarkTheme().Background; got != want {
		t.Fatalf("background after the click = %v, want %v", got, want)
	}
	clickLabel(t, driver, window.nav.Theme.Label())
	if window.theme.Dark() {
		t.Fatal("the second click did not return to the light theme")
	}
	if got, want := driver.Snapshot().Primitives[0].Color, gfx.LightTheme().Background; got != want {
		t.Fatalf("background after the second click = %v, want %v", got, want)
	}
}

// TestInstallDialog clicks the toolbar's install button: the dialog opens with its
// source field, cancel closes it, and so does a press on the scrim.
func TestInstallDialog(t *testing.T) {
	_, driver := newWindow(t)

	clickLabel(t, driver, "安装")
	for _, want := range []string{"安装 Skill 来源", "owner/repo 或 https://archify.si", "开始安装", "取消"} {
		if !drawn(t, driver, want) {
			t.Fatalf("%q is not drawn in the dialog", want)
		}
	}
	clickLabel(t, driver, "取消")
	if drawn(t, driver, "安装 Skill 来源") {
		t.Fatal("the dialog is still drawn after cancel")
	}

	// A press on the scrim, far from the surface, dismisses it too.
	clickLabel(t, driver, "安装")
	if !drawn(t, driver, "安装 Skill 来源") {
		t.Fatal("the dialog did not reopen")
	}
	if err := driver.Click(40, 40); err != nil {
		t.Fatal(err)
	}
	if drawn(t, driver, "安装 Skill 来源") {
		t.Fatal("a press on the scrim did not close the dialog")
	}
}

// TestInstallFromTheDialog types a repository and installs it: the install runs
// off the window thread, the dialog closes when its result is applied, and the
// source and its skill are in the tree.
func TestInstallFromTheDialog(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)

	clickLabel(t, driver, "安装")
	clickLabel(t, driver, "技能来源")
	if err := driver.Type("anthropics/skills"); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "开始安装")
	settle(t, driver, func() bool { return !drawn(t, driver, "安装 Skill 来源") })

	for _, want := range []string{"anthropics/skills", "tdd"} {
		if !drawn(t, driver, want) {
			t.Fatalf("%q is not in the tree after the install", want)
		}
	}
}

// TestInstallReportsAConflict installs the same repository twice: the second
// attempt keeps the dialog open and says why.
func TestInstallReportsAConflict(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)

	for attempt := 0; attempt < 2; attempt++ {
		clickLabel(t, driver, "安装")
		clickLabel(t, driver, "技能来源")
		if err := driver.Type("a/b"); err != nil {
			t.Fatal(err)
		}
		clickLabel(t, driver, "开始安装")
		if attempt == 0 {
			settle(t, driver, func() bool { return !drawn(t, driver, "安装 Skill 来源") })
			continue
		}
		settle(t, driver, func() bool { return drawn(t, driver, "这个来源已经装过了") })
		if !drawn(t, driver, "安装 Skill 来源") {
			t.Fatal("the dialog closed on a failed install")
		}
	}
}

// TestEmptyLibrarySaysSo checks that a first run says the library is empty,
// rather than reporting a search that matched nothing.
func TestEmptyLibrarySaysSo(t *testing.T) {
	_, driver := newWindowWith(t, emptyStore{domain.NewMemory()})
	if !drawn(t, driver, "还没有安装任何技能来源") {
		t.Fatal("an empty library does not say so")
	}
}

// TestPaneButtonsSitAboveTheSearchBox checks the column's header: the three
// buttons share one row over the search box, and they stay inside the column at
// the width the splitter allows, since it can be dragged that narrow.
func TestPaneButtonsSitAboveTheSearchBox(t *testing.T) {
	window, driver := newWindow(t)
	pane := window.page().Pane()
	pane.Split.Pos = pages.MinPaneWidth
	if err := driver.Resize(1100, 720); err != nil {
		t.Fatal(err)
	}

	search := hitBounds(t, driver, "搜索 Skills")
	right := window.split.Pos + kit.SplitterWidth + pane.Split.Pos
	for _, label := range []string{"安装", "更新", "本地文件夹", "全部收起"} {
		hit := hitBounds(t, driver, label)
		if hit.Y+hit.Height > search.Y {
			t.Fatalf("%q is not above the search box", label)
		}
		if hit.X+hit.Width > right {
			t.Fatalf("%q ends at %v, past the column's edge at %v", label, hit.X+hit.Width, right)
		}
	}
}

// installStub drives the dialog to install the stub repository, and waits for
// the window to apply the result.
func installStub(t *testing.T, driver *app.Driver) {
	t.Helper()
	clickLabel(t, driver, "安装")
	clickLabel(t, driver, "技能来源")
	if err := driver.Type("owner/repo"); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "开始安装")
	settle(t, driver, func() bool { return !drawn(t, driver, "安装 Skill 来源") })
}

// TestSkillDetailShowsTheDocument checks the detail column: what the document
// declares about itself, and its body.
func TestSkillDetailShowsTheDocument(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	for _, want := range []string{"Test Skill", "A skill the tests install.", "Paragraph 0 of the body."} {
		if !drawn(t, driver, want) {
			t.Fatalf("%q is not drawn in the detail column", want)
		}
	}
}

// TestSkillDetailWithoutADeclaration checks that a document that declares
// nothing falls back to its directory name, and shows no subtitle.
func TestSkillDetailWithoutADeclaration(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	clickLabel(t, driver, "tdd")
	if drawn(t, driver, "A skill the tests install.") {
		t.Fatal("another skill's description is still drawn")
	}
	if drawn(t, driver, "SKILL") {
		t.Fatal("a document that declares no name fell back to its file name")
	}
	if !drawn(t, driver, "The plain body.") {
		t.Fatal("the chosen skill's body is not drawn")
	}
}

// TestSkillDetailScrolls checks that a body taller than the column moves with
// the wheel.
func TestSkillDetailScrolls(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	if drawn(t, driver, "The last heading") {
		t.Fatal("the end of the body is on screen before scrolling")
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: 800, Y: 400, DeltaY: 4000}); err != nil {
		t.Fatal(err)
	}
	if !drawn(t, driver, "The last heading") {
		t.Fatal("the wheel did not move the body")
	}
}

// TestSkillDetailReportsAReadFailure checks that a document that disappeared is
// reported where the body would have been.
func TestSkillDetailReportsAReadFailure(t *testing.T) {
	_, driver, root := newLibraryWindow(t)
	installStub(t, driver)

	if err := os.Remove(filepath.Join(root, "owner@repo", "alpha", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "tdd")
	clickLabel(t, driver, "alpha")
	if !drawn(t, driver, "读取技能文档失败") {
		t.Fatal("a document that cannot be read is not reported")
	}
}

// TestALongDescriptionKeepsTheColumns checks that a skill whose description is
// wider than the window cannot squeeze the navigation or the page's column: a
// flex column's preferred width is the sum of its children's, so the columns
// that must keep their width have to be filled rather than grown.
func TestALongDescriptionKeepsTheColumns(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	clickLabel(t, driver, "long")
	if nav := hitBounds(t, driver, "Skills"); nav.Width < 80 {
		t.Fatalf("the navigation is %v wide, so a long description squeezed it", nav.Width)
	}
	if search := hitBounds(t, driver, "搜索 Skills"); search.Width < 150 {
		t.Fatalf("the page's column is %v wide, so a long description squeezed it", search.Width)
	}
}

// TestSkillDetailOpensALinkedDocument checks that a link to another file of the
// skill opens it under the skill's own document, and that closing puts the
// document back.
func TestSkillDetailOpensALinkedDocument(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	if drawn(t, driver, "A file the skill links to.") {
		t.Fatal("the linked document is on screen before it was opened")
	}
	clickLabel(t, driver, "DEEPENING.md")
	if !drawn(t, driver, "A file the skill links to.") {
		t.Fatal("the linked document did not open")
	}
	clickLabel(t, driver, "关闭")
	if drawn(t, driver, "A file the skill links to.") {
		t.Fatal("the preview is still drawn after closing it")
	}
	if !drawn(t, driver, "Paragraph 0 of the body.") {
		t.Fatal("the skill's own document is not back")
	}
}

// TestPreviewSplitterDrag drags the divider between the skill's own document and
// the preview, and checks the preview follows it.
func TestPreviewSplitterDrag(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)
	clickLabel(t, driver, "DEEPENING.md")

	header := hitBounds(t, driver, "关闭")
	bar := horizontalBar(t, driver)
	x, y := bar.X+bar.Width/2, bar.Y+bar.Height/2
	if err := driver.Press(x, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(x, y-60); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(x, y-60, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}

	if after := hitBounds(t, driver, "关闭").Y; after >= header.Y {
		t.Fatalf("the preview did not follow the divider: %v then %v", header.Y, after)
	}
}

// slowInstaller waits for the context instead of answering, so a test can watch
// an update that is still running.
type slowInstaller struct{}

func (slowInstaller) Prepare(ctx context.Context, repo, dir string) ([]domain.PreparedSkill, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// newSeededWindow builds the window over a library that already holds one source,
// written by hand, so a test needs no install to get something to update.
func newSeededWindow(t *testing.T, installer domain.Installer) (*Shell, *app.Driver) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "skills")
	skill := filepath.Join(root, "owner@repo", "alpha")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("# alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := library.New(library.Config{
		Root:      root,
		Tmp:       filepath.Join(dir, ".tmp"),
		DBPath:    filepath.Join(dir, "sqlite.db"),
		Installer: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return newWindowWith(t, store)
}

func TestSkillCountIncludesFilteredAndExpiredSkills(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	labelBounds(t, driver, "0/0")
	installStub(t, driver)
	labelBounds(t, driver, "0/3")
	clickLabel(t, driver, "启用技能 owner/repo/alpha")
	labelBounds(t, driver, "1/3")
	clickLabel(t, driver, "搜索 Skills")
	if err := driver.Type("alpha"); err != nil {
		t.Fatal(err)
	}
	labelBounds(t, driver, "1/3")
	clickLabel(t, driver, "过期")
	labelBounds(t, driver, "0/3")
}

// TestUpdateReportsItsResult verifies the footer disappears on its own.
func TestUpdateReportsItsResult(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	clickLabel(t, driver, "更新")
	const message = "1 个来源已更新"
	settle(t, driver, func() bool { return drawn(t, driver, message) })
	if labelBounds(t, driver, message).Y <= hitBounds(t, driver, "启用技能 owner/repo/tdd").Y {
		t.Fatal("the result is not below the skill rows")
	}
	labelBounds(t, driver, "0/3")
	if err := driver.Advance(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	labelBounds(t, driver, message)
	if err := driver.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	if drawn(t, driver, message) {
		t.Fatal("the result is still shown after three seconds")
	}
}

type failingInstaller struct{}

func (failingInstaller) Prepare(context.Context, string, string) ([]domain.PreparedSkill, error) {
	return nil, errors.New("offline")
}

func TestUpdateFailureCanBeDismissed(t *testing.T) {
	_, driver := newSeededWindow(t, failingInstaller{})
	clickLabel(t, driver, "更新")
	const closeLabel = "关闭提示"
	hasClose := func() bool {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == closeLabel {
				return true
			}
		}
		return false
	}
	settle(t, driver, hasClose)
	if err := driver.Advance(4 * time.Second); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, closeLabel)
	if hasClose() {
		t.Fatal("the failure remained after closing it")
	}
}

func TestSourceUpdateFloatsBesideTheSwitch(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)
	const source = "owner/repo"
	const toggleLabel = "启用来源 " + source
	const updateLabel = "更新来源 " + source
	moveTo := func(bounds gfx.Rect) {
		t.Helper()
		if err := driver.Move(bounds.X+bounds.Width/2, bounds.Y+bounds.Height/2); err != nil {
			t.Fatal(err)
		}
	}
	withoutUpdate := func() {
		t.Helper()
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == updateLabel {
				t.Fatal("the update action is visible outside its source row")
			}
		}
	}

	name, toggle := labelBounds(t, driver, source), hitBounds(t, driver, toggleLabel)
	withoutUpdate()
	moveTo(name)
	update := hitBounds(t, driver, updateLabel)
	if update.X < name.X || update.X+update.Width > toggle.X {
		t.Fatalf("update hit %v is outside the name's trailing area before the switch %v", update, toggle)
	}
	if labelBounds(t, driver, source) != name || hitBounds(t, driver, toggleLabel) != toggle {
		t.Fatal("hover shifted the name or the source switch")
	}
	moveTo(toggle)
	hitBounds(t, driver, updateLabel)
	moveTo(hitBounds(t, driver, "搜索 Skills"))
	withoutUpdate()

	moveTo(name)
	moveTo(update)
	hitBounds(t, driver, updateLabel)
	clickLabel(t, driver, updateLabel)
	settle(t, driver, func() bool { return drawn(t, driver, "1 个来源已更新") })
	labelBounds(t, driver, "0/3")
	hitBounds(t, driver, "启用技能 owner/repo/tdd")
	clickLabel(t, driver, toggleLabel)
	labelBounds(t, driver, "3/3")
}

// TestUpdateCanBeCancelled checks that an update in flight offers to stop, and
// that stopping says so.
func TestUpdateCanBeCancelled(t *testing.T) {
	for _, action := range []string{"更新", "更新来源 owner/repo"} {
		t.Run(action, func(t *testing.T) {
			_, driver := newSeededWindow(t, slowInstaller{})
			if action != "更新" {
				name := labelBounds(t, driver, "owner/repo")
				if err := driver.Move(name.X+name.Width/2, name.Y+name.Height/2); err != nil {
					t.Fatal(err)
				}
			}
			clickLabel(t, driver, action)
			settle(t, driver, func() bool { return drawn(t, driver, "正在更新 1/1 · owner/repo") })
			if err := driver.Advance(4 * time.Second); err != nil {
				t.Fatal(err)
			}
			labelBounds(t, driver, "正在更新 1/1 · owner/repo")
			clickLabel(t, driver, "取消")
			settle(t, driver, func() bool { return drawn(t, driver, "已取消，0 个来源已更新") })
		})
	}
}

// TestTheHeaderScrollsWithTheBody checks that the skill's title and description
// are part of the document rather than standing still above it.
func TestTheHeaderScrollsWithTheBody(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	if !drawn(t, driver, "A skill the tests install.") {
		t.Fatal("the description is not drawn")
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: 800, Y: 400, DeltaY: 4000}); err != nil {
		t.Fatal(err)
	}
	if drawn(t, driver, "A skill the tests install.") {
		t.Fatal("the description is still on screen at the end of the document")
	}
}

// TestSelectingTextCopiesIt drags across the document and copies what it chose.
func TestSelectingTextCopiesIt(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	if err := driver.Press(400, 80, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(700, 220); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(700, 220, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}

	handled, err := driver.Shortcut('c')
	if err != nil {
		t.Fatal(err)
	}
	if !handled {
		t.Fatal("the copy shortcut was not handled")
	}
	if text := driver.Clipboard(); !strings.Contains(text, "Test Skill") {
		t.Fatalf("clipboard = %q, want the text the drag chose", text)
	}
}

// TestDraggingOverALinkDoesNotOpenIt checks that a drag is not a click: the link
// it crosses must not open the preview.
func TestDraggingOverALinkDoesNotOpenIt(t *testing.T) {
	_, driver, _ := newLibraryWindow(t)
	installStub(t, driver)

	link := hitBounds(t, driver, "DEEPENING.md")
	y := link.Y + link.Height/2
	if err := driver.Press(link.X+2, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(link.X+link.Width-2, y); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(link.X+link.Width-2, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if drawn(t, driver, "A file the skill links to.") {
		t.Fatal("a drag opened the link it crossed")
	}
}

// TestSkillSwitchesManageLinksWithoutSelectingOrFolding drives the independent
// row controls against the real library, including a partially enabled source.
func TestSkillSwitchesManageLinksWithoutSelectingOrFolding(t *testing.T) {
	window, driver, root := newLibraryWindow(t)
	installStub(t, driver)
	theme := gfx.LightTheme()
	title := window.page().(interface{ Title() string }).Title()
	enabledDir := filepath.Join(filepath.Dir(root), "enabled")
	link := func(skill string) string { return filepath.Join(enabledDir, "vam@owner@repo@"+skill) }
	tddSwitchID := hitByLabel(t, driver, "启用技能 owner/repo/tdd").ID
	clickLabel(t, driver, "启用技能 owner/repo/tdd")
	if err := driver.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	if gotID := hitByLabel(t, driver, "启用技能 owner/repo/tdd").ID; gotID != tddSwitchID {
		t.Fatalf("tdd switch ID changed across reorder: %v -> %v", tddSwitchID, gotID)
	}
	if _, err := os.Stat(filepath.Join(link("tdd"), "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if drawn(t, driver, "部分") {
		t.Fatal("partial source still shows text label")
	}
	partialHit := hitByLabel(t, driver, "启用来源 owner/repo")
	if !partialHit.Mixed || partialHit.Checked {
		t.Fatalf("partial source hit = %+v, want Mixed && !Checked", partialHit)
	}
	partialTrack, partialThumb := switchPrimitives(t, driver, "启用来源 owner/repo")
	if partialTrack.Color != theme.Primary {
		t.Fatalf("partial source track color = %+v, want Primary %+v", partialTrack.Color, theme.Primary)
	}
	if partialThumb.Bounds.X+partialThumb.Bounds.Width/2 <= partialTrack.Bounds.X+partialTrack.Bounds.Width/2 {
		t.Fatalf("partial source thumb = %+v, want on right half of track %+v", partialThumb.Bounds, partialTrack.Bounds)
	}
	skillTrack, _ := switchPrimitives(t, driver, "启用技能 owner/repo/tdd")
	if skillTrack.Color != theme.Success {
		t.Fatalf("enabled skill track color = %+v, want Success %+v", skillTrack.Color, theme.Success)
	}
	if window.page().(interface{ Title() string }).Title() != title {
		t.Fatal("switch selected a different skill")
	}
	hitBounds(t, driver, "启用技能 owner/repo/alpha")
	clickLabel(t, driver, "启用来源 owner/repo")
	if err := driver.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	for _, skill := range []string{"alpha", "long", "tdd"} {
		if _, err := os.Readlink(link(skill)); err != nil {
			t.Fatal(err)
		}
	}
	if drawn(t, driver, "部分") {
		t.Fatal("fully enabled source still shows partial state")
	}
	allHit := hitByLabel(t, driver, "启用来源 owner/repo")
	if !allHit.Checked || allHit.Mixed {
		t.Fatalf("fully enabled source hit = %+v, want Checked && !Mixed", allHit)
	}
	allTrack, _ := switchPrimitives(t, driver, "启用来源 owner/repo")
	if allTrack.Color != theme.Success {
		t.Fatalf("fully enabled source track color = %+v, want Success %+v", allTrack.Color, theme.Success)
	}
	hitBounds(t, driver, "启用技能 owner/repo/alpha")
	clickLabel(t, driver, "启用来源 owner/repo")
	if err := driver.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	for _, skill := range []string{"alpha", "long", "tdd"} {
		if _, err := os.Lstat(link(skill)); !os.IsNotExist(err) {
			t.Fatalf("link remains: %s, %v", skill, err)
		}
	}
	offHit := hitByLabel(t, driver, "启用来源 owner/repo")
	if offHit.Checked || offHit.Mixed {
		t.Fatalf("disabled source hit = %+v, want !Checked && !Mixed", offHit)
	}
	offTrack, offThumb := switchPrimitives(t, driver, "启用来源 owner/repo")
	if offTrack.Color != theme.Input {
		t.Fatalf("disabled source track color = %+v, want Input %+v", offTrack.Color, theme.Input)
	}
	if offThumb.Bounds.X+offThumb.Bounds.Width/2 >= offTrack.Bounds.X+offTrack.Bounds.Width/2 {
		t.Fatalf("disabled source thumb = %+v, want on left half of track %+v", offThumb.Bounds, offTrack.Bounds)
	}
	if window.page().(interface{ Title() string }).Title() != title {
		t.Fatal("source switch changed selection")
	}
}

// BenchmarkSkillsPaint measures a complete steady-state frame with the tree's
// switches and the selected document, without opening a native window.
func BenchmarkSkillsPaint(b *testing.B) {
	window, _ := isolatedWindow(b, domain.NewMemory(), b.TempDir())
	var canvas gfx.Canvas
	driver, err := app.NewDriver(window.Config(), &canvas)
	if err != nil {
		b.Fatal(err)
	}
	defer driver.Close()
	for i := 0; i < 5; i++ {
		window.invalidator.Invalidate()
		if err := driver.Pump(); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		window.invalidator.Invalidate()
		if err := driver.Pump(); err != nil {
			b.Fatal(err)
		}
	}
}

// overflowingSkills keeps the fixture independent of network and user files.
type overflowingSkills struct{ *domain.Memory }

func (overflowingSkills) Catalog() domain.Catalog {
	skills := make([]domain.Skill, 60)
	for i := range skills {
		skills[i].Name = fmt.Sprintf("skill-%02d", i)
	}
	return domain.Catalog{Sources: []domain.Source{{Name: "many", Skills: skills}}}
}

func TestSkillsListScrollsWithoutMovingSearch(t *testing.T) {
	window, driver := newWindowWith(t, overflowingSkills{domain.NewMemory()})
	search := hitBounds(t, driver, "搜索 Skills")
	first := hitBounds(t, driver, "skill-00")
	x := window.split.Pos + kit.SplitterWidth + 50
	if err := driver.Scroll(gfx.ScrollEvent{X: x, Y: first.Y + 10, DeltaY: 10000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	last := hitBounds(t, driver, "skill-59")
	if last.Y+last.Height > driver.Frame().Height || last.Y < search.Y+search.Height {
		t.Fatal("scrolling the skills list did not reveal its last skill")
	}
	if after := hitBounds(t, driver, "搜索 Skills"); after != search {
		t.Fatal("list scrolling moved the search field")
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: x, Y: first.Y + 10, DeltaY: -10000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	hitBounds(t, driver, "skill-00")
}

func TestSkillSwitchStaysRightAlignedWhenPaneWidens(t *testing.T) {
	window, driver := newWindow(t)
	before := hitBounds(t, driver, "启用技能 开发/tdd")
	pane := window.page().Pane()
	from := window.split.Pos + kit.SplitterWidth + pane.Split.Pos + 4
	drag(t, driver, from, from+180)
	after := hitBounds(t, driver, "启用技能 开发/tdd")
	if after.X-before.X != 180 {
		t.Fatalf("switch did not follow the pane right edge: %v to %v", before.X, after.X)
	}
}

func TestDetailToolbarExpirationDisablesListSwitch(t *testing.T) {
	window, driver, root := newLibraryWindow(t)
	installStub(t, driver)
	label := fmt.Sprintf("总字数 %d", domain.ParseDocument([]byte(stubDeclared()), "").CharacterCount)
	if !drawn(t, driver, label) {
		t.Fatal("missing full-file character count")
	}
	header := hitBounds(t, driver, "过期")
	_, trailing := window.view.View.Frame.Surface.TitlebarInsets()
	if header.X+header.Width > driver.Frame().Width-trailing {
		t.Fatal("expiration switch overlaps native window controls")
	}
	clickLabel(t, driver, "启用技能 owner/repo/alpha")
	clickLabel(t, driver, "过期")
	if err := driver.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
	expiryTrack, _ := switchPrimitives(t, driver, "过期")
	if expiryTrack.Color != gfx.LightTheme().Danger {
		t.Fatalf("expiry switch track color = %+v, want Danger %+v", expiryTrack.Color, gfx.LightTheme().Danger)
	}
	link := filepath.Join(filepath.Dir(root), "enabled", "vam@owner@repo@alpha")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("expired skill remains linked")
	}
	// A disabled row switch is still announced and visible, but cannot enable it.
	clickLabel(t, driver, "启用技能 owner/repo/alpha")
	clickLabel(t, driver, "启用来源 owner/repo")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("individual or source switch enabled expired skill")
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: 800, Y: 400, DeltaY: 4000}); err != nil {
		t.Fatal(err)
	}
	if after := hitBounds(t, driver, "过期"); after != header {
		t.Fatal("toolbar scrolled with document")
	}
	if !drawn(t, driver, label) || !drawn(t, driver, "Test Skill") {
		t.Fatal("toolbar lost name or count after scrolling")
	}
	clickLabel(t, driver, "过期")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("un-expiring automatically enabled skill")
	}
	clickLabel(t, driver, "启用技能 owner/repo/alpha")
	if _, err := os.Readlink(link); err != nil {
		t.Fatal("switch did not become usable:", err)
	}
}

func TestFolderButtonRevealsEnabledSkills(t *testing.T) {
	_, driver, root := newLibraryWindow(t)
	clickLabel(t, driver, "本地文件夹")
	settle(t, driver, func() bool {
		path, ok := driver.LastRevealedPath()
		return ok && path == filepath.Join(filepath.Dir(root), "enabled")
	})
}

func TestToolbarFoldsAndExpandsAllSources(t *testing.T) {
	_, driver := newWindow(t)
	hasHit := func(name string) bool {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == name {
				return true
			}
		}
		return false
	}
	clickLabel(t, driver, "全部收起")
	if hasHit("tdd") || hasHit("research") {
		t.Fatal("collapse all left skills visible")
	}
	clickLabel(t, driver, "全部展开")
	if !hasHit("tdd") || !hasHit("research") {
		t.Fatal("expand all did not reveal skills")
	}
	clickLabel(t, driver, "全部收起")
	clickLabel(t, driver, "搜索 Skills")
	if err := driver.Type("tdd"); err != nil {
		t.Fatal(err)
	}
	if !hasHit("全部收起") || !hasHit("tdd") {
		t.Fatal("first search frame shows an expanded tree with the wrong fold action")
	}
	clickLabel(t, driver, "全部收起")
	if hasHit("tdd") {
		t.Fatal("collapse all did not work during search")
	}
	clickLabel(t, driver, "全部展开")
	if !hasHit("tdd") || hasHit("research") {
		t.Fatal("expand all lost search filter")
	}
}

func TestFoldActionUsesOnlyVisibleSources(t *testing.T) {
	_, d := newWindow(t)
	clearAndType(t, d, "搜索 Skills", "tdd")
	clickLabel(t, d, "开发")
	if hitByLabel(t, d, "全部展开").Disabled {
		t.Fatal("matching source cannot be expanded")
	}
	clickLabel(t, d, "全部展开")
	hitByLabel(t, d, "tdd")
	clearAndType(t, d, "搜索 Skills", "no-such-source")
	if !hitByLabel(t, d, "全部展开").Disabled {
		t.Fatal("fold action enabled without matches")
	}
}

func TestDetailFolderRevealsInstalledSkill(t *testing.T) {
	_, driver, root := newLibraryWindow(t)
	installStub(t, driver)
	clickLabel(t, driver, "alpha")
	want, err := filepath.EvalSymlinks(filepath.Join(root, "owner@repo", "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "技能文件夹")
	settle(t, driver, func() bool {
		path, ok := driver.LastRevealedPath()
		return ok && path == want
	})
}

// URL sources use the same dialog and can be removed after explicit confirmation.
func TestURLInstallAndRemoveFromDialog(t *testing.T) {
	_, driver, root := newLibraryWindow(t)
	clickLabel(t, driver, "安装")
	clickLabel(t, driver, "技能来源")
	if err := driver.Type("https://archify.si"); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "开始安装")
	settle(t, driver, func() bool { return !drawn(t, driver, "安装 Skill 来源") })
	sourcePath := filepath.Join(root, domain.SafeName("https://archify.si"))
	if _, err := os.Stat(sourcePath); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "删除来源")
	clickLabel(t, driver, "取消")
	if _, err := os.Stat(sourcePath); err != nil {
		t.Fatal("cancel removed source", err)
	}
	clickLabel(t, driver, "删除来源")
	clickLabel(t, driver, "确认删除")
	if _, err := os.Stat(sourcePath); !os.IsNotExist(err) {
		t.Fatalf("source remains: %v", err)
	}
	if !drawn(t, driver, "还没有安装任何技能来源") {
		t.Fatal("tree did not reload after removal")
	}
}

func TestWindowTitleIsVam(t *testing.T) {
	window, _ := isolatedWindow(t, domain.NewMemory(), t.TempDir())
	if got := window.Config().Title; got != "vam" {
		t.Fatalf("Title = %q, want %q", got, "vam")
	}
}

func TestStartupErrorWindowDisplaysConflictAndDoesNotTouchStorage(t *testing.T) {
	home := t.TempDir()
	oldDir := filepath.Join(home, storage.LegacyDirName)
	newDir := filepath.Join(home, storage.DirName)
	if err := os.MkdirAll(filepath.Join(oldDir, "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(newDir, "skills"), 0o700); err != nil {
		t.Fatal(err)
	}

	migrationErr := storage.Migrate(home, projects.PathsForMigration)
	if migrationErr == nil {
		t.Fatal("expected migration conflict error")
	}

	window := NewStartupError(migrationErr)
	cfg := window.Config()
	if cfg.Title != "vam" {
		t.Fatalf("Title = %q, want %q", cfg.Title, "vam")
	}

	session, err := headless.Open(cfg, nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	for _, width := range []int{1100, 720} {
		if err := session.Resize(width, 720); err != nil {
			t.Fatal(err)
		}
		snap := session.Snapshot()
		for _, problem := range headless.CheckLayout(snap) {
			t.Errorf("width=%d: %+v", width, problem)
		}
		var text strings.Builder
		for _, label := range snap.Labels {
			text.WriteString(label.Value)
		}
		rendered := text.String()
		if !strings.Contains(rendered, "无法迁移数据目录") {
			t.Fatalf("width=%d: missing startup error heading in %q", width, rendered)
		}
		if !strings.Contains(rendered, oldDir) || !strings.Contains(rendered, newDir) {
			t.Fatalf("width=%d: missing conflict paths in %q", width, rendered)
		}
	}

	// Verify input routing and storage isolation on startup error window.
	var canvas gfx.Canvas
	driver, err := app.NewDriver(window.Config(), &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	if err := driver.Click(100, 100); err != nil {
		t.Fatal(err)
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: 100, Y: 100, DeltaY: 50}); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.Shortcut('c'); err != nil {
		t.Fatal(err)
	}
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if got := window.Config().TextInput(app.TextInputContext{}); got != nil {
		t.Fatalf("TextInput = %+v, want nil", got)
	}
	window.invalidator.Invalidate()
	if err := driver.Pump(); err != nil {
		t.Fatal(err)
	}
	closed := false
	window.Config().OnCloseRequest(func() { closed = true })
	if !closed {
		t.Fatal("startup error window refused close")
	}

	for _, dir := range []string{oldDir, newDir} {
		if _, err := os.Stat(filepath.Join(dir, "sqlite.db")); !os.IsNotExist(err) {
			t.Fatalf("startup error window created sqlite.db inside %s", dir)
		}
	}
}

func TestSkillSwitchRightMarginAlignsWithSearchAndIsClickable(t *testing.T) {
	window, driver, root := newLibraryWindow(t)
	installStub(t, driver)

	search := hitBounds(t, driver, "搜索 Skills")
	searchRight := search.X + search.Width
	pane := window.page().Pane()
	paneRight := window.split.Pos + kit.SplitterWidth + pane.Split.Pos

	var tddTrack app.Primitive
	for _, item := range []struct{ row, toggle string }{
		{"owner/repo", "启用来源 owner/repo"},
		{"tdd", "启用技能 owner/repo/tdd"},
	} {
		track, _ := switchPrimitives(t, driver, item.toggle)
		trackRight := track.Bounds.X + track.Bounds.Width
		if trackRight != searchRight || trackRight >= paneRight {
			t.Fatalf("%s trackRight = %v, want searchRight (%v) and < paneRight (%v)", item.toggle, trackRight, searchRight, paneRight)
		}
		rowHit := hitBounds(t, driver, item.row)
		hit := hitBounds(t, driver, item.toggle)
		if hit.X < rowHit.X+rowHit.Width {
			t.Fatalf("%s hit left (%v) overlaps row label right (%v)", item.toggle, hit.X, rowHit.X+rowHit.Width)
		}
		if hit.X+hit.Width > paneRight {
			t.Fatalf("%s hit right (%v) extends past paneRight (%v)", item.toggle, hit.X+hit.Width, paneRight)
		}
		tddTrack = track
	}

	splitBefore := pane.Split.Pos
	trackRight := tddTrack.Bounds.X + tddTrack.Bounds.Width
	clickX := (trackRight + paneRight) / 2
	clickY := tddTrack.Bounds.Y + tddTrack.Bounds.Height/2
	if err := driver.Click(clickX, clickY); err != nil {
		t.Fatal(err)
	}
	if pane.Split.Pos != splitBefore {
		t.Fatalf("clicking right margin moved splitter: %v -> %v", splitBefore, pane.Split.Pos)
	}
	link := filepath.Join(filepath.Dir(root), "enabled", "vam@owner@repo@tdd")
	if _, err := os.Readlink(link); err != nil {
		t.Fatalf("clicking right margin did not toggle skill: %v", err)
	}
}

type searchFixtureStore struct{ *domain.Memory }

func (searchFixtureStore) Catalog() domain.Catalog {
	return domain.Catalog{Sources: []domain.Source{
		{
			Name: "DietrichGebert@ponytail",
			Repo: "DietrichGebert/ponytail",
			Skills: []domain.Skill{
				{Name: "alpha"},
				{Name: "ponytail-audit"},
			},
		},
		{
			Name: "mattpocock@skills",
			Repo: "mattpocock/skills",
			Skills: []domain.Skill{
				{Name: "tdd"},
				{Name: "ponytail-helper"},
			},
		},
		{
			Name: "archify.si",
			Repo: "https://archify.si",
			Skills: []domain.Skill{
				{Name: "diagram"},
			},
		},
		{
			Name: "开发",
			Skills: []domain.Skill{
				{Name: "Convex Best Practices"},
			},
		},
	}}
}

func TestSearchMatchesSourceLabels(t *testing.T) {
	searchFor := func(t *testing.T, query string) *app.Driver {
		t.Helper()
		_, driver := newWindowWith(t, searchFixtureStore{domain.NewMemory()})
		if !drawn(t, driver, "搜索来源或技能…") {
			t.Fatal("updated search placeholder is not drawn")
		}
		if query != "" {
			clickLabel(t, driver, "搜索 Skills")
			if err := driver.Type(query); err != nil {
				t.Fatal(err)
			}
		}
		return driver
	}
	hasHit := func(driver *app.Driver, name string) bool {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == name {
				return true
			}
		}
		return false
	}
	assertTree := func(t *testing.T, driver *app.Driver, wantShown, wantHidden []string) {
		t.Helper()
		for _, name := range wantShown {
			if !hasHit(driver, name) {
				t.Fatalf("%q is not shown in tree", name)
			}
		}
		for _, name := range wantHidden {
			if hasHit(driver, name) {
				t.Fatalf("%q is unexpectedly shown in tree", name)
			}
		}
	}

	for _, tc := range []struct{ query, want string }{
		{"", "开发"}, {"dietrichgebert/ponytail", "alpha"}, {"PONYTAIL", "alpha"},
		{"TDD", "tdd"}, {"BEST", "Convex Best Practices"}, {"HTTPS://ARCHIFY", "diagram"},
		{"@", ""}, {"research", ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			d := searchFor(t, tc.query)
			if tc.want == "" {
				if !drawn(t, d, "没有匹配的来源或技能") {
					t.Errorf("unexpected match for %q", tc.query)
				}
			} else if !hasHit(d, tc.want) {
				t.Errorf("missing %s for %q", tc.want, tc.query)
			}
		})
	}

	t.Run("case-insensitive repo owner reveals all its skills", func(t *testing.T) {
		driver := searchFor(t, "DIETRICH")
		assertTree(t, driver,
			[]string{"DietrichGebert/ponytail", "alpha", "ponytail-audit"},
			[]string{"mattpocock/skills", "tdd", "ponytail-helper", "https://archify.si", "diagram", "开发", "Convex Best Practices"},
		)
	})

	t.Run("matching source label keeps all skills even when another source matches by skill", func(t *testing.T) {
		driver := searchFor(t, "ponytail")
		assertTree(t, driver,
			[]string{"DietrichGebert/ponytail", "alpha", "ponytail-audit", "mattpocock/skills", "ponytail-helper"},
			[]string{"tdd", "https://archify.si", "diagram", "开发", "Convex Best Practices"},
		)
	})

	t.Run("url source label matches", func(t *testing.T) {
		driver := searchFor(t, "archify.si")
		assertTree(t, driver,
			[]string{"https://archify.si", "diagram"},
			[]string{"DietrichGebert/ponytail", "alpha", "mattpocock/skills", "tdd", "开发"},
		)
	})

	t.Run("local source label and mixed-case skill name match", func(t *testing.T) {
		driver := searchFor(t, "开发")
		assertTree(t, driver,
			[]string{"开发", "Convex Best Practices"},
			[]string{"DietrichGebert/ponytail", "mattpocock/skills", "https://archify.si"},
		)

		driver = searchFor(t, "convex")
		assertTree(t, driver,
			[]string{"开发", "Convex Best Practices"},
			[]string{"DietrichGebert/ponytail", "mattpocock/skills", "https://archify.si"},
		)
	})

	t.Run("disk safe name does not match and shows empty message", func(t *testing.T) {
		driver := searchFor(t, "dietrichgebert@ponytail")
		if !drawn(t, driver, "没有匹配的来源或技能") {
			t.Fatal("empty search message is not drawn")
		}
		assertTree(t, driver,
			nil,
			[]string{"DietrichGebert/ponytail", "alpha", "mattpocock/skills", "https://archify.si", "开发"},
		)
	})

	t.Run("folding and clearing work during source search", func(t *testing.T) {
		driver := searchFor(t, "DIETRICH")
		assertTree(t, driver, []string{"alpha", "ponytail-audit"}, nil)

		clickLabel(t, driver, "DietrichGebert/ponytail")
		assertTree(t, driver, []string{"DietrichGebert/ponytail"}, []string{"alpha", "ponytail-audit"})

		clickLabel(t, driver, "DietrichGebert/ponytail")
		assertTree(t, driver, []string{"DietrichGebert/ponytail", "alpha", "ponytail-audit"}, nil)

		clickLabel(t, driver, "搜索 Skills")
		if _, err := driver.Shortcut('a'); err != nil {
			t.Fatal(err)
		}
		if err := driver.Key(gfx.KeyBackspace, 0); err != nil {
			t.Fatal(err)
		}
		assertTree(t, driver,
			[]string{"DietrichGebert/ponytail", "alpha", "mattpocock/skills", "tdd", "https://archify.si", "diagram", "开发", "Convex Best Practices"},
			nil,
		)
	})
}

type stickyFixtureStore struct {
	*domain.Memory
	sources []domain.Source
}

func newStickyFixtureStore() *stickyFixtureStore {
	makeSkills := func(prefix string, n int) []domain.Skill {
		skills := make([]domain.Skill, n)
		for i := range skills {
			skills[i] = domain.Skill{Name: fmt.Sprintf("%s-%02d", prefix, i)}
		}
		return skills
	}
	return &stickyFixtureStore{
		Memory: domain.NewMemory(),
		sources: []domain.Source{
			{Name: "alpha@repo", Repo: "alpha/repo", Skills: makeSkills("alpha", 30)},
			{Name: "beta@repo", Repo: "beta/repo", Skills: makeSkills("beta", 30)},
			{Name: "gamma@repo", Repo: "gamma/repo", Skills: makeSkills("gamma", 10)},
		},
	}
}

func (s *stickyFixtureStore) Catalog() domain.Catalog {
	sources := slices.Clone(s.sources)
	for i := range sources {
		sources[i].Skills = slices.Clone(sources[i].Skills)
	}
	return domain.Catalog{Sources: sources}
}

func (s *stickyFixtureStore) Document(source, skill, file string) (domain.Document, error) {
	return domain.Document{Name: skill, Body: "# " + skill + "\n\nDetail body for " + skill + "\n"}, nil
}

func (s *stickyFixtureStore) SetEnabled(source, skill string, enabled bool) error {
	for i := range s.sources {
		if s.sources[i].Name != source {
			continue
		}
		for j := range s.sources[i].Skills {
			if skill == "" || s.sources[i].Skills[j].Name == skill {
				s.sources[i].Skills[j].Enabled = enabled
			}
		}
		return nil
	}
	return domain.ErrNoSkills
}

func TestSkillsSourceHeadersStickWhileScrolling(t *testing.T) {
	_, driver := newWindowWith(t, newStickyFixtureStore())

	findHit := func(label string) (gfx.Hit, bool) {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == label && hit.Bounds.Height > 0 {
				return hit, true
			}
		}
		return gfx.Hit{}, false
	}

	alpha := hitBounds(t, driver, "alpha/repo")
	top := alpha.Y
	scrollX, scrollY := alpha.X+20, alpha.Y+60

	// 1. Scrolling inside alpha/repo holds its header at the top of the list.
	if err := driver.Scroll(gfx.ScrollEvent{X: scrollX, Y: scrollY, DeltaY: 160, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := findHit("alpha-00"); ok {
		t.Fatal("alpha-00 is still hit-testable after scrolling past it")
	}
	held := hitBounds(t, driver, "alpha/repo")
	if held.Y != top {
		t.Fatalf("after scrolling inside alpha/repo, header Y = %v, want held at %v", held.Y, top)
	}

	// 2. Controls inside the held header (hover update button and source switch) keep working.
	if err := driver.Move(held.X+held.Width/2, held.Y+held.Height/2); err != nil {
		t.Fatal(err)
	}
	updateHit, ok := findHit("更新来源 alpha/repo")
	if !ok {
		t.Fatal("hovering held source header did not reveal source update button")
	}
	if updateHit.Bounds.Y < top || updateHit.Bounds.Y+updateHit.Bounds.Height > held.Y+held.Height {
		t.Fatalf("source update button %+v is outside held header %+v", updateHit.Bounds, held)
	}
	clickLabel(t, driver, "启用来源 alpha/repo")
	labelBounds(t, driver, "30/70")
	clickLabel(t, driver, "启用来源 alpha/repo")
	labelBounds(t, driver, "0/70")

	// 3. Clicking the held header collapses the source without triggering a skill underneath,
	// and hands the top slot to the next source.
	if !drawn(t, driver, "Detail body for alpha-00") {
		t.Fatal("initial skill detail is not drawn before clicking held header")
	}
	clickLabel(t, driver, "alpha/repo")
	if !drawn(t, driver, "Detail body for alpha-00") {
		t.Fatal("clicking held header penetrated to a skill underneath")
	}
	if drawn(t, driver, "alpha-10") {
		t.Fatal("alpha/repo skills are still drawn after collapsing held header")
	}
	if got, ok := findHit("alpha/repo"); ok {
		t.Fatalf("collapsed held header alpha/repo is still shown at %+v", got.Bounds)
	}
	if beta, ok := findHit("beta/repo"); !ok || beta.Bounds.Y != top {
		t.Fatalf("after collapsing alpha/repo, beta/repo hit = (%+v, %v), want held at %v", beta.Bounds, ok, top)
	}

	// 4. Re-expanding and scrolling continuously pushes alpha/repo away cleanly without overlapping beta/repo.
	if err := driver.Scroll(gfx.ScrollEvent{X: scrollX, Y: scrollY, DeltaY: -5000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "alpha/repo")
	if got := hitBounds(t, driver, "alpha/repo").Y; got != top {
		t.Fatalf("re-expanded alpha/repo header at %v, want %v", got, top)
	}
	reachedBeta := false
	for range 50 {
		if err := driver.Scroll(gfx.ScrollEvent{X: scrollX, Y: scrollY, DeltaY: 30, Precise: true}); err != nil {
			t.Fatal(err)
		}
		alphaHit, hasAlpha := findHit("alpha/repo")
		betaHit, hasBeta := findHit("beta/repo")
		if hasAlpha && hasBeta && alphaHit.Bounds.Y+alphaHit.Bounds.Height > betaHit.Bounds.Y {
			t.Fatalf("headers overlapped during push: alpha=%+v beta=%+v", alphaHit.Bounds, betaHit.Bounds)
		}
		if hasBeta && betaHit.Bounds.Y == top {
			reachedBeta = true
			if hasAlpha {
				t.Fatalf("alpha/repo %+v remained visible once beta/repo reached top %v", alphaHit.Bounds, top)
			}
			break
		}
	}
	if !reachedBeta {
		t.Fatal("scrolling never pushed beta/repo header to top")
	}

	// 5. Search results that overflow the list keep sticky headers working.
	clickLabel(t, driver, "搜索 Skills")
	if err := driver.Type("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := hitBounds(t, driver, "alpha/repo").Y; got != top {
		t.Fatalf("search result header alpha/repo at %v, want %v", got, top)
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: scrollX, Y: scrollY, DeltaY: 120, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := findHit("alpha-00"); ok {
		t.Fatal("search results did not scroll past alpha-00")
	}
	if got := hitBounds(t, driver, "alpha/repo").Y; got != top {
		t.Fatalf("during filtered scroll, alpha/repo header at %v, want held at %v", got, top)
	}
}

func TestWindowFixtureIgnoresDefaultStores(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, "pi"))
	// Simulate a real selection that is absent from the fixture's skill library.
	project := filepath.Join(home, "repo")
	writeProjectSeed(t, project, "marker", "")
	config := filepath.Join(home, ".vam", "projects", "projects.json")
	before := fmt.Sprintf(`{"version":1,"projects":{%q:{"skills":[{"Source":"src","Name":"mine"}]}}}`, project)
	writeProjectSeed(t, filepath.Dir(config), filepath.Base(config), before)
	_, driver := newWindow(t)
	clickLabel(t, driver, "AGENTS.md")
	after, err := os.ReadFile(config)
	if err != nil || string(after) != before {
		t.Fatalf("test window modified default project choices: %q, %v", after, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("test window claimed the default instruction target: %v", err)
	}
}

func TestPartialScanKeepsHealthySkillsAndUpdateResult(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "skills")
	writeProjectSeed(t, root, "a@b/healthy/SKILL.md", "# healthy")
	writeProjectSeed(t, root, "c@d/healthy/SKILL.md", "# healthy")
	broken := filepath.Join(root, "a@b", "bad")
	if err := os.MkdirAll(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("SKILL.md", filepath.Join(broken, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	lib, err := library.New(library.Config{Root: root, EnabledDir: filepath.Join(dir, "global"), Tmp: filepath.Join(dir, "tmp"), DBPath: filepath.Join(dir, "db"), Installer: stubInstaller{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	_, driver := newWindowWith(t, lib)
	clickLabel(t, driver, "更新")
	settle(t, driver, func() bool {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == "启用技能 c/d/tdd" {
				return true
			}
		}
		return false
	})
	var text strings.Builder
	for _, label := range driver.Snapshot().Labels {
		text.WriteString(label.Value)
	}
	if !strings.Contains(text.String(), "1 个来源已更新，1 个失败") || !strings.Contains(text.String(), "a/b") {
		t.Errorf("missing operation result: %s", text.String())
	}
	const toggle = "启用技能 a/b/healthy"
	clickLabel(t, driver, toggle)
	if !hitByLabel(t, driver, toggle).Checked {
		t.Fatal("healthy skill not enabled")
	}
	clickLabel(t, driver, toggle)
	if hitByLabel(t, driver, toggle).Checked {
		t.Fatal("healthy skill not disabled")
	}
}

func TestOnlyTheVisiblePageCanSupplyTextInput(t *testing.T) {
	window, _ := isolatedWindow(t, domain.NewMemory(), t.TempDir())
	cfg := window.Config()
	var canvas gfx.Canvas
	driver, err := app.NewDriver(cfg, &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	skill := app.TextInputContext{ID: hitByLabel(t, driver, "搜索 Skills").ID}
	if cfg.TextInput(skill) == nil {
		t.Fatal("missing skill search owner")
	}
	clickLabel(t, driver, "Projects")
	project := app.TextInputContext{ID: hitByLabel(t, driver, "搜索项目").ID}
	if cfg.TextInput(skill) != nil || cfg.TextInput(project) == nil {
		t.Error("project page accepted hidden skill input")
	}
	clickLabel(t, driver, "软件设置")
	if cfg.TextInput(project) != nil || cfg.TextInput(skill) != nil {
		t.Error("settings retained hidden input owners")
	}
	clickLabel(t, driver, "Skills")
	if cfg.TextInput(skill) == nil || cfg.TextInput(project) != nil {
		t.Error("navigation did not restore the right owner")
	}
}

func TestSkillsFoldingAndIdentityFollowTheSourceAfterRemoval(t *testing.T) {
	_, driver := newWindow(t)
	clickLabel(t, driver, "排查")
	before := hitByLabel(t, driver, "research").ID
	clickLabel(t, driver, "删除来源")
	clickLabel(t, driver, "确认删除")
	var found bool
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "diagnosing-bugs" {
			t.Error("removal expanded the previously folded source")
		}
		if hit.Label == "research" {
			found = true
			if hit.ID != before {
				t.Error("unrelated skill lost its stable identity")
			}
		}
	}
	if !found {
		t.Error("unrelated source inherited the removed row's fold state")
	}
}

func TestSkillsIdentitySurvivesSortAfterEnabling(t *testing.T) {
	_, driver := newWindow(t)
	before := hitByLabel(t, driver, "tdd").ID
	clickLabel(t, driver, "启用技能 开发/tdd")
	if after := hitByLabel(t, driver, "tdd").ID; after != before {
		t.Fatalf("identity changed on sort: %v -> %v", before, after)
	}
}

func TestSkillsSelectionAndDocumentFollowExternalRemovalOnRefresh(t *testing.T) {
	store := domain.NewMemory()
	_, driver := newWindowWith(t, store)
	if err := store.Remove("开发"); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "启用技能 调研与写作/research")
	if drawn(t, driver, "building-with-viva") {
		t.Fatal("the previous skill's document outlived the selection")
	}
}
