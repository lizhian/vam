package projects

import (
	"bufio"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lizhian/vam/internal/sqlitefile"
)

// Each tool contributes one activity time per working directory. Zero means
// the directory is known but its metadata carries no time.
type history map[string]time.Time

func (h history) record(path string, at time.Time) {
	if !filepath.IsAbs(path) {
		return
	}
	path = filepath.Clean(path)
	if prev, ok := h[path]; !ok || at.After(prev) {
		h[path] = at
	}
}

func codexHistory(root string) (history, error) {
	index := history{}
	files := history{}
	err := errors.Join(
		index.readCodexState(filepath.Join(root, ".codex-global-state.json")),
		index.readCodexIndex(filepath.Join(root, "state_5.sqlite")),
		files.readSessions(filepath.Join(root, "sessions"), "Codex"),
		files.readSessions(filepath.Join(root, "archived_sessions"), "Codex"),
	)
	// A newer file mtime never overrides Codex's authoritative recency.
	for path, mtime := range files {
		if index[path].IsZero() {
			index[path] = mtime
		}
	}
	return index, err
}

func (h history) readCodexState(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Codex 项目: %w", err)
	}
	var state struct {
		Projects map[string]struct {
			Roots []string `json:"rootPaths"`
		} `json:"local-projects"`
		Saved []string `json:"electron-saved-workspace-roots"`
	}
	err = json.Unmarshal(data, &state)
	// A malformed sibling field need not hide independently usable roots.
	for _, p := range state.Projects {
		for _, root := range p.Roots {
			h.record(root, time.Time{})
		}
	}
	for _, root := range state.Saved {
		h.record(root, time.Time{})
	}
	if err != nil {
		return fmt.Errorf("Codex 项目: %w", err)
	}
	return nil
}

func (h history) readCodexIndex(path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	db, err := sqlitefile.OpenReadOnly(path)
	if err == nil {
		defer db.Close()
		err = h.readThreads(db)
	}
	if err != nil {
		return fmt.Errorf("Codex 会话索引: %w", err)
	}
	return nil
}

func (h history) readThreads(db *sql.DB) error {
	expr, err := threadTimeExpression(db)
	if err != nil {
		return err
	}
	rows, err := db.Query("SELECT cwd, " + expr + " FROM threads GROUP BY cwd")
	if err != nil {
		return err
	}
	defer rows.Close()
	var firstBadRow error
	for rows.Next() {
		var cwd string
		var ms int64
		if err := rows.Scan(&cwd, &ms); err != nil {
			firstBadRow = cmp.Or(firstBadRow, err)
			continue
		}
		var at time.Time
		if ms > 0 {
			at = time.UnixMilli(ms)
		}
		h.record(cwd, at)
	}
	return errors.Join(firstBadRow, rows.Err())
}

// Use a fixed, ordered list of supported columns, never raw schema text.
// Old databases can have seconds, milliseconds, or only cwd.
func threadTimeExpression(db *sql.DB) (string, error) {
	rows, err := db.Query("SELECT lower(name) FROM pragma_table_info('threads')")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			return "", err
		}
		columns[column] = true
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	var candidates []string
	for _, column := range []string{"recency_at_ms", "recency_at", "updated_at_ms", "updated_at"} {
		if !columns[column] {
			continue
		}
		expr := "NULLIF(" + column + ", 0)"
		if !strings.HasSuffix(column, "_ms") {
			expr += " * 1000"
		}
		candidates = append(candidates, expr)
	}
	if len(candidates) == 0 {
		return "0", nil
	}
	return "MAX(COALESCE(" + strings.Join(candidates, ", ") + ", 0))", nil
}

func (h history) readSessions(root, tool string) error {
	var failures []error
	buffer := make([]byte, 4096)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) && path == root {
			return nil
		}
		if err == nil {
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			err = h.readSessionHeader(path, buffer)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s 会话 %s: %w", tool, path, err))
		}
		return nil
	})
	return errors.Join(append(failures, err)...)
}

// Read only the first record. Reuse the initial buffer across a directory,
// with a bounded expansion for unusually large headers.
func (h history) readSessionHeader(path string, buffer []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("会话不是普通文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(buffer, 1<<20)
	if !scanner.Scan() {
		return scanner.Err()
	}
	var header struct {
		Cwd     string
		Payload struct{ Cwd string }
	}
	if err := json.Unmarshal(scanner.Bytes(), &header); err != nil {
		return err
	}
	h.record(cmp.Or(header.Cwd, header.Payload.Cwd), info.ModTime())
	return nil
}
