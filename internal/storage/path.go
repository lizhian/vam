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

// CheckSkillDocument follows the actual path, including any enabled link.
// Only a regular file is a skill document. A missing entry remains detectable
// by errors.Is so discovery can skip ordinary folders.
func CheckSkillDocument(dir string) error {
	path := filepath.Join(dir, domain.SkillFile)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("技能文档不是普通文件：%s", path)
	}
	return nil
}
