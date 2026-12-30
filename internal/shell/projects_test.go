package shell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/library"
	"github.com/lizhian/vam/internal/projects"
	"github.com/lizhian/vam/internal/skillinstall"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
)

func writeProjectSeed(t testing.TB, dir, file, content string) {
	t.Helper()
	full := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedPiSession(t testing.TB, piDir, name, cwd string) {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"type": "session", "cwd": cwd})
	writeProjectSeed(t, piDir, filepath.Join("sessions", "x", name+".jsonl"), string(header))
}

func setPiSessionTime(t *testing.T, piDir, name string, ts time.Time) {
	t.Helper()
	full := filepath.Join(piDir, "sessions", "x", name+".jsonl")
	if err := os.Chtimes(full, ts, ts); err != nil {
		t.Fatal(err)
	}
}

func assertNoLayoutProblems(t *testing.T, session *headless.Session, context string) {
	t.Helper()
	for _, problem := range headless.CheckLayout(session.Snapshot()) {
		t.Errorf("%s: %+v", context, problem)
	}
}

func hasHitLabel(session *headless.Session, label string) bool {
	for _, hit := range session.Snapshot().Hits {
		if hit.Label == label {
			return true
		}
	}
	return false
}

func hasTextLabel(session *headless.Session, text string) bool {
	for _, lbl := range session.Snapshot().Labels {
		if lbl.Value == text {
			return true
		}
	}
	return false
}

func TestProjectsShowsGlobalDisabledAndHidesExpired(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0o700)
	cfg := projects.Config{Home: filepath.Join(root, "home"), Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi")}
	seedPiSession(t, cfg.Pi, "one", project)

	store := domain.NewMemory()
	store.SetEnabled("开发", "code-review", true)
	store.SetExpired("开发", "tdd", true)
	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	cfg.Instructions = shared
	window := New(store, cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if err = session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "项目技能 开发/code-review") {
		t.Fatal("source with no project additions should start collapsed")
	}
	if err = session.ClickLabel("开发"); err != nil {
		t.Fatal(err)
	}

	found := false
	for _, hit := range session.Snapshot().Hits {
		if hit.Label == "项目技能 开发/tdd" {
			t.Fatal("expired skill shown")
		}
		if hit.Label == "项目技能 开发/code-review" {
			found = true
			if !hit.Disabled || !hit.Checked {
				t.Fatalf("global toggle hit = %+v, want Disabled && Checked", hit)
			}
			track, _ := switchPrimitives(t, session.Driver(), "项目技能 开发/code-review")
			want := gfx.LightTheme().Success.WithAlpha(0.5)
			if track.Color != want {
				t.Fatalf("global skill switch track = %+v, want %+v", track.Color, want)
			}
		}
	}
	if !found {
		t.Fatal("global toggle missing")
	}
	for _, width := range []int{1100, 720} {
		session.Resize(width, 720)
		assertNoLayoutProblems(t, session, "width="+string(rune('0'+width/100)))
	}
}

