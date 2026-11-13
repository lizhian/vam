package projects

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"
)

// Discover reads tool metadata only. It never initializes a project.
func (m *Manager) Discover() ([]Project, error) {
	found := map[string]map[string]bool{}
	add := func(path, tool string) {
		if !filepath.IsAbs(path) {
			return
		}
		path = filepath.Clean(path)
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			return
		}
		if found[path] == nil {
			found[path] = map[string]bool{}
		}
		found[path][tool] = true
	}
	var failures []error
	var state struct {
		Projects map[string]struct {
			Roots []string `json:"rootPaths"`
		} `json:"local-projects"`
		Saved []string `json:"electron-saved-workspace-roots"`
	}
	if m.config.Codex != "" {
		if err := readJSON(filepath.Join(m.config.Codex, ".codex-global-state.json"), &state); err != nil {
			failures = append(failures, fmt.Errorf("Codex 项目: %w", err))
		}
		for _, p := range state.Projects {
			for _, root := range p.Roots {
				add(root, "Codex")
			}
		}
		for _, p := range state.Saved {
			add(p, "Codex")
		}
		// Current Codex installations keep all thread working directories, including archived threads.
		dbPath := filepath.Join(m.config.Codex, "state_5.sqlite")
		if _, err := os.Stat(dbPath); err == nil {
			db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro")
			if err == nil {
				var rows *sql.Rows
				rows, err = db.Query("SELECT DISTINCT cwd FROM threads")
				if err == nil {
					for rows.Next() {
						var cwd string
						if err = rows.Scan(&cwd); err != nil {
							break
						}
						add(cwd, "Codex")
					}
					if err == nil {
						err = rows.Err()
					}
					rows.Close()
				}
				db.Close()
			}
			if err != nil {
				failures = append(failures, fmt.Errorf("Codex 会话索引: %w", err))
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	// Only the first record is needed; conversation contents are not parsed.
	scan := func(root, tool string) {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) && path == root {
				return nil
			}
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				failures = append(failures, err)
				return nil
			}
			defer f.Close()
			scanner := bufio.NewScanner(f)
			scanner.Buffer(make([]byte, 4096), 1024*1024)
			if scanner.Scan() {
				var h struct {
					Cwd     string
					Payload struct{ Cwd string }
				}
				if err := json.Unmarshal(scanner.Bytes(), &h); err != nil {
					failures = append(failures, fmt.Errorf("%s 会话 %s: %w", tool, path, err))
					return nil
				}
				if h.Cwd == "" {
					h.Cwd = h.Payload.Cwd
				}
				add(h.Cwd, tool)
			}
			if err := scanner.Err(); err != nil {
				failures = append(failures, err)
			}
			return nil
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", tool, err))
		}
	}
	if m.config.Codex != "" {
		scan(filepath.Join(m.config.Codex, "sessions"), "Codex")
		scan(filepath.Join(m.config.Codex, "archived_sessions"), "Codex")
	}
	if m.config.Pi != "" {
		scan(filepath.Join(m.config.Pi, "sessions"), "Pi")
	}
	var out []Project
	for path, tools := range found {
		p := Project{Path: path}
		for tool := range tools {
			p.Tools = append(p.Tools, tool)
		}
		sort.Strings(p.Tools)
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, errors.Join(failures...)
}
