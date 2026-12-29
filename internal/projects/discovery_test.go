package projects_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lizhian/vam/internal/projects"
	_ "modernc.org/sqlite"
)

func seedCodexJSONL(t *testing.T, codexDir, rel, cwd string, ts time.Time) {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"type":    "session_meta",
		"payload": map[string]string{"cwd": cwd},
	})
	if err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(codexDir, rel)
	put(t, full, string(line)+"\n")
	if err := os.Chtimes(full, ts, ts); err != nil {
		t.Fatal(err)
	}
}

func seedPiWithTime(t *testing.T, piDir, name, cwd string, ts time.Time) {
	t.Helper()
	header, err := json.Marshal(map[string]string{"type": "session", "cwd": cwd})
	if err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(piDir, "sessions", "s", name+".jsonl")
	put(t, full, string(header)+"\n")
	if err := os.Chtimes(full, ts, ts); err != nil {
		t.Fatal(err)
	}
}

func createSQLiteThreads(t *testing.T, dbPath, schema string, inserts ...func(*sql.DB) error) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	for _, fn := range inserts {
		if err := fn(db); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiscoverRecencyCodexSQLitePriorityAndFallbacks(t *testing.T) {
	root := t.TempDir()
	projRecency := filepath.Join(root, "proj-recency")
	projJSONLFallback := filepath.Join(root, "proj-jsonl-fallback")
	projGlobalOnly := filepath.Join(root, "proj-global-only")
	projPiWinner := filepath.Join(root, "proj-pi-winner")
	for _, d := range []string{projRecency, projJSONLFallback, projGlobalOnly, projPiWinner} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	t1 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Minute)
	t3 := t1.Add(20 * time.Minute)
	t4 := t1.Add(30 * time.Minute)

	cfg := projects.Config{
		Root:  filepath.Join(root, "data"),
		Codex: filepath.Join(root, "codex"),
		Pi:    filepath.Join(root, "pi"),
	}
	state, _ := json.Marshal(map[string]any{
		"electron-saved-workspace-roots": []string{projGlobalOnly},
	})
	put(t, filepath.Join(cfg.Codex, ".codex-global-state.json"), string(state))

	// SQLite has recency_at (t2) and newer updated_at (t3); JSONL has even newer mtime (t4).
	// recency_at must win over both updated_at and Codex JSONL mtime.
	createSQLiteThreads(t, filepath.Join(cfg.Codex, "state_5.sqlite"),
		`CREATE TABLE threads (id TEXT PRIMARY KEY, cwd TEXT NOT NULL, recency_at INTEGER NOT NULL DEFAULT 0, recency_at_ms INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, updated_at_ms INTEGER NOT NULL DEFAULT 0);`,
		func(db *sql.DB) error {
			_, err := db.Exec(`INSERT INTO threads (id, cwd, recency_at, recency_at_ms, updated_at, updated_at_ms) VALUES (?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?)`,
				"1", projRecency, t2.Unix(), 0, t3.Unix(), t3.UnixMilli(),
				"2", projPiWinner, t1.Unix(), t1.UnixMilli(), t1.Unix(), t1.UnixMilli(),
			)
			return err
		},
	)
	seedCodexJSONL(t, cfg.Codex, filepath.Join("sessions", "r.jsonl"), projRecency, t4)
	seedCodexJSONL(t, cfg.Codex, filepath.Join("archived_sessions", "f.jsonl"), projJSONLFallback, t2)

	// Pi has multiple sessions for projPiWinner (t1, t3) and an older session for projRecency (t1).
	seedPiWithTime(t, cfg.Pi, "p1", projPiWinner, t1)
	seedPiWithTime(t, cfg.Pi, "p2", projPiWinner, t3)
	seedPiWithTime(t, cfg.Pi, "r1", projRecency, t1)

	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := m.Discover()
	if err != nil {
		t.Fatal(err)
	}

	assertTime := func(path string, want time.Time) {
		t.Helper()
		p, ok := findDiscovered(t, list, path)
		if !ok {
			t.Fatalf("missing project %s", path)
		}
		if !p.LastActive.Equal(want) {
			t.Fatalf("%s LastActive = %v, want %v", path, p.LastActive, want)
		}
	}
	assertTime(projRecency, t2)
	assertTime(projJSONLFallback, t2)
	assertTime(projPiWinner, t3)
	assertTime(projGlobalOnly, time.Time{})
}

