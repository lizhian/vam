package storage

import "path/filepath"

// RelativeTo returns "." for root itself, or "" for a path outside root.
// This is lexical. Callers following symlinks must resolve both paths first.
func RelativeTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return rel
}
