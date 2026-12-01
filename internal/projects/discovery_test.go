package projects_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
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