func TestDiscoverRecencyLegacySQLiteSchemas(t *testing.T) {
	t.Run("updated_at_only", func(t *testing.T) {
		root := t.TempDir()
		proj := filepath.Join(root, "repo")
		if err := os.MkdirAll(proj, 0o700); err != nil {
			t.Fatal(err)
		}
		ts := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
		cfg := projects.Config{Root: filepath.Join(root, "data"), Codex: filepath.Join(root, "codex")}
		createSQLiteThreads(t, filepath.Join(cfg.Codex, "state_5.sqlite"),
			`CREATE TABLE threads (id TEXT PRIMARY KEY, cwd TEXT NOT NULL, updated_at INTEGER NOT NULL);`,
			func(db *sql.DB) error {
				_, err := db.Exec(`INSERT INTO threads (id, cwd, updated_at) VALUES ('1', ?, ?)`, proj, ts.Unix())
				return err
			},
		)
		m, err := projects.Open(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		list, err := m.Discover()
		if err != nil {
			t.Fatal(err)
		}
		p, ok := findDiscovered(t, list, proj)
		if !ok || !p.LastActive.Equal(ts) {
			t.Fatalf("got %+v (ok=%v), want LastActive=%v", p, ok, ts)
		}
	})

	t.Run("cwd_only_falls_back_to_jsonl_mtime", func(t *testing.T) {
		root := t.TempDir()
		proj := filepath.Join(root, "repo")
		if err := os.MkdirAll(proj, 0o700); err != nil {
			t.Fatal(err)
		}
		ts := time.Date(2026, 11, 21, 9, 30, 0, 0, time.UTC)
		cfg := projects.Config{Root: filepath.Join(root, "data"), Codex: filepath.Join(root, "codex")}
		createSQLiteThreads(t, filepath.Join(cfg.Codex, "state_5.sqlite"),
			`CREATE TABLE threads (id TEXT PRIMARY KEY, cwd TEXT NOT NULL);`,
			func(db *sql.DB) error {
				_, err := db.Exec(`INSERT INTO threads (id, cwd) VALUES ('1', ?)`, proj)
				return err
			},
		)
		seedCodexJSONL(t, cfg.Codex, filepath.Join("sessions", "s.jsonl"), proj, ts)
		m, err := projects.Open(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		list, err := m.Discover()
		if err != nil {
			t.Fatal(err)
		}
		p, ok := findDiscovered(t, list, proj)
		if !ok || !p.LastActive.Equal(ts) {
			t.Fatalf("got %+v (ok=%v), want LastActive=%v", p, ok, ts)
		}
	})
}

func TestDiscoverTemporaryConversationDirsGroupingAndPriority(t *testing.T) {
	root := t.TempDir()
	outer := filepath.Join(root, "Docs")
	codexRoot := filepath.Join(outer, "Codex")
	emptyRoot := filepath.Join(root, "EmptyTemp")
	missingRoot := filepath.Join(root, "MissingTemp")

	directChild := filepath.Join(codexRoot, "chat-a")
	nestedChild := filepath.Join(codexRoot, "sub", "chat-b")
	outerChild := filepath.Join(outer, "other-chat")

	// A worktree inside codexRoot whose mainRepo is outside, plus a worktree outside whose mainRepo is directChild.
	mainOutside := filepath.Join(root, "main-outside")
	wtInsideCodex := filepath.Join(codexRoot, "wt-inside")
	wtOutsideChained := filepath.Join(root, "wt-outside-chained")

	for _, d := range []string{outer, codexRoot, emptyRoot, directChild, nestedChild, outerChild} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(mainOutside, ".git", "config"), "[core]\n\tbare = false\n")
	put(t, filepath.Join(mainOutside, ".git", "worktrees", "wt1", "commondir"), "../..\n")
	put(t, filepath.Join(mainOutside, ".git", "worktrees", "wt1", "HEAD"), "ref: refs/heads/feat/inside\n")
	put(t, filepath.Join(wtInsideCodex, ".git"), "gitdir: "+filepath.Join(mainOutside, ".git", "worktrees", "wt1")+"\n")

	put(t, filepath.Join(directChild, ".git", "config"), "[core]\n\tbare = false\n")
	put(t, filepath.Join(directChild, ".git", "worktrees", "wt2", "commondir"), "../..\n")
	put(t, filepath.Join(directChild, ".git", "worktrees", "wt2", "HEAD"), "ref: refs/heads/feat/chained\n")
	put(t, filepath.Join(wtOutsideChained, ".git"), "gitdir: "+filepath.Join(directChild, ".git", "worktrees", "wt2")+"\n")

	t1 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Minute)
	cfg := projects.Config{
		Root:  filepath.Join(root, "data"),
		Codex: filepath.Join(root, "codex"),
		Pi:    filepath.Join(root, "pi"),
	}
	seedCodexJSONL(t, cfg.Codex, filepath.Join("sessions", "root.jsonl"), codexRoot, t1)
	seedPiWithTime(t, cfg.Pi, "direct", directChild, t2)
	seedPiWithTime(t, cfg.Pi, "nested", nestedChild, t1)
	seedPiWithTime(t, cfg.Pi, "outer", outerChild, t1)
	seedPiWithTime(t, cfg.Pi, "wt-in", wtInsideCodex, t1)
	seedPiWithTime(t, cfg.Pi, "wt-out", wtOutsideChained, t1)

	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []projects.TempConversationDir{
		{Name: "文档临时区", Path: outer},
		{Name: "codex临时对话", Path: codexRoot},
		{Name: "空临时组", Path: emptyRoot},
		{Name: "缺失目录", Path: missingRoot},
	} {
		if err := m.SaveTempConversationDir("", rule); err != nil {
			t.Fatal(err)
		}
	}

	list, err := m.Discover()
	if err != nil {
		t.Fatal(err)
	}

	// Nonexistent rule is hidden.
	if _, ok := findDiscovered(t, list, missingRoot); ok {
		t.Fatal("missing temp dir should be hidden")
	}

	// Empty existing rule appears as selectable parent with zero LastActive & empty Tools.
	emptyProj, ok := findDiscovered(t, list, emptyRoot)
	if !ok || emptyProj.TempDirName != "空临时组" || emptyProj.TempDirParent != "" || len(emptyProj.Tools) != 0 || !emptyProj.LastActive.IsZero() {
		t.Fatalf("empty temp dir = %+v (ok=%v)", emptyProj, ok)
	}

	// codexRoot appeared in Codex sessions and stays a top-level parent with merged tools/recency (not grouped under outer).
	codexProj, ok := findDiscovered(t, list, codexRoot)
	if !ok || codexProj.TempDirName != "codex临时对话" || codexProj.TempDirParent != "" || len(codexProj.Tools) != 1 || codexProj.Tools[0] != "Codex" || !codexProj.LastActive.Equal(t1) {
		t.Fatalf("codexRoot = %+v (ok=%v)", codexProj, ok)
	}
	count := 0
	for _, item := range list {
		if item.Path == codexRoot {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("codexRoot duplicated %d times", count)
	}

	// Longest prefix wins: directChild and nestedChild belong to codexRoot; outerChild belongs to outer.
	dc, ok := findDiscovered(t, list, directChild)
	if !ok || dc.TempDirParent != codexRoot || dc.TempDirRel != "chat-a" {
		t.Fatalf("directChild = %+v (ok=%v)", dc, ok)
	}
	nc, ok := findDiscovered(t, list, nestedChild)
	if !ok || nc.TempDirParent != codexRoot || nc.TempDirRel != "sub/chat-b" {
		t.Fatalf("nestedChild = %+v (ok=%v)", nc, ok)
	}
	oc, ok := findDiscovered(t, list, outerChild)
	if !ok || oc.TempDirParent != outer || oc.TempDirRel != "other-chat" {
		t.Fatalf("outerChild = %+v (ok=%v)", oc, ok)
	}

	// Explicit temp dir overrides Git worktree grouping.
	wtIn, ok := findDiscovered(t, list, wtInsideCodex)
	if !ok || wtIn.TempDirParent != codexRoot || wtIn.TempDirRel != "wt-inside" || wtIn.MainRepo != "" || wtIn.Branch != "" {
		t.Fatalf("wtInsideCodex = %+v (ok=%v)", wtIn, ok)
	}

	// Worktree outside temp dir whose mainRepo is a temp dir child must not nest 3 levels.
	wtOut, ok := findDiscovered(t, list, wtOutsideChained)
	if !ok || wtOut.MainRepo != "" || wtOut.TempDirParent != "" {
		t.Fatalf("wtOutsideChained = %+v (ok=%v)", wtOut, ok)
	}
}

func TestDiscoverReadsIndexAtLiteralCodexHome(t *testing.T) {
	for _, part := range []string{"codex #1", "中文 %2F root", "codex?value"} {
		if runtime.GOOS == "windows" && part == "codex?value" {
			continue
		}
		t.Run(part, func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "repo")
			if err := os.Mkdir(project, 0700); err != nil {
				t.Fatal(err)
			}
			seed := filepath.Join(root, "seed.sqlite")
			createSQLiteThreads(t, seed, "CREATE TABLE threads (cwd TEXT)", func(db *sql.DB) error {
				_, err := db.Exec("INSERT INTO threads VALUES (?)", project)
				return err
			})
			before, err := os.ReadFile(seed)
			if err != nil {
				t.Fatal(err)
			}
			cfg := projects.Config{Root: filepath.Join(root, "data"), Codex: filepath.Join(root, part)}
			file := filepath.Join(cfg.Codex, "state_5.sqlite")
			if err := os.Mkdir(cfg.Codex, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(seed, file); err != nil {
				t.Fatal(err)
			}
			m, err := projects.Open(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			list, err := m.Discover()
			if err != nil || len(list) != 1 || list[0].Path != project {
				t.Errorf("failed literal lookup: %+v %v", list, err)
			}
			if after, err := os.ReadFile(file); err != nil || !bytes.Equal(before, after) {
				t.Error("modified Codex data", err)
			}
			if children, err := os.ReadDir(root); err != nil || len(children) != 2 {
				t.Errorf("wrote a sibling database: %v %v", children, err)
			}
		})
	}
}

func TestDiscoverRetainsIndependentToolsAndBoundsSessionHeaders(t *testing.T) {
	root := t.TempDir()
	cfg := projects.Config{Root: filepath.Join(root, "private"), Codex: filepath.Join(root, "codex"), Pi: filepath.Join(root, "pi")}
	one, two := filepath.Join(root, "one"), filepath.Join(root, "two")
	for _, dir := range []string{one, two} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(cfg.Codex, ".codex-global-state.json"), "bad")
	put(t, filepath.Join(cfg.Codex, "state_5.sqlite"), "invalid sqlite")
	put(t, filepath.Join(cfg.Pi, "sessions", "bad.jsonl"), "not JSON")
	put(t, filepath.Join(cfg.Pi, "sessions", "oversize.jsonl"), strings.Repeat(" ", 1<<20)+"{}")
	seedCodexJSONL(t, cfg.Codex, "archived_sessions/one.jsonl", one, time.Now())
	header, err := json.Marshal(map[string]any{"cwd": one, "payload": map[string]string{"cwd": two}})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(cfg.Pi, "sessions", "one.jsonl"), string(header)+"\nignored conversation text")
	seedPiWithTime(t, cfg.Pi, "two", two, time.Now())
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Discover()
	if err == nil || !strings.Contains(err.Error(), "Codex 项目") || !strings.Contains(err.Error(), "Codex 会话索引") || !strings.Contains(err.Error(), "bad.jsonl") || !strings.Contains(err.Error(), "oversize.jsonl") {
		t.Errorf("incomplete discovery diagnostics: %v", err)
	}
	if len(got) != 2 || got[0].Path != one || !slices.Equal(got[0].Tools, []string{"Codex", "Pi"}) || got[1].Path != two || !slices.Equal(got[1].Tools, []string{"Pi"}) {
		t.Fatalf("unexpected results %+v", got)
	}
	if _, err := os.Stat(cfg.Root); !os.IsNotExist(err) {
		t.Error("discovery wrote configuration")
	}
}

