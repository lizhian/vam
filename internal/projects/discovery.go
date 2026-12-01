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
	"time"

	_ "modernc.org/sqlite"
)

func recordTime(dst map[string]time.Time, path string, ts time.Time) {
	if !ts.IsZero() && ts.After(dst[path]) {
		dst[path] = ts
	}
}

func discoverCodexSQLite(db *sql.DB, add func(string, string) (string, bool), times map[string]time.Time) error {
	rows, err := db.Query("PRAGMA table_info(threads)")
	if err != nil {
		return err
	}
	cols := map[string]bool{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt sql.NullString
		if err = rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		cols[strings.ToLower(name)] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	var exprs []string
	if cols["recency_at_ms"] {
		exprs = append(exprs, "NULLIF(recency_at_ms, 0)")
	}
	if cols["recency_at"] {
		exprs = append(exprs, "NULLIF(recency_at, 0) * 1000")
	}
	if cols["updated_at_ms"] {
		exprs = append(exprs, "NULLIF(updated_at_ms, 0)")
	}
	if cols["updated_at"] {
		exprs = append(exprs, "NULLIF(updated_at, 0) * 1000")
	}

	if len(exprs) > 0 {
		q := "SELECT cwd, MAX(COALESCE(" + strings.Join(exprs, ", ") + ", 0)) FROM threads GROUP BY cwd"
		rows, err = db.Query(q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var cwd string
			var ms sql.NullInt64
			if err = rows.Scan(&cwd, &ms); err != nil {
				return err
			}
			if clean, ok := add(cwd, "Codex"); ok && ms.Valid && ms.Int64 > 0 {
				recordTime(times, clean, time.UnixMilli(ms.Int64))
			}
		}
		return rows.Err()
	}

	rows, err = db.Query("SELECT DISTINCT cwd FROM threads")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cwd string
		if err = rows.Scan(&cwd); err != nil {
			return err
		}
		add(cwd, "Codex")
	}
	return rows.Err()
}

// Discover reads tool metadata only. It never initializes a project.
func (m *Manager) Discover() ([]Project, error) {
	found := map[string]map[string]bool{}
	codexSQLiteTime := map[string]time.Time{}
	codexJSONLTime := map[string]time.Time{}
	piTime := map[string]time.Time{}
	add := func(path, tool string) (string, bool) {
		if !filepath.IsAbs(path) {
			return "", false
		}
		path = filepath.Clean(path)
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			return "", false
		}
		if found[path] == nil {
			found[path] = map[string]bool{}
		}
		found[path][tool] = true
		return path, true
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
				err = discoverCodexSQLite(db, add, codexSQLiteTime)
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
				if clean, ok := add(h.Cwd, tool); ok {
					if info, statErr := f.Stat(); statErr == nil {
						switch tool {
						case "Codex":
							recordTime(codexJSONLTime, clean, info.ModTime())
						case "Pi":
							recordTime(piTime, clean, info.ModTime())
						}
					}
				}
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
	discoveredPaths := make([]string, 0, len(found))
	for path := range found {
		discoveredPaths = append(discoveredPaths, path)
	}
	sort.Strings(discoveredPaths)

	canonToPath := make(map[string]string, len(discoveredPaths))
	for _, path := range discoveredPaths {
		canon := canonicalPath(path)
		if _, exists := canonToPath[canon]; !exists {
			canonToPath[canon] = path
		}
	}

	type activeTempDir struct {
		canon string
		path  string
	}
	var activeTempDirs []activeTempDir
	tempRootName := map[string]string{}
	for _, td := range m.data.TempConversationDirs {
		info, err := os.Stat(td.Path)
		if err != nil || !info.IsDir() {
			continue
		}
		canon := canonicalPath(td.Path)
		parentPath, exists := canonToPath[canon]
		if !exists {
			parentPath = filepath.Clean(td.Path)
			canonToPath[canon] = parentPath
			found[parentPath] = map[string]bool{}
		}
		if _, alreadyTemp := tempRootName[parentPath]; alreadyTemp {
			continue
		}
		tempRootName[parentPath] = td.Name
		activeTempDirs = append(activeTempDirs, activeTempDir{canon: canon, path: parentPath})
	}

	tempParent := map[string]string{}
	tempRel := map[string]string{}
	for _, path := range discoveredPaths {
		if tempRootName[path] != "" {
			continue
		}
		pathCanon := canonicalPath(path)
		bestLen := -1
		var bestParent, bestRel string
		for _, td := range activeTempDirs {
			if rel, ok := isSubpath(td.canon, pathCanon); ok && len(td.canon) > bestLen {
				bestLen = len(td.canon)
				bestParent = td.path
				bestRel = rel
			}
		}
		if bestParent != "" {
			tempParent[path] = bestParent
			tempRel[path] = bestRel
		}
	}

	wtMeta := map[string]worktreeInfo{}
	for _, path := range discoveredPaths {
		if tempRootName[path] != "" || tempParent[path] != "" {
			continue
		}
		wt, ok := resolveWorktree(path)
		if !ok {
			continue
		}
		mainCanon := canonicalPath(wt.MainRepo)
		parentPath, exists := canonToPath[mainCanon]
		if !exists {
			parentPath = filepath.Clean(wt.MainRepo)
			canonToPath[mainCanon] = parentPath
			found[parentPath] = map[string]bool{}
		}
		if parentPath != path {
			wtMeta[path] = worktreeInfo{MainRepo: parentPath, Branch: wt.Branch}
		}
	}
	var chained []string
	for path, wt := range wtMeta {
		if _, ok := wtMeta[wt.MainRepo]; ok || tempParent[wt.MainRepo] != "" {
			chained = append(chained, path)
		}
	}
	for _, path := range chained {
		delete(wtMeta, path)
	}

	var out []Project
	for path, tools := range found {
		wt := wtMeta[path]
		codexTS := codexSQLiteTime[path]
		if codexTS.IsZero() {
			codexTS = codexJSONLTime[path]
		}
		lastActive := codexTS
		if piTS := piTime[path]; piTS.After(lastActive) {
			lastActive = piTS
		}
		p := Project{
			Path:          path,
			MainRepo:      wt.MainRepo,
			Branch:        wt.Branch,
			TempDirName:   tempRootName[path],
			TempDirParent: tempParent[path],
			TempDirRel:    tempRel[path],
			LastActive:    lastActive,
		}
		for tool := range tools {
			p.Tools = append(p.Tools, tool)
		}
		sort.Strings(p.Tools)
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, errors.Join(failures...)
}

func isSubpath(parentCanon, childCanon string) (string, bool) {
	rel, err := filepath.Rel(parentCanon, childCanon)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