func TestProjectsNavigationAndExplicitTakeover(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0o700)
	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	lib, _ := instructions.Open(shared)
	lib.Initialize()
	id := lib.Data.Add("Local", "Project instruction")
	lib.Save()
	cfg := projects.Config{Home: filepath.Join(root, "home"), Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi"), Instructions: shared}
	seedPiSession(t, cfg.Pi, "one", project)

	window := New(domain.NewMemory(), cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	for _, label := range []string{"Projects", "选择项目 " + project, "项目指令", "项目片段 Local"} {
		if err = session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(filepath.Join(project, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("unconfirmed write")
	}
	assertNoLayoutProblems(t, session, "takeover-modal")
	if err = session.ClickLabel("取消接管"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("项目片段 Local"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("确认接管"); err != nil {
		t.Fatal(err)
	}
	if err = session.Rest(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(project, "AGENTS.md")); string(data) != "Project instruction\n" {
		t.Fatalf("output %q, id %s", data, id)
	}
	track, _ := switchPrimitives(t, session.Driver(), "项目片段 Local")
	if want := gfx.LightTheme().Success; track.Color != want {
		t.Fatalf("project snippet switch track = %+v, want %+v", track.Color, want)
	}
	assertNoLayoutProblems(t, session, "takeover-done")
}

func TestProjectsLeftListFilterSearchAndSort(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")

	alpha := filepath.Join(home, "Documents", "alpha")
	beta := filepath.Join(home, "Documents", "beta")
	scratch := filepath.Join(home, ".t3", "scratch", "tmp-work")
	wtConfigured := filepath.Join(home, ".codex", "worktrees", "wt-configured")
	for _, dir := range []string{home, alpha, beta, scratch, wtConfigured} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	lib, _ := instructions.Open(shared)
	lib.Initialize()
	snipID := lib.Data.Add("Rule", "Rule body")
	lib.Save()

	cfg := projects.Config{Home: home, Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi"), Instructions: shared}
	t1 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(10 * time.Minute)
	seedPiSession(t, cfg.Pi, "1", home)
	seedPiSession(t, cfg.Pi, "2", alpha)
	seedPiSession(t, cfg.Pi, "3", beta)
	seedPiSession(t, cfg.Pi, "4", scratch)
	seedPiSession(t, cfg.Pi, "5", wtConfigured)
	setPiSessionTime(t, cfg.Pi, "1", t3)
	setPiSessionTime(t, cfg.Pi, "2", t1)
	setPiSessionTime(t, cfg.Pi, "3", t2)
	setPiSessionTime(t, cfg.Pi, "4", t3)
	setPiSessionTime(t, cfg.Pi, "5", t3)

	m, err := projects.Open(cfg, domain.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	obs, err := m.Observe(wtConfigured)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.TakeoverSnippet(wtConfigured, obs, snipID); err != nil {
		t.Fatal(err)
	}

	window := New(domain.NewMemory(), cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if err = session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}

	// Default 常用 hides dot-dir scratch and home, keeps non-low-priority sorted by recency desc above configured low-priority wt.
	if hasHitLabel(session, "选择项目 "+scratch) || hasHitLabel(session, "选择项目 "+home) {
		t.Fatal("low-priority unconfigured projects should be hidden in 常用")
	}
	betaHit := hitBounds(t, session.Driver(), "选择项目 "+beta)
	alphaHit := hitBounds(t, session.Driver(), "选择项目 "+alpha)
	wtHit := hitBounds(t, session.Driver(), "选择项目 "+wtConfigured)
	if betaHit.Y >= alphaHit.Y {
		t.Fatalf("newer beta Y=%v should be above older alpha Y=%v", betaHit.Y, alphaHit.Y)
	}
	if alphaHit.Y >= wtHit.Y {
		t.Fatalf("non-low-priority alpha Y=%v should be above low-priority configured wt Y=%v", alphaHit.Y, wtHit.Y)
	}

	// Search matches across all discovered projects even in 常用.
	if err = session.ClickLabel("搜索项目"); err != nil {
		t.Fatal(err)
	}
	if err = session.Driver().Type("tmp-work"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+scratch) {
		t.Fatal("search did not match low-priority scratch project")
	}

	// Clear search and test 已配置 / 全部.
	clickLabel(t, session.Driver(), "搜索项目")
	for range len("tmp-work") {
		if err = session.Driver().Key(gfx.KeyBackspace, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err = session.ClickLabel("项目筛选 已配置"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+wtConfigured) || hasHitLabel(session, "选择项目 "+alpha) {
		t.Fatal("已配置 filter did not narrow to configured project only")
	}
	if err = session.ClickLabel("项目筛选 全部"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+scratch) || !hasHitLabel(session, "选择项目 "+home) {
		t.Fatal("全部 filter should show all discovered projects")
	}
	assertNoLayoutProblems(t, session, "left-filter-all")
}

func TestProjectsSkillsGroupingFilterAndPreview(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	os.Mkdir(project, 0o700)

	skillsDir := filepath.Join(root, "skills")
	writeProjectSeed(t, skillsDir, filepath.Join("alpha@one", "s-one", "SKILL.md"), "---\nname: Skill One\ndescription: First test skill.\n---\n\n# Heading One\n\nBody of skill one.\n")
	writeProjectSeed(t, skillsDir, filepath.Join("alpha@one", "s-two", "SKILL.md"), "---\nname: Skill Two\ndescription: Second test skill.\n---\n\n# Heading Two\n\nBody of skill two.\n")
	writeProjectSeed(t, skillsDir, filepath.Join("beta@two", "b-skill", "SKILL.md"), "# Beta Skill\n\nBeta body.\n")

	store, err := library.New(library.Config{
		Root:       skillsDir,
		Tmp:        filepath.Join(root, "tmp"),
		DBPath:     filepath.Join(root, "index.db"),
		EnabledDir: filepath.Join(root, "global"),
		Installer:  skillinstall.Npx{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	cfg := projects.Config{Home: filepath.Join(root, "home"), Root: filepath.Join(root, "data"), Skills: skillsDir, Pi: filepath.Join(root, "pi"), Instructions: shared}
	seedPiSession(t, cfg.Pi, "one", project)

	window := New(store, cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if err = session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}

	// Both source groups start collapsed.
	if hasHitLabel(session, "项目技能 alpha@one/s-one") {
		t.Fatal("s-one visible before expanding alpha/one")
	}
	if err = session.ClickLabel("全部展开"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "项目技能 alpha@one/s-one") || !hasHitLabel(session, "项目技能 beta@two/b-skill") {
		t.Fatal("全部展开 did not reveal skills")
	}
	if err = session.ClickLabel("全部收起"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "项目技能 alpha@one/s-one") {
		t.Fatal("全部收起 did not collapse skills")
	}

	// Expand alpha/one and enable s-one.
	if err = session.ClickLabel("alpha/one"); err != nil {
		t.Fatal(err)
	}
	var ids []gfx.ID
	labels := []string{"alpha/one", "查看技能 alpha/one/s-one", "项目技能 alpha@one/s-one"}
	for _, label := range labels {
		id := hitByLabel(t, session.Driver(), label).ID
		if id.IsZero() || slices.Contains(ids, id) {
			t.Fatalf("invalid or shared identity for %q", label)
		}
		ids = append(ids, id)
	}
	if err = session.ClickLabel("项目技能 alpha@one/s-one"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("状态筛选 项目追加"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "项目技能 alpha@one/s-one") || hasHitLabel(session, "项目技能 alpha@one/s-two") {
		t.Fatal("项目追加 filter did not narrow to s-one only")
	}
	if err = session.ClickLabel("状态筛选 全部"); err != nil {
		t.Fatal(err)
	}

	// Open bottom markdown preview, switch skill, then close preview.
	if err = session.ClickLabel("查看技能 alpha/one/s-one"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "关闭预览") || !hasTextLabel(session, "Body of skill one.") {
		t.Fatal("markdown preview did not open for s-one")
	}
	if !hasTextLabel(session, "追加") || !hasTextLabel(session, "alpha/one · 项目追加") {
		t.Fatal("row badge and preview should both show a project addition")
	}
	assertNoLayoutProblems(t, session, "skills-preview-open")
	session.Resize(720, 720)
	assertNoLayoutProblems(t, session, "skills-preview-720")
	session.Resize(1100, 720)

	if err = session.ClickLabel("查看技能 alpha/one/s-two"); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "Body of skill two.") || hasTextLabel(session, "Body of skill one.") {
		t.Fatal("markdown preview did not switch to s-two")
	}
	writeProjectSeed(t, skillsDir, filepath.Join("alpha@one", "s-two", "SKILL.md"), "Updated body.")
	if err = session.ClickLabel("刷新项目"); err != nil {
		t.Fatal(err)
	}
	for i, label := range labels {
		if got := hitByLabel(t, session.Driver(), label).ID; got != ids[i] {
			t.Errorf("refresh changed identity of %s", label)
		}
	}
	if !hasTextLabel(session, "Updated body.") || hasTextLabel(session, "Body of skill two.") {
		t.Error("refresh left the old document in the preview")
	}
	if err := store.SetExpired("alpha@one", "s-two", true); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("同步项目"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "关闭预览") || hasTextLabel(session, "Updated body.") || hasTextLabel(session, "Body of skill two.") {
		t.Error("expired skill still in preview")
	}
	if err = session.ClickLabel("查看技能 alpha/one/s-one"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("关闭预览"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "关闭预览") || hasTextLabel(session, "Body of skill one.") {
		t.Fatal("preview did not close")
	}
	if err = session.ClickLabel("打开项目目录"); err != nil {
		t.Fatal(err)
	}
	settle(t, session.Driver(), func() bool {
		got, ok := session.Driver().LastRevealedPath()
		return ok && got == project
	})
}

func TestProjectsInstructionsStatusRetainedAndLayout(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	writeProjectSeed(t, project, "AGENTS.md", "# Existing Rule\n")

	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	lib, _ := instructions.Open(shared)
	lib.Initialize()
	snipID := lib.Data.Add("Shared", "# Shared Body")
	lib.Save()

	cfg := projects.Config{Home: filepath.Join(root, "home"), Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi"), Instructions: shared}
	seedPiSession(t, cfg.Pi, "one", project)

	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	obs, err := m.Observe(project)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.TakeoverSnippet(project, obs, snipID); err != nil {
		t.Fatal(err)
	}
	// Simulate external modification after takeover.
	writeProjectSeed(t, project, "AGENTS.md", "# Edited Externally\n")

	window := New(domain.NewMemory(), cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if err = session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("项目指令"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "处理项目外部修改") || !hasHitLabel(session, "重试项目更新") {
		t.Fatal("expected external edit & retry banners when paused")
	}
	for _, width := range []int{1100, 720} {
		session.Resize(width, 720)
		assertNoLayoutProblems(t, session, "paused-width")
	}

	// Resolve keeping external content, then preview retained item and check dark theme layout.
	if err = session.ClickLabel("处理项目外部修改"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("保留外部内容后重新生成"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "处理项目外部修改") || hasHitLabel(session, "重试项目更新") {
		t.Fatal("banners should disappear after resolving external edit")
	}
	if !hasTextLabel(session, "本项目保留内容") {
		t.Fatal("retained section missing after resolution")
	}

	// Click first retained item to open markdown preview, then check 720 & 1100 in light and dark themes.
	var retainedLabel string
	for _, hit := range session.Snapshot().Hits {
		if len(hit.Label) > len("查看保留内容 ") && hit.Label[:len("查看保留内容 ")] == "查看保留内容 " {
			retainedLabel = hit.Label
			break
		}
	}
	if retainedLabel == "" {
		t.Fatal("missing retained row hit")
	}
	if err = session.ClickLabel(retainedLabel); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "关闭预览") {
		t.Fatal("preview did not open for retained item")
	}

	for _, themeAction := range []string{"light", "dark"} {
		if themeAction == "dark" {
			if err = session.ClickLabel(window.nav.Theme.Label()); err != nil {
				t.Fatal(err)
			}
		}
		for _, width := range []int{1100, 720} {
			session.Resize(width, 720)
			assertNoLayoutProblems(t, session, themeAction)
		}
	}
}

func TestProjectPreviewStaysWithItsOwnerDuringAutomaticSelection(t *testing.T) {
	root := t.TempDir()
	project, other := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeProjectSeed(t, project, "AGENTS.md", "Private to A.")
	writeProjectSeed(t, other, "AGENTS.md", "Private to B.")
	cfg := projects.Config{Root: filepath.Join(root, "data"), Pi: filepath.Join(root, "pi"),
		Instructions: instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}}
	seedPiSession(t, cfg.Pi, "a", project)
	seedPiSession(t, cfg.Pi, "b", other)
	lib, err := instructions.Open(cfg.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Initialize(); err != nil {
		t.Fatal(err)
	}
	lib.Data.Add("Shared", "Shared body")
	if err := lib.Save(); err != nil {
		t.Fatal(err)
	}
	window := New(domain.NewMemory(), cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, label := range []string{"Projects", "选择项目 " + project, "项目指令", "项目片段 Shared", "确认接管", "查看保留内容 原有指令"} {
		if err = session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if !hasTextLabel(session, "Private to A.") {
		t.Fatal("retained preview did not open")
	}
	if err := os.Rename(project, project+"-offline"); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("刷新项目"); err != nil {
		t.Fatal(err)
	}
	if !hitByLabel(t, session.Driver(), "选择项目 "+other).Selected {
		t.Fatal("remaining project not selected")
	}
	if hasHitLabel(session, "关闭预览") || hasTextLabel(session, "Private to A.") {
		t.Fatal("retained preview leaked into a different project")
	}
}

func seedShellWorktree(t *testing.T, mainRepo, wtDir, wtName, headContent string) {
	t.Helper()
	writeProjectSeed(t, mainRepo, filepath.Join(".git", "config"), "[core]\n\tbare = false\n")
	writeProjectSeed(t, mainRepo, filepath.Join(".git", "worktrees", wtName, "commondir"), "../..\n")
	writeProjectSeed(t, mainRepo, filepath.Join(".git", "worktrees", wtName, "HEAD"), headContent)
	writeProjectSeed(t, wtDir, ".git", "gitdir: "+filepath.Join(mainRepo, ".git", "worktrees", wtName)+"\n")
}

func TestProjectsWorktreeTreeGroupingAndLayout(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")

	alpha := filepath.Join(home, "Documents", "alpha")
	zeta := filepath.Join(home, "Documents", "zeta") // NOT seeded directly; must be synthesized.
	wtBranch := filepath.Join(home, ".t3", "worktrees", "zeta", "t3-hash-1")
	wtDetached := filepath.Join(home, ".t3", "worktrees", "zeta", "t3-hash-2")
	if err := os.MkdirAll(alpha, 0o700); err != nil {
		t.Fatal(err)
	}
	seedShellWorktree(t, zeta, wtBranch, "wt-1", "ref: refs/heads/feat/worktree-tree\n")
	seedShellWorktree(t, zeta, wtDetached, "wt-2", "0123456789abcdef0123456789abcdef01234567\n")

	skillsDir := filepath.Join(root, "skills")
	writeProjectSeed(t, skillsDir, filepath.Join("alpha@one", "s-one", "SKILL.md"), "# Skill One\n\nBody.\n")
	store, err := library.New(library.Config{
		Root:       skillsDir,
		Tmp:        filepath.Join(root, "tmp"),
		DBPath:     filepath.Join(root, "index.db"),
		EnabledDir: filepath.Join(root, "global"),
		Installer:  skillinstall.Npx{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	cfg := projects.Config{Home: home, Root: filepath.Join(root, "data"), Skills: skillsDir, Pi: filepath.Join(root, "pi"), Instructions: shared}
	t1 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(10 * time.Minute)
	t4 := t1.Add(15 * time.Minute)
	seedPiSession(t, cfg.Pi, "alpha", alpha)
	seedPiSession(t, cfg.Pi, "wt-1", wtBranch)
	seedPiSession(t, cfg.Pi, "wt-2", wtDetached)
	setPiSessionTime(t, cfg.Pi, "alpha", t3)
	setPiSessionTime(t, cfg.Pi, "wt-1", t2)
	setPiSessionTime(t, cfg.Pi, "wt-2", t1)

	window := New(store, cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if err = session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}

	// Synthesized parent zeta is older than alpha (t2 < t3) and starts collapsed with count "2".
	if !hasHitLabel(session, "选择项目 "+zeta) || !hasHitLabel(session, "展开工作树 "+zeta) {
		t.Fatal("synthesized main repo parent or expand toggle missing")
	}
	if !hasTextLabel(session, "2") || !hasTextLabel(session, "4") {
		t.Fatal("expected child count label 2 and total count label 4")
	}
	if hasHitLabel(session, "选择项目 "+wtBranch) {
		t.Fatal("unconfigured worktrees should start collapsed")
	}
	if hitBounds(t, session.Driver(), "选择项目 "+alpha).Y >= hitBounds(t, session.Driver(), "选择项目 "+zeta).Y {
		t.Fatal("newer alpha should appear above older zeta")
	}
	assertNoLayoutProblems(t, session, "tree-collapsed")

	// Search matching only child auto-expands collapsed parent and hides non-matching sibling.
	if err = session.ClickLabel("搜索项目"); err != nil {
		t.Fatal(err)
	}
	if err = session.Driver().Type("worktree-tree"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+wtBranch) || hasHitLabel(session, "选择项目 "+wtDetached) {
		t.Fatal("child search should auto-expand parent and show only matching child")
	}

	// Select worktree child and enable a skill; writes only to wtBranch.
	if err = session.ClickLabel("选择项目 " + wtBranch); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("alpha/one"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("项目技能 alpha@one/s-one"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wtBranch, ".agents", "skills", "vam@alpha@one@s-one", "SKILL.md")); err != nil {
		t.Fatalf("worktree skill link missing: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(zeta, ".agents", "skills", "vam@alpha@one@s-one")); !os.IsNotExist(err) {
		t.Fatal("configuring worktree must not modify main repo")
	}

	// Clear search: zeta stays expanded by default (HasConfiguredChild), while alpha (t3) remains above zeta (t2).
	clickLabel(t, session.Driver(), "搜索项目")
	for range len("worktree-tree") {
		if err = session.Driver().Key(gfx.KeyBackspace, 0); err != nil {
			t.Fatal(err)
		}
	}
	if !hasHitLabel(session, "收起工作树 "+zeta) || !hasHitLabel(session, "选择项目 "+wtBranch) || !hasHitLabel(session, "选择项目 "+wtDetached) {
		t.Fatal("parent with configured child should stay expanded after clearing search")
	}
	if !hasTextLabel(session, "feat/worktree-tree") || !hasTextLabel(session, "t3-hash-2") {
		t.Fatal("expected branch title and detached dir fallback")
	}
	if hitBounds(t, session.Driver(), "选择项目 "+alpha).Y >= hitBounds(t, session.Driver(), "选择项目 "+zeta).Y {
		t.Fatal("newer unconfigured alpha should remain above older configured zeta")
	}
	if hitBounds(t, session.Driver(), "选择项目 "+wtBranch).Y >= hitBounds(t, session.Driver(), "选择项目 "+wtDetached).Y {
		t.Fatal("newer worktree wtBranch (t2) should appear above older wtDetached (t1)")
	}
	if hitBounds(t, session.Driver(), "选择项目 "+wtBranch).X <= hitBounds(t, session.Driver(), "选择项目 "+alpha).X {
		t.Fatal("child worktree card should be indented relative to standalone project card")
	}

	// Newer worktree session elevates synthesized parent zeta above alpha after refresh.
	setPiSessionTime(t, cfg.Pi, "wt-1", t4)
	if err = session.ClickLabel("刷新项目"); err != nil {
		t.Fatal(err)
	}
	if hitBounds(t, session.Driver(), "选择项目 "+zeta).Y >= hitBounds(t, session.Driver(), "选择项目 "+alpha).Y {
		t.Fatal("newer worktree recency should elevate parent zeta above alpha")
	}

	// Layout checks with expanded tree across widths & light/dark themes.
	for _, themeAction := range []string{"light", "dark"} {
		if themeAction == "dark" {
			if err = session.ClickLabel(window.nav.Theme.Label()); err != nil {
				t.Fatal(err)
			}
		}
		for _, width := range []int{1100, 720} {
			session.Resize(width, 720)
			assertNoLayoutProblems(t, session, "tree-expanded-"+themeAction)
		}
	}
	if err = session.ClickLabel(window.nav.Theme.Label()); err != nil {
		t.Fatal(err)
	}
	session.Resize(1100, 720)

	// Collapsing parent keeps selected worktree active on right; refresh preserves manual collapse.
	if err = session.ClickLabel("收起工作树 " + zeta); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "选择项目 "+wtBranch) {
		t.Fatal("worktree child should be hidden after collapsing parent")
	}
	if !hasTextLabel(session, "feat/worktree-tree") {
		t.Fatal("right header should keep showing selected worktree title while parent collapsed")
	}
	if err = session.ClickLabel("刷新项目"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "选择项目 "+wtBranch) {
		t.Fatal("refresh reset manual collapse state")
	}

	// Clicking toggle chevron expands parent without changing current selection (wtBranch stays selected).
	if err = session.ClickLabel("展开工作树 " + zeta); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+wtBranch) || !hasTextLabel(session, "feat/worktree-tree") {
		t.Fatal("expanding parent should reveal child and keep selection")
	}
	// Clicking parent card selects zeta without collapsing children.
	if err = session.ClickLabel("选择项目 " + zeta); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+wtBranch) {
		t.Fatal("clicking parent card should not collapse children")
	}

	// 已配置 filter shows parent context + only configured child.
	if err = session.ClickLabel("项目筛选 已配置"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+zeta) || !hasHitLabel(session, "选择项目 "+wtBranch) || hasHitLabel(session, "选择项目 "+wtDetached) || hasHitLabel(session, "选择项目 "+alpha) {
		t.Fatal("已配置 filter should show parent zeta context and only configured child wtBranch")
	}
	assertNoLayoutProblems(t, session, "tree-configured-filter")
}

func TestProjectsSettingsAndTempConversationDirGrouping(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")

	codexRoot := filepath.Join(home, "Documents", "Codex")
	chatA := filepath.Join(codexRoot, "chat-a")
	chatB := filepath.Join(codexRoot, "sub", "chat-b")
	missingRoot := filepath.Join(home, "Documents", "MissingTemp")
	otherRepo := filepath.Join(home, "Documents", "other-repo")
	for _, d := range []string{codexRoot, chatA, chatB, otherRepo} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	skillsDir := filepath.Join(root, "skills")
	writeProjectSeed(t, skillsDir, filepath.Join("alpha@one", "s-one", "SKILL.md"), "# Skill One\n\nBody.\n")
	store, err := library.New(library.Config{
		Root:       skillsDir,
		Tmp:        filepath.Join(root, "tmp"),
		DBPath:     filepath.Join(root, "index.db"),
		EnabledDir: filepath.Join(root, "global"),
		Installer:  skillinstall.Npx{},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	shared := instructions.Config{Root: filepath.Join(root, "shared"), Target: filepath.Join(root, "global", "AGENTS.md")}
	cfg := projects.Config{Home: home, Root: filepath.Join(root, "data"), Skills: skillsDir, Pi: filepath.Join(root, "pi"), Instructions: shared}
	t1 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(10 * time.Minute)
	seedPiSession(t, cfg.Pi, "other", otherRepo)
	seedPiSession(t, cfg.Pi, "chat-a", chatA)
	seedPiSession(t, cfg.Pi, "chat-b", chatB)
	setPiSessionTime(t, cfg.Pi, "other", t2)
	setPiSessionTime(t, cfg.Pi, "chat-a", t3)
	setPiSessionTime(t, cfg.Pi, "chat-b", t1)

	window := New(store, cfg, nil)
	session, err := headless.Open(window.Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if err = session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}

	// Open settings via left pane settings button; verify active highlight and back exit.
	if err = session.ClickLabel("项目设置"); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "Projects 设置") {
		t.Fatal("settings view did not open")
	}
	if !hitByLabel(t, session.Driver(), "项目设置").Selected {
		t.Fatal("settings icon button should report Selected when open")
	}
	if err = session.ClickLabel("返回"); err != nil {
		t.Fatal(err)
	}
	if hasTextLabel(session, "Projects 设置") || hitByLabel(t, session.Driver(), "项目设置").Selected {
		t.Fatal("settings view should close after clicking 返回")
	}

	// Re-open settings; clicking the already-selected project card in the left list also exits settings.
	if err = session.ClickLabel("项目设置"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("选择项目 " + chatA); err != nil {
		t.Fatal(err)
	}
	if hasTextLabel(session, "Projects 设置") {
		t.Fatal("clicking selected project card should exit settings view")
	}

	// Open settings again, pick directory via native picker mock, verify auto-filled group name, customize and add.
	if err = session.ClickLabel("项目设置"); err != nil {
		t.Fatal(err)
	}
	if err = session.Driver().QueueOpenDirectory(codexRoot, nil); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("选择目录"); err != nil {
		t.Fatal(err)
	}
	if err = session.Rest(); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "~/Documents/Codex") || !hasTextLabel(session, "Codex") {
		t.Fatalf("expected picked path and auto-filled group name; texts=%v", session.Texts())
	}

	// Replace auto-filled "Codex" with "codex临时对话" and add.
	if err = session.ClickLabel("组名"); err != nil {
		t.Fatal(err)
	}
	for range len("Codex") {
		if err = session.Driver().Key(gfx.KeyBackspace, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err = session.Driver().Type("codex临时对话"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("添加"); err != nil {
		t.Fatal(err)
	}

	// Left list immediately groups chat-a and sub/chat-b under codex临时对话; missing directory can be added with notice.
	if !hasHitLabel(session, "选择项目 "+codexRoot) || !hasHitLabel(session, "展开分组 "+codexRoot) {
		t.Fatal("configured temp conversation group parent missing in left list")
	}
	if hasHitLabel(session, "选择项目 "+chatA) || hasHitLabel(session, "选择项目 "+chatB) {
		t.Fatal("grouped children should start collapsed")
	}

	if err = session.ClickLabel("组名"); err != nil {
		t.Fatal(err)
	}
	if err = session.Driver().Type("未建目录"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("目录路径"); err != nil {
		t.Fatal(err)
	}
	if err = session.Driver().Type(missingRoot); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("添加"); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "目录不存在") {
		t.Fatal("expected 目录不存在 badge for missing configured directory")
	}
	if hasHitLabel(session, "选择项目 "+missingRoot) {
		t.Fatal("missing directory should remain hidden in projects list")
	}

	// Layout checks in Settings view at 1100 and 720 across light & dark themes.
	for _, themeAction := range []string{"light", "dark"} {
		if themeAction == "dark" {
			if err = session.ClickLabel(window.nav.Theme.Label()); err != nil {
				t.Fatal(err)
			}
		}
		for _, width := range []int{1100, 720} {
			session.Resize(width, 720)
			assertNoLayoutProblems(t, session, "settings-"+themeAction)
		}
	}
	if err = session.ClickLabel(window.nav.Theme.Label()); err != nil {
		t.Fatal(err)
	}
	session.Resize(1100, 720)

	// Expand group, select parent to see group name in right header and configure a skill on the root.
	if err = session.ClickLabel("展开分组 " + codexRoot); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+chatA) || !hasHitLabel(session, "选择项目 "+chatB) {
		t.Fatal("expanding temp dir group should show children")
	}
	if !hasTextLabel(session, "chat-a") || !hasTextLabel(session, "sub/chat-b") {
		t.Fatal("expected relative path child labels")
	}
	if err = session.ClickLabel("选择项目 " + codexRoot); err != nil {
		t.Fatal(err)
	}
	if hasTextLabel(session, "Projects 设置") {
		t.Fatal("selecting temp dir parent should exit settings view")
	}
	if !hasTextLabel(session, "codex临时对话") {
		t.Fatal("right header should show temp group name")
	}
	if err = session.ClickLabel("alpha/one"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("项目技能 alpha@one/s-one"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(codexRoot, ".agents", "skills", "vam@alpha@one@s-one", "SKILL.md")); err != nil {
		t.Fatalf("root skill symlink missing: %v", err)
	}

	// Select child chat-a and configure skill on it too, then verify layout at 1100 & 720.
	if err = session.ClickLabel("选择项目 " + chatA); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "chat-a") {
		t.Fatal("right header should show selected child title")
	}
	if err = session.ClickLabel("alpha/one"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("项目技能 alpha@one/s-one"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(chatA, ".agents", "skills", "vam@alpha@one@s-one", "SKILL.md")); err != nil {
		t.Fatalf("child skill symlink missing: %v", err)
	}
	for _, width := range []int{1100, 720} {
		session.Resize(width, 720)
		assertNoLayoutProblems(t, session, "grouped-projects")
	}
	session.Resize(1100, 720)

	// Edit existing rule in settings and verify updated title in list, then delete rule and verify existing skills stay intact.
	if err = session.ClickLabel("项目设置"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("编辑临时对话目录 codex临时对话"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("组名"); err != nil {
		t.Fatal(err)
	}
	for range len("codex临时对话") {
		if err = session.Driver().Key(gfx.KeyBackspace, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err = session.Driver().Type("Codex 会话"); err != nil {
		t.Fatal(err)
	}
	if err = session.ClickLabel("保存修改"); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "Codex 会话") {
		t.Fatal("updated group name not shown")
	}

	if err = session.ClickLabel("删除临时对话目录 Codex 会话"); err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(session, "选择项目 "+chatA) || !hasHitLabel(session, "选择项目 "+chatB) {
		t.Fatal("deleting rule should restore ungrouped projects in left list")
	}
	if _, err := os.Stat(filepath.Join(chatA, ".agents", "skills", "vam@alpha@one@s-one", "SKILL.md")); err != nil {
		t.Fatalf("child skill symlink should persist after rule deletion: %v", err)
	}
	if _, err := os.Stat(filepath.Join(codexRoot, ".agents", "skills", "vam@alpha@one@s-one", "SKILL.md")); err != nil {
		t.Fatalf("root skill symlink should persist after rule deletion: %v", err)
	}
}

func TestSourceMutationReconcilesProjectWithoutOpeningProjects(t *testing.T) {
	for _, action := range []string{"update", "remove"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "project")
			writeProjectSeed(t, project, "existing", "")
			cfg := projects.Config{Root: filepath.Join(root, "projects"), Skills: filepath.Join(root, "skills")}
			// The remote fixture no longer contains this skill.
			writeProjectSeed(t, cfg.Skills, "owner@repo/gone/SKILL.md", "# Gone")
			lib, err := library.New(library.Config{
				Root: cfg.Skills, EnabledDir: filepath.Join(root, "global"),
				Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index"),
				Installer: stubInstaller{},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer lib.Close()
			manager, err := projects.Open(cfg, lib)
			if err != nil {
				t.Fatal(err)
			}
			if err := manager.SetSkill(project, "owner@repo", "gone", true); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(project, ".agents", "skills", "vam@owner@repo@gone")
			window := New(lib, cfg, nil)
			session, err := headless.Open(window.Config(), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			driver := session.Driver()
			if _, err := os.Stat(link); err != nil {
				t.Fatal(err)
			}
			if action == "update" {
				row := labelBounds(t, driver, "owner/repo")
				if err := driver.Move(row.X+row.Width/2, row.Y+row.Height/2); err != nil {
					t.Fatal(err)
				}
				clickLabel(t, driver, "更新来源 owner/repo")
				settle(t, driver, func() bool { return drawn(t, driver, "1 个来源已更新") })
			} else {
				clickLabel(t, driver, "删除来源")
				clickLabel(t, driver, "确认删除")
			}
			if err := driver.Pump(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(link); !os.IsNotExist(err) {
				t.Errorf("stale project link after %s: %v", action, err)
			}
			reopened, err := projects.Open(cfg, lib)
			if err != nil {
				t.Fatal(err)
			}
			if got := reopened.Summary(project).Skills; got != 0 {
				t.Errorf("persisted %d obsolete selections after %s", got, action)
			}
		})
	}
}

func TestProjectToggleDoesNotRewriteUnrelatedProjects(t *testing.T) {
	root := t.TempDir()
	first, other := filepath.Join(root, "one"), filepath.Join(root, "two")
	cfg := projects.Config{Root: filepath.Join(root, "config"), Skills: filepath.Join(root, "skills"), Pi: filepath.Join(root, "pi")}
	for _, project := range []string{first, other} {
		writeProjectSeed(t, project, "marker", "")
	}
	seedPiSession(t, cfg.Pi, "local", first)
	writeProjectSeed(t, cfg.Skills, "owner@repo/a/SKILL.md", "# A")
	lib, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "db"), Installer: stubInstaller{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	manager, err := projects.Open(cfg, lib)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SetSkill(other, "owner@repo", "a", true); err != nil {
		t.Fatal(err)
	}
	observed, err := manager.Observe(first)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Takeover(first, observed); err != nil {
		t.Fatal(err)
	}
	writeProjectSeed(t, first, "AGENTS.md", "external")
	session, err := headless.Open(New(lib, cfg, nil).Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	link := filepath.Join(".agents", "skills", "vam@owner@repo@a")
	if err := os.Remove(filepath.Join(other, link)); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"Projects", "全部展开", "项目技能 owner@repo/a"} {
		if err := session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(first, link)); err != nil {
		t.Fatal("selection did not take effect", err)
	}
	if _, err := os.Lstat(filepath.Join(other, link)); !os.IsNotExist(err) {
		t.Error("a local toggle wrote to an unrelated project")
	}
	if !hasHitLabel(session, "重试项目更新") || !hasHitLabel(session, "处理项目外部修改") {
		t.Fatal("skill toggle hid an unresolved instruction error")
	}
	if err := session.ClickLabel("重试项目更新"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(other, link)); !os.IsNotExist(err) {
		t.Error("retry wrote to an unrelated project")
	}
	// The conflict banner can be used from either tab.
	for _, label := range []string{"处理项目外部修改", "丢弃项目外部修改"} {
		if err := session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if hasHitLabel(session, "重试项目更新") || hasHitLabel(session, "处理项目外部修改") {
		t.Fatal("resolved the conflict from the skills tab but kept its stale error")
	}
	if err := os.Remove(filepath.Join(first, link)); err != nil {
		t.Fatal(err)
	}
	writeProjectSeed(t, first, link, "user file")
	writeProjectSeed(t, first, "AGENTS.md", "external again")
	if err := session.ClickLabel("同步项目"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(other, link)); err != nil {
		t.Fatal("explicit sync did not repair the link", err)
	}
	for _, label := range []string{"处理项目外部修改", "丢弃项目外部修改"} {
		if err := session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if !hasHitLabel(session, "重试项目更新") || hasHitLabel(session, "处理项目外部修改") {
		t.Fatal("resolving instructions also dismissed the skill conflict")
	}
	if err := os.Remove(filepath.Join(first, link)); err != nil {
		t.Fatal(err)
	}
	if err := session.ClickLabel("重试项目更新"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "重试项目更新") {
		t.Fatal("retry did not clear the repaired skill conflict")
	}

	// An externally removed link is discovered on entry without a failed
	// sync result. It must still have a targeted retry.
	if err := session.ClickLabel("Skills"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{first, other} {
		if err := os.Remove(filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "追加未生效") || !hasHitLabel(session, "重试项目更新") {
		t.Fatal("a pending link discovered on entry needs a project retry")
	}
	if err := session.ClickLabel("重试项目更新"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(first, link)); err != nil {
		t.Fatalf("retry did not repair the selected project: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(other, link)); !os.IsNotExist(err) {
		t.Fatal("retry touched another project")
	}
	if hasHitLabel(session, "重试项目更新") || hasTextLabel(session, "追加未生效") {
		t.Fatal("retry left stale state")
	}

}

func TestProjectSkillRetrySurvivesUnavailableInstructions(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	cfg := projects.Config{Root: filepath.Join(root, "config"), Skills: filepath.Join(root, "skills"), Pi: filepath.Join(root, "pi"), Instructions: instructions.Config{Root: filepath.Join(root, "shared")}}
	seedPiSession(t, cfg.Pi, "one", project)
	writeProjectSeed(t, project, "keep", "local")
	writeProjectSeed(t, cfg.Skills, filepath.Join("a@b", "tdd", "SKILL.md"), "hello")
	store, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index.db"), Installer: stubInstaller{}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := headless.Open(New(store, cfg, nil).Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	const toggle = "项目技能 a@b/tdd"
	for _, label := range []string{"Projects", "a/b", toggle, "Skills"} {
		if err := session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(project, ".agents", "skills", "vam@a@b@tdd")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	writeProjectSeed(t, cfg.Instructions.Root, "library.json", "{")
	if err := session.ClickLabel("Projects"); err != nil {
		t.Fatal(err)
	}
	if !hasTextLabel(session, "追加未生效") || !hasHitLabel(session, "重试项目更新") || !hasHitLabel(session, toggle) {
		t.Fatal("unreadable shared instructions hid a pending project skill")
	}
	assertNoLayoutProblems(t, session, "project-partial-load")
	if err := session.ClickLabel("项目指令"); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "搜索项目内容") || !hasHitLabel(session, "项目技能") {
		t.Fatal("failed tab leaked actions or blocked navigation")
	}
	for _, label := range []string{"项目技能", "重试项目更新"} {
		if err := session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(link); err != nil {
		t.Fatal("could not independently retry a skill", err)
	}
	if err := session.ClickLabel(toggle); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("could not cancel project skill", err)
	}
	if b, err := os.ReadFile(filepath.Join(cfg.Instructions.Root, "library.json")); err != nil || string(b) != "{" {
		t.Fatalf("modified shared data: %q %v", b, err)
	}
}

func TestCancelPendingSkillAdditionPreservesConflictAndDoesNotAutoEnable(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "repo")
	cfg := projects.Config{Root: filepath.Join(root, "config"), Skills: filepath.Join(root, "skills"), Pi: filepath.Join(root, "pi")}
	seedPiSession(t, cfg.Pi, "one", project)
	writeProjectSeed(t, cfg.Skills, filepath.Join("a@b", "tdd", "SKILL.md"), "hello")
	rel := filepath.Join(".agents", "skills", "vam@a@b@tdd")
	link := filepath.Join(project, rel)
	writeProjectSeed(t, project, rel, "mine")
	store, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "index.db"), Installer: stubInstaller{}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := headless.Open(New(store, cfg, nil).Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	const toggle = "项目技能 a@b/tdd"
	for _, label := range []string{"Projects", "a/b", toggle, "状态筛选 项目追加"} {
		if err := session.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	if !hasHitLabel(session, "重试项目更新") || !hasTextLabel(session, "追加未生效") || !hitByLabel(t, session.Driver(), toggle).Checked {
		t.Error("pending choice did not show its saved state and retry action")
	}
	if err := session.ClickLabel(toggle); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, toggle) {
		t.Error("cancelled choice still appears among additions")
	}
	if b, err := os.ReadFile(link); err != nil || string(b) != "mine" {
		t.Fatalf("lost foreign entry: %q %v", b, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	reopened, err := projects.Open(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Sync()[project].Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("cancelled choice enabled after restart: %v", err)
	}
}

func BenchmarkProjectsPaint(b *testing.B) {
	for _, state := range []string{"ready", "expanded", "instructions", "conflict", "discovery-error", "search", "confirm", "settings", "directory-edit"} {
		b.Run(state, func(b *testing.B) {
			root := b.TempDir()
			path := filepath.Join(root, "project")
			cfg := projects.Config{Home: root, Root: filepath.Join(root, "config"), Pi: filepath.Join(root, "pi")}
			seedPiSession(b, cfg.Pi, "work", path)
			writeProjectSeed(b, path, "AGENTS.md", "original")
			switch state {
			case "settings", "directory-edit":
				m, err := projects.Open(cfg, nil)
				if err != nil {
					b.Fatal(err)
				}
				for _, rule := range []projects.TempConversationDir{
					{Name: "Available", Path: path}, {Name: "Missing", Path: filepath.Join(root, "missing")},
				} {
					if err := m.SaveTempConversationDir("", rule); err != nil {
						b.Fatal(err)
					}
				}
			case "instructions":
				cfg.Instructions.Root = filepath.Join(root, "library")
				lib, err := instructions.Open(cfg.Instructions)
				if err != nil {
					b.Fatal(err)
				}
				id := lib.Data.Add("example", "active")
				if err := lib.Save(); err != nil {
					b.Fatal(err)
				}
				m, err := projects.Open(cfg, nil)
				if err != nil {
					b.Fatal(err)
				}
				o, err := m.Observe(path)
				if err != nil {
					b.Fatal(err)
				}
				if err := m.TakeoverSnippet(path, o, id); err != nil {
					b.Fatal(err)
				}
			case "conflict", "confirm":
				m, err := projects.Open(cfg, nil)
				if err != nil {
					b.Fatal(err)
				}
				observed, err := m.Observe(path)
				if err != nil {
					b.Fatal(err)
				}
				if err := m.Takeover(path, observed); err != nil {
					b.Fatal(err)
				}
				writeProjectSeed(b, path, "AGENTS.md", strings.Repeat("external 外部内容\n", 128))
			case "discovery-error":
				writeProjectSeed(b, cfg.Pi, "sessions/bad.jsonl", "not JSON")
			}
			window := New(domain.NewMemory(), cfg, nil)
			session, err := headless.Open(window.Config(), nil, headless.Options{})
			if err != nil {
				b.Fatal(err)
			}
			defer session.Close()
			if err := session.ClickLabel("Projects"); err != nil {
				b.Fatal(err)
			}
			if state == "conflict" && !hasHitLabel(session, "处理项目外部修改") {
				b.Fatal("not measuring a conflict")
			}
			switch state {
			case "settings", "directory-edit":
				if err := session.ClickLabel("项目设置"); err != nil {
					b.Fatal(err)
				}
				if !hasTextLabel(session, "目录不存在") {
					b.Fatal("missing settings row")
				}
				if state == "directory-edit" {
					if err := session.ClickLabel("编辑临时对话目录 Available"); err != nil {
						b.Fatal(err)
					}
				}
			case "search":
				for _, input := range []struct{ label, text string }{{"搜索项目", "PROJECT"}, {"搜索项目内容", "TDD"}} {
					if err := session.ClickLabel(input.label); err != nil {
						b.Fatal(err)
					}
					if err := session.Driver().Type(input.text); err != nil {
						b.Fatal(err)
					}
				}
			case "confirm":
				if err := session.ClickLabel("处理项目外部修改"); err != nil {
					b.Fatal(err)
				}
				if !hasHitLabel(session, "丢弃项目外部修改") {
					b.Fatal("confirmation not visible")
				}
			case "instructions":
				if err := session.ClickLabel("项目指令"); err != nil {
					b.Fatal(err)
				}
			case "expanded":
				if err := session.ClickLabel("全部展开"); err != nil {
					b.Fatal(err)
				}
			}
			driver := session.Driver()
			for range 5 {
				window.invalidator.Invalidate()
				if err := driver.Pump(); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				window.invalidator.Invalidate()
				if err := driver.Pump(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestProjectReaderSelectionAndLinkPolicy(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	cfg := projects.Config{Root: filepath.Join(root, "private"), Skills: filepath.Join(root, "skills"), Pi: filepath.Join(root, "pi")}
	writeProjectSeed(t, project, "marker", "")
	seedPiSession(t, cfg.Pi, "one", project)
	writeProjectSeed(t, cfg.Skills, "owner@repo/one/SKILL.md", "[MORE.md](MORE.md) and [external guide](https://example.invalid/docs)\n\n"+strings.Repeat("more text\n\n", 40))
	writeProjectSeed(t, cfg.Skills, "owner@repo/one/MORE.md", "not a project navigation target")
	lib, err := library.New(library.Config{Root: cfg.Skills, Tmp: filepath.Join(root, "tmp"), DBPath: filepath.Join(root, "db"), Installer: stubInstaller{}})
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	session, err := headless.Open(New(lib, cfg, nil).Config(), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	driver := session.Driver()
	for _, label := range []string{"Projects", "全部展开", "查看技能 owner/repo/one"} {
		clickLabel(t, driver, label)
	}
	clickLabel(t, driver, "MORE.md")
	if dest, ok := driver.LastOpenedURL(); ok || hasTextLabel(session, "not a project navigation target") {
		t.Fatalf("local file was opened: %q", dest)
	}
	link := hitBounds(t, driver, "external guide")
	y := link.Y + link.Height/2
	if err := driver.Press(link.X+1, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(link.X+link.Width-1, y); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(link.X+link.Width-1, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if dest, ok := driver.LastOpenedURL(); ok {
		t.Fatalf("drag opened a link: %q", dest)
	}
	if handled, err := driver.Shortcut('c'); err != nil || !handled || !strings.Contains(driver.Clipboard(), "guide") {
		t.Fatalf("copy selected text: %q %v", driver.Clipboard(), err)
	}
	clickLabel(t, driver, "external guide")
	if dest, ok := driver.LastOpenedURL(); !ok || dest != "https://example.invalid/docs" {
		t.Fatalf("external link: %q", dest)
	}
	if err := driver.Scroll(gfx.ScrollEvent{X: link.X + 2, Y: y, DeltaY: 1000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if hasHitLabel(session, "external guide") {
		t.Fatal("project preview did not scroll")
	}
	clickLabel(t, driver, "关闭预览")
	if handled, err := driver.Shortcut('c'); err != nil || handled {
		t.Fatal("closed preview handled copy", err)
	}
}