func BenchmarkDiscoverProjects(b *testing.B) {
	root := b.TempDir()
	cfg := projects.Config{Root: filepath.Join(root, "private"), Pi: filepath.Join(root, "pi")}
	sessions := filepath.Join(cfg.Pi, "sessions")
	if err := os.MkdirAll(sessions, 0700); err != nil {
		b.Fatal(err)
	}
	for i := range 100 {
		project := filepath.Join(root, fmt.Sprint("p", i))
		if err := os.Mkdir(project, 0700); err != nil {
			b.Fatal(err)
		}
		row, _ := json.Marshal(map[string]string{"cwd": project})
		for j := range 3 {
			if err := os.WriteFile(filepath.Join(sessions, fmt.Sprintf("%d-%d.jsonl", i, j)), row, 0600); err != nil {
				b.Fatal(err)
			}
		}
	}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		projects, err := m.Discover()
		if err != nil || len(projects) != 100 {
			b.Fatal(len(projects), err)
		}
	}
}

func TestDiscoverReportsDamagedIndexRowsAndKeepsOtherProjects(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "project")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := projects.Config{Root: filepath.Join(root, "data"), Codex: filepath.Join(root, "codex")}
	createSQLiteThreads(t, filepath.Join(cfg.Codex, "state_5.sqlite"),
		"CREATE TABLE threads (cwd TEXT, updated_at_ms INTEGER, recency_at_ms INTEGER)",
		func(db *sql.DB) error {
			_, err := db.Exec("INSERT INTO threads VALUES (NULL,1,2), (?,80,52), (?,120,100), (?,0,0)", path, path, path)
			return err
		})
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Discover()
	if err == nil || !strings.Contains(err.Error(), "Codex 会话索引") {
		t.Error("bad row was silent", err)
	}
	if len(got) != 1 || got[0].Path != path || got[0].LastActive.UnixMilli() != 100 {
		t.Fatalf("lost healthy projects or priority: %+v", got)
	}
}

