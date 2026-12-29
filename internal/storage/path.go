package storage

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/domain"
)

// RelativeTo returns "." for root itself, or "" for a path outside root.
// This is lexical. Callers following symlinks must resolve both paths first.
func RelativeTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return rel
}

// SkillDirectory rejects replaced source and skill directories. The library
// root itself may be reached through a platform or user-configured alias.
func SkillDirectory(root, source, skill string) (string, error) {
	dir := root
	for _, name := range []string{source, skill} {
		dir = filepath.Join(dir, name)
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", domain.ErrNoDocument
		}
	}
	return dir, nil
}

// ResolveSkillFile accepts files and links within a skill. Never use a
// neighboring skill or an update backup as evidence of a valid publication.
func ResolveSkillFile(dir, file string) (string, os.FileInfo, error) {
	rel := filepath.FromSlash(file)
	if !filepath.IsLocal(rel) {
		return "", nil, domain.ErrNoDocument
	}
	path := filepath.Join(dir, rel)
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	// A regular file directly under dir needs no further traversal.
	if info.Mode()&os.ModeSymlink != 0 || filepath.Base(rel) != rel {
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", nil, err
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", nil, fmt.Errorf("%w：%s (%v)", domain.ErrNoDocument, path, err)
		}
		if RelativeTo(root, resolved) == "" {
			return "", nil, domain.ErrNoDocument
		}
		path = resolved
		info, err = os.Stat(path)
		if err != nil {
			return "", nil, err
		}
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("技能文档不是普通文件：%s", path)
	}
	return path, info, nil
}

func CheckSkillDocument(dir string) error {
	_, _, err := ResolveSkillFile(dir, domain.SkillFile)
	return err
}
