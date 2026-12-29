package projects

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/lizhian/vam/internal/storage"
)

// Discover reads tool metadata only. It never initializes a project.
func (m *Manager) Discover() ([]Project, error) {
	found := projectSet{}
	var codexErr, piErr error
	if m.config.Codex != "" {
		var h history
		h, codexErr = codexHistory(m.config.Codex)
		found.merge("Codex", h)
	}
	if m.config.Pi != "" {
		h := history{}
		piErr = h.readSessions(filepath.Join(m.config.Pi, "sessions"), "Pi")
		found.merge("Pi", h)
	}
	return found.group(m.data.TempConversationDirs), errors.Join(codexErr, piErr)
}

type projectSet map[string]*Project

func (found projectSet) merge(tool string, h history) {
	for path, at := range h {
		p := found[path]
		if p == nil {
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				continue
			}
			p = &Project{Path: path}
			found[path] = p
		}
		p.Tools = append(p.Tools, tool)
		if at.After(p.LastActive) {
			p.LastActive = at
		}
	}
}

// Grouping uses resolved paths only to identify parents. Never collapse
// separately discovered aliases: each path owns its own project selections.
func (found projectSet) group(rules []TempConversationDir) []Project {
	discovered := slices.Sorted(maps.Keys(found))
	byCanonical := make(map[string]*Project, len(found))
	resolved := make(map[string]string, len(found))
	for _, path := range discovered {
		canon := canonicalPath(path)
		resolved[path] = canon
		if byCanonical[canon] == nil {
			byCanonical[canon] = found[path]
		}
	}
	// Synthesize a selectable parent only if no tool already knows it.
	parentFor := func(path, canon string) *Project {
		if parent := byCanonical[canon]; parent != nil {
			return parent
		}
		parent := &Project{Path: path}
		byCanonical[canon] = parent
		found[path] = parent
		return parent
	}
	type tempRoot struct{ path, canon string }
	var roots []tempRoot
	for _, rule := range rules {
		if info, err := os.Stat(rule.Path); err != nil || !info.IsDir() {
			continue
		}
		canon := canonicalPath(rule.Path)
		parent := parentFor(rule.Path, canon)
		if parent.TempDirName != "" {
			continue
		}
		parent.TempDirName = rule.Name
		roots = append(roots, tempRoot{parent.Path, canon})
	}
	// Explicit roots take priority over linked worktrees. The longest
	// matching root wins, and every configured root stays top-level.
	slices.SortStableFunc(roots, func(a, b tempRoot) int { return cmp.Compare(len(b.canon), len(a.canon)) })
	for _, path := range discovered {
		p := found[path]
		if p.TempDirName != "" {
			continue
		}
		for _, root := range roots {
			if rel := storage.RelativeTo(root.canon, resolved[path]); rel != "" && rel != "." {
				p.TempDirParent = root.path
				p.TempDirRel = filepath.ToSlash(rel)
				break
			}
		}
		if p.TempDirParent != "" {
			continue
		}
		if wt, ok := resolveWorktree(path); ok {
			parent := parentFor(wt.MainRepo, canonicalPath(wt.MainRepo))
			if parent != p {
				p.MainRepo = parent.Path
				p.Branch = wt.Branch
			}
		}
	}

	// The UI renders one level of children. Check against the unmodified
	// set so rejecting a chain does not depend on iteration order.
	out := make([]Project, 0, len(found))
	for _, path := range slices.Sorted(maps.Keys(found)) {
		p := *found[path]
		if parent := found[p.MainRepo]; parent != nil && (parent.MainRepo != "" || parent.TempDirParent != "") {
			p.MainRepo, p.Branch = "", ""
		}
		out = append(out, p)
	}
	return out
}