func TestDiscoverChoosesValidTimeBeforeGroupingThreads(t *testing.T) {
	root := t.TempDir()
	cfg := projects.Config{Root: filepath.Join(root, "data"), Codex: filepath.Join(root, "codex")}
	grouped, fallback, jsonOnly := filepath.Join(root, "grouped"), filepath.Join(root, "fallback"), filepath.Join(root, "json")
	for _, dir := range []string{grouped, fallback, jsonOnly} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	createSQLiteThreads(t, filepath.Join(cfg.Codex, "state_5.sqlite"), "CREATE TABLE threads (cwd TEXT, recency_at_ms INTEGER, updated_at INTEGER)",
		func(db *sql.DB) error {
			_, err := db.Exec("INSERT INTO threads VALUES (?, 21, 30), (?, 'bad', 0), (?, -1, 40), (?, 'bad', NULL)", grouped, grouped, fallback, jsonOnly)
			return err
		})
	fallbackTime := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	for _, path := range []string{grouped, fallback, jsonOnly} {
		seedCodexJSONL(t, cfg.Codex, filepath.Join("sessions", filepath.Base(path)+".jsonl"), path, fallbackTime)
	}
	m, err := projects.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := m.Discover()
	if err == nil || !strings.Contains(err.Error(), "Codex 会话索引") {
		t.Errorf("missing timestamp diagnostic: %v", err)
	}
	for path, want := range map[string]time.Time{grouped: time.UnixMilli(21), fallback: time.Unix(40, 0), jsonOnly: fallbackTime} {
		if got, ok := findDiscovered(t, list, path); !ok || !got.LastActive.Equal(want) {
			t.Errorf("%s time = %v want %v", path, got.LastActive, want)
		}
	}
}
