package shell

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/kit"
	"github.com/lizhian/vam/internal/library"
	"github.com/lizhian/vam/internal/projects"
	"github.com/lizhian/vam/internal/settings"
)

type fakeTimer struct {
	delay   time.Duration
	fn      func()
	stopped bool
	fired   bool
}

type fakeScheduler struct {
	timers []*fakeTimer
}

func (f *fakeScheduler) after(d time.Duration, fn func()) func() {
	timer := &fakeTimer{delay: d, fn: fn}
	f.timers = append(f.timers, timer)
	return func() { timer.stopped = true }
}

func (f *fakeScheduler) active() *fakeTimer {
	for i := len(f.timers) - 1; i >= 0; i-- {
		if !f.timers[i].stopped && !f.timers[i].fired {
			return f.timers[i]
		}
	}
	return nil
}

func (f *fakeScheduler) fireLatest(t *testing.T) {
	t.Helper()
	timer := f.active()
	if timer == nil {
		t.Fatal("no active idle timer to fire")
	}
	timer.fired = true
	timer.fn()
}

type blockingInstaller struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingInstaller) Prepare(ctx context.Context, repo, dir string) ([]domain.PreparedSkill, error) {
	close(b.started)
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return stubInstaller{}.Prepare(ctx, repo, dir)
}

func clearAndType(t *testing.T, driver *app.Driver, label, value string) {
	t.Helper()
	clickLabel(t, driver, label)
	if _, err := driver.Shortcut('a'); err != nil {
		t.Fatal(err)
	}
	if err := driver.Key(gfx.KeyBackspace, 0); err != nil {
		t.Fatal(err)
	}
	if value != "" {
		if err := driver.Type(value); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSettingsPageNavigationPersistenceAndLayout(t *testing.T) {
	root := t.TempDir()
	window, settingsPath := isolatedWindow(t, domain.NewMemory(), root)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	// Bottom-left settings icon sits to the left of the theme toggle.
	settingsHit := hitByLabel(t, session.Driver(), "软件设置")
	themeHit := hitByLabel(t, session.Driver(), window.nav.Theme.Label())
	if settingsHit.Bounds.X >= themeHit.Bounds.X {
		t.Fatalf("settings icon X=%v should be left of theme icon X=%v", settingsHit.Bounds.X, themeHit.Bounds.X)
	}
	if settingsHit.Selected {
		t.Fatal("settings icon should not be selected initially")
	}

	// Open settings page.
	if err := session.ClickLabel("软件设置"); err != nil {
		t.Fatal(err)
	}
	if !hitByLabel(t, session.Driver(), "软件设置").Selected {
		t.Fatal("settings icon should be selected after click")
	}
	for _, navLabel := range []string{"Skills", "AGENTS.md", "Projects"} {
		if hitByLabel(t, session.Driver(), navLabel).Selected {
			t.Fatalf("nav item %q should not be selected while settings page is open", navLabel)
		}
	}
	if !hasTextLabel(session, "空闲自动关闭软件") {
		t.Fatal("missing auto-close setting label")
	}
	if hasHitLabel(session, "空闲关闭软件间隔") {
		t.Fatal("idle close interval field should be hidden when auto-close is off")
	}

	// Layout checks with switch OFF across widths and themes.
	for _, width := range []int{1100, 720} {
		if err := session.Resize(width, 720); err != nil {
			t.Fatal(err)
		}
		assertNoLayoutProblems(t, session, "settings-off-light")
	}

	// Enable auto-close: interval field appears with default 5 minutes and persists immediately.
	if err := session.ClickLabel("空闲自动关闭软件"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "空闲关闭软件间隔") {
		t.Fatal("idle close interval field did not appear after enabling auto-close")
	}
	store := settings.NewStore(settingsPath)
	saved, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !saved.AutoCloseEnabled || saved.IdleCloseMinutes != 5 {
		t.Fatalf("saved after enable = %+v, want enabled=true minutes=5", saved)
	}

	// Layout checks with switch ON across widths and light/dark themes.
	for _, width := range []int{1100, 720} {
		if err := session.Resize(width, 720); err != nil {
			t.Fatal(err)
		}
		assertNoLayoutProblems(t, session, "settings-on-light")
		if err := session.ClickLabel(window.nav.Theme.Label()); err != nil {
			t.Fatal(err)
		}
		assertNoLayoutProblems(t, session, "settings-on-dark")
		if err := session.ClickLabel(window.nav.Theme.Label()); err != nil {
			t.Fatal(err)
		}
	}

	// Valid edit persists immediately.
	clearAndType(t, session.Driver(), "空闲关闭软件间隔", "12")
	saved, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.IdleCloseMinutes != 12 {
		t.Fatalf("saved after typing 12 = %+v, want 12", saved)
	}

	// Out-of-range high value clamps to 1440 on Enter.
	clearAndType(t, session.Driver(), "空闲关闭软件间隔", "9999")
	if err := session.Driver().Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	saved, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.IdleCloseMinutes != 1440 {
		t.Fatalf("saved after 9999+Enter = %+v, want 1440", saved)
	}

	// Out-of-range low value clamps to 1 on blur.
	clearAndType(t, session.Driver(), "空闲关闭软件间隔", "0")
	// Click on the page heading area to blur the text field.
	if err := session.ClickLabel("软件设置"); err != nil {
		t.Fatal(err)
	}
	saved, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.IdleCloseMinutes != 1 {
		t.Fatalf("saved after 0+blur = %+v, want 1", saved)
	}

	// Non-numeric input reverts to last valid value (1) on Enter.
	clearAndType(t, session.Driver(), "空闲关闭软件间隔", "abc")
	if err := session.Driver().Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if got := window.settingsPage.Settings().IdleCloseMinutes; got != 1 {
		t.Fatalf("IdleCloseMinutes after invalid input = %d, want 1", got)
	}

	// Turning switch off hides interval; turning back on preserves 1.
	if err := session.ClickLabel("空闲自动关闭软件"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "空闲关闭软件间隔") {
		t.Fatal("interval field should hide when toggled off")
	}
	if err := session.ClickLabel("空闲自动关闭软件"); err != nil {
		t.Fatal(err)
	}
	if got := window.settingsPage.Settings().IdleCloseMinutes; got != 1 {
		t.Fatalf("IdleCloseMinutes after re-enable = %d, want 1", got)
	}

	// Clicking a main nav item leaves settings page.
	if err := session.ClickLabel("Skills"); err != nil {
		t.Fatal(err)
	}
	if hitByLabel(t, session.Driver(), "软件设置").Selected {
		t.Fatal("settings icon should not stay selected after switching to Skills")
	}
	if !hitByLabel(t, session.Driver(), "Skills").Selected {
		t.Fatal("Skills nav item should be selected")
	}

	// Reloading in a new Shell reads persisted settings from disk.
	reloaded, _ := isolatedWindow(t, domain.NewMemory(), root)
	if got := reloaded.settingsPage.Settings(); !got.AutoCloseEnabled || got.IdleCloseMinutes != 1 {
		t.Fatalf("reloaded settings = %+v, want enabled=true minutes=1", got)
	}
}

func TestIdleAutoCloseLifecycleAndActivityResets(t *testing.T) {
	root := t.TempDir()
	window, _ := isolatedWindow(t, domain.NewMemory(), root)
	var sched fakeScheduler
	closed := 0
	window.SetIdleLifecycle(sched.after, func() { closed++ })

	var canvas gfx.Canvas
	driver, err := app.NewDriver(window.Config(), &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()

	// Disabled by default: no timer is armed.
	if sched.active() != nil {
		t.Fatal("idle timer should not be armed while auto-close is disabled")
	}

	// Open settings and enable auto-close: arms a 5-minute one-shot timer.
	clickLabel(t, driver, "软件设置")
	clickLabel(t, driver, "空闲自动关闭软件")
	first := sched.active()
	if first == nil || first.delay != 5*time.Minute {
		t.Fatalf("active timer = %+v, want 5m", first)
	}

	// Pure pointer move does NOT reset the timer.
	if err := driver.Move(400, 300); err != nil {
		t.Fatal(err)
	}
	if sched.active() != first {
		t.Fatal("pure PointerMove should not reset idle timer")
	}

	// Click resets timer.
	if err := driver.Click(400, 300); err != nil {
		t.Fatal(err)
	}
	afterClick := sched.active()
	if afterClick == nil || afterClick == first || !first.stopped {
		t.Fatal("click did not replace previous idle timer")
	}

	// Scroll resets timer.
	if err := driver.Scroll(gfx.ScrollEvent{X: 400, Y: 300, DeltaY: 20}); err != nil {
		t.Fatal(err)
	}
	afterScroll := sched.active()
	if afterScroll == nil || afterScroll == afterClick || !afterClick.stopped {
		t.Fatal("scroll did not reset idle timer")
	}

	// Key press resets timer; synthetic key release does not.
	if err := driver.KeyDown(gfx.KeyEscape, ""); err != nil {
		t.Fatal(err)
	}
	afterKeyDown := sched.active()
	if afterKeyDown == nil || afterKeyDown == afterScroll || !afterScroll.stopped {
		t.Fatal("key press did not reset idle timer")
	}
	if err := driver.KeyUp(gfx.KeyEscape, ""); err != nil {
		t.Fatal(err)
	}
	if sched.active() != afterKeyDown {
		t.Fatal("key release should not reset idle timer")
	}

	// Window activation resets timer.
	if err := driver.ActivateWindow(); err != nil {
		t.Fatal(err)
	}
	afterActivate := sched.active()
	if afterActivate == nil || afterActivate == afterKeyDown || !afterKeyDown.stopped {
		t.Fatal("window activation did not reset idle timer")
	}

	// Text input resets timer and interval change updates delay immediately.
	clearAndType(t, driver, "空闲关闭软件间隔", "10")
	afterInterval := sched.active()
	if afterInterval == nil || afterInterval.delay != 10*time.Minute {
		t.Fatalf("timer after changing interval to 10 = %+v, want 10m", afterInterval)
	}

	// Firing the active timer triggers closeWindow once.
	sched.fireLatest(t)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}
}

func TestIdleAutoCloseDeferredWhileSkillsBusy(t *testing.T) {
	dir := t.TempDir()
	installer := &blockingInstaller{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	store, err := library.New(library.Config{
		Root:       filepath.Join(dir, "skills"),
		EnabledDir: filepath.Join(dir, "enabled"),
		Tmp:        filepath.Join(dir, ".tmp"),
		DBPath:     filepath.Join(dir, "sqlite.db"),
		Installer:  installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	window, settingsPath := isolatedWindow(t, store, dir)
	if err := settings.NewStore(settingsPath).Save(settings.Settings{
		AutoCloseEnabled: true,
		IdleCloseMinutes: 5,
	}); err != nil {
		t.Fatal(err)
	}
	// Reload window with auto-close enabled.
	window, _ = isolatedWindow(t, store, dir)

	var sched fakeScheduler
	closed := 0
	window.SetIdleLifecycle(sched.after, func() { closed++ })

	var canvas gfx.Canvas
	driver, err := app.NewDriver(window.Config(), &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()

	// Start a skill install so the skills page is busy.
	clickLabel(t, driver, "安装")
	clickLabel(t, driver, "技能来源")
	if err := driver.Type("owner/repo"); err != nil {
		t.Fatal(err)
	}
	clickLabel(t, driver, "开始安装")
	<-installer.started

	// Idle timer fires while installing: must defer closing.
	sched.fireLatest(t)
	if closed != 0 {
		t.Fatalf("closed while installing = %d, want 0", closed)
	}
	if sched.active() != nil {
		t.Fatal("timer should wait for install completion before re-arming")
	}

	// Finish install and wake window: fresh timer must be armed.
	close(installer.release)
	settle(t, driver, func() bool { return !window.anyPageBusy() })
	rearmed := sched.active()
	if rearmed == nil || rearmed.delay != 5*time.Minute {
		t.Fatalf("timer after install finished = %+v, want 5m", rearmed)
	}
	if closed != 0 {
		t.Fatalf("window should wait a fresh interval after install finishes, closed=%d", closed)
	}

	// Next timeout closes the window.
	sched.fireLatest(t)
	if closed != 1 {
		t.Fatalf("closed after post-install timeout = %d, want 1", closed)
	}
}

func TestIdleAutoCloseRespectsAgentsMDCloseRequest(t *testing.T) {
	t.Run("flushes clean draft before closing", func(t *testing.T) {
		root := t.TempDir()
		_, settingsPath := isolatedWindow(t, domain.NewMemory(), root)
		if err := settings.NewStore(settingsPath).Save(settings.Settings{
			AutoCloseEnabled: true,
			IdleCloseMinutes: 5,
		}); err != nil {
			t.Fatal(err)
		}
		window, _ := isolatedWindow(t, domain.NewMemory(), root)
		var sched fakeScheduler
		closed := 0
		window.SetIdleLifecycle(sched.after, func() { closed++ })

		var canvas gfx.Canvas
		driver, err := app.NewDriver(window.Config(), &canvas)
		if err != nil {
			t.Fatal(err)
		}
		defer driver.Close()

		clickLabel(t, driver, "AGENTS.md")
		clickLabel(t, driver, "新建片段")
		clickLabel(t, driver, "名称")
		if err := driver.Type("idle-note"); err != nil {
			t.Fatal(err)
		}
		clickLabel(t, driver, "保存")

		// Idle timeout flushes cleanly and closes.
		sched.fireLatest(t)
		if closed != 1 {
			t.Fatalf("closed = %d, want 1", closed)
		}
		savedStore, err := instructions.Open(instructions.Config{
			Root:   filepath.Join(root, "agentsmd"),
			Target: filepath.Join(root, "AGENTS.md"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(savedStore.Data.Snippets) != 1 || savedStore.Data.Snippets[0].Name != "idle-note" {
			t.Fatalf("saved snippets = %+v, want idle-note", savedStore.Data.Snippets)
		}
	})

	t.Run("blocks close and focuses AGENTS.md when flush fails", func(t *testing.T) {
		root := t.TempDir()
		_, settingsPath := isolatedWindow(t, domain.NewMemory(), root)
		if err := settings.NewStore(settingsPath).Save(settings.Settings{
			AutoCloseEnabled: true,
			IdleCloseMinutes: 5,
		}); err != nil {
			t.Fatal(err)
		}
		window, _ := isolatedWindow(t, domain.NewMemory(), root)
		var sched fakeScheduler
		closed := 0
		window.SetIdleLifecycle(sched.after, func() { closed++ })

		var canvas gfx.Canvas
		driver, err := app.NewDriver(window.Config(), &canvas)
		if err != nil {
			t.Fatal(err)
		}
		defer driver.Close()

		// Create a snippet before simulating a failed save.
		clickLabel(t, driver, "AGENTS.md")
		clickLabel(t, driver, "新建片段")
		clickLabel(t, driver, "名称")
		if err := driver.Type("blocked-note"); err != nil {
			t.Fatal(err)
		}
		clickLabel(t, driver, "保存")

		// Force the atomic rename to fail even when the test runs as root.
		clickLabel(t, driver, "Markdown 源码")
		if err := driver.Type("unsaved edit"); err != nil {
			t.Fatal(err)
		}
		snapshot := filepath.Join(root, "agentsmd", "library.json")
		if err := os.Rename(snapshot, snapshot+".saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(snapshot, 0700); err != nil {
			t.Fatal(err)
		}

		// Switch to settings page, then fire idle timeout.
		window.current = len(window.nav.Items)
		sched.fireLatest(t)
		if closed != 0 {
			t.Fatalf("closed when flush fails = %d, want 0", closed)
		}
		if window.page() == window.settingsPage {
			t.Fatal("expected the instruction editor to own its close modal")
		}
		if !window.anyNeedsAttention() {
			t.Fatal("expected AGENTS.md close confirmation modal to need attention")
		}
	})
}

func TestIdleTrackingKeepsNativeEditingAndObservesTextChanges(t *testing.T) {
	window, _ := isolatedWindow(t, domain.NewMemory(), t.TempDir())
	var sched fakeScheduler
	window.SetIdleLifecycle(sched.after, func() {})
	window.onSettingsChange(settings.Settings{AutoCloseEnabled: true, IdleCloseMinutes: 5})
	cfg := window.Config()
	var canvas gfx.Canvas
	driver, err := app.NewDriver(cfg, &canvas)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	clickLabel(t, driver, "搜索 Skills")
	field := hitByLabel(t, driver, "搜索 Skills")
	input := cfg.TextInput(app.TextInputContext{ID: field.ID})
	if input == nil || input.Editor == nil {
		t.Error("activity tracking replaced the native editor and its composition handling")
	}
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{"composition", func() error { return driver.Compose("ni") }},
		{"commit", func() error { return driver.Type("你") }},
		{"selection", func() error { return driver.SelectText(0, 1) }},
		{"replace", func() error { return driver.Type("TDD") }},
	} {
		before := sched.active()
		if err := step.run(); err != nil {
			t.Fatal(err)
		}
		if sched.active() == nil || sched.active() == before || !before.stopped {
			t.Errorf("%s did not reset the timer", step.name)
		}
		stable := sched.active()
		window.invalidator.Invalidate()
		if err := driver.Pump(); err != nil {
			t.Fatal(err)
		}
		if sched.active() != stable {
			t.Fatal("an unchanged paint reset the timer")
		}
	}
	if input != nil && input.Editor != nil && input.Editor.String() != "TDD" {
		t.Error("wrong committed text", input.Editor.String())
	}
}

func TestSettingsSaveErrorPreservesTheActiveSessionAndCanRecover(t *testing.T) {
	window, path := isolatedWindow(t, domain.NewMemory(), t.TempDir())
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	var sched fakeScheduler
	window.SetIdleLifecycle(sched.after, func() {})
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	driver := session.Driver()
	clickLabel(t, driver, "软件设置")
	clickLabel(t, driver, "空闲自动关闭软件")
	if active := sched.active(); active == nil || active.delay != time.Duration(settings.DefaultIdleCloseMinutes)*time.Minute {
		t.Fatalf("failed persistence changed session behavior: %+v", active)
	}
	if !window.settingsPage.Settings().AutoCloseEnabled {
		t.Fatal("lost session update")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	clearAndType(t, driver, "空闲关闭软件间隔", "23")
	cfg, err := settings.NewStore(path).Load()
	if err != nil || !cfg.AutoCloseEnabled || cfg.IdleCloseMinutes != 23 {
		t.Fatal("failed to persist after recovery", cfg, err)
	}
}

func TestIdleDoesNotDismissAnInstructionDecision(t *testing.T) {
	for _, scope := range []string{"global", "project"} {
		t.Run(scope, func(t *testing.T) {
			root := t.TempDir()
			cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi"),
				Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "AGENTS.md")}}
			lib, err := instructions.Open(cfg.Instructions)
			if err != nil {
				t.Fatal(err)
			}
			if err := lib.Initialize(); err != nil {
				t.Fatal(err)
			}
			id := lib.Data.Add("Shared", "Shared body")
			if err := lib.Save(); err != nil {
				t.Fatal(err)
			}
			dir, page, action, discard := root, "AGENTS.md", "处理外部修改", "丢弃修改并重新生成"
			if scope == "project" {
				dir, page, action, discard = filepath.Join(root, "repo"), "Projects", "处理项目外部修改", "丢弃项目外部修改"
				writeProjectSeed(t, dir, "AGENTS.md", "Original")
				seedPiSession(t, cfg.Pi, "project", dir)
				m, err := projects.Open(cfg, nil)
				if err != nil {
					t.Fatal(err)
				}
				o, err := m.Observe(dir)
				if err != nil {
					t.Fatal(err)
				}
				if err := m.TakeoverSnippet(dir, o, id); err != nil {
					t.Fatal(err)
				}
			}
			writeProjectSeed(t, dir, "AGENTS.md", "External")
			w := New(domain.NewMemory(), cfg, nil)
			var sched fakeScheduler
			closed := 0
			w.SetIdleLifecycle(sched.after, func() { closed++ })
			w.onSettingsChange(settings.Settings{AutoCloseEnabled: true, IdleCloseMinutes: 5})
			d, err := app.NewDriver(w.Config(), new(gfx.Canvas))
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			clickLabel(t, d, page)
			button := hitBounds(t, d, action)
			_, trailing := w.view.View.Frame.Surface.TitlebarInsets()
			if button.Y < kit.Titlebar && button.X+button.Width > d.Frame().Width-trailing {
				t.Fatalf("%s overlaps window controls: %+v, reserved width %v", action, button, trailing)
			}
			clickLabel(t, d, action)
			hitByLabel(t, d, discard)
			sched.fireLatest(t)
			if closed != 0 {
				t.Fatal("idle timeout closed a pending conflict dialog")
			}
			hitByLabel(t, d, discard)
			manual := 0
			w.requestClose(func() { manual++ })
			if manual != 1 {
				t.Fatal("conflict blocked a deliberate close with no dirty draft")
			}
			clickLabel(t, d, "取消")
			sched.fireLatest(t)
			if closed != 1 {
				t.Fatal("idle timeout did not resume after dismissal")
			}
			if b, err := os.ReadFile(filepath.Join(dir, "AGENTS.md")); err != nil || string(b) != "External" {
				t.Fatalf("lost external edit: %q %v", b, err)
			}
		})
	}
}
