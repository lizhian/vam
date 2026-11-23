package projects

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Refuse directory symlinks: enabling or cleanup must not affect another project.
func safeSkillDirectories(path string, create bool) error {
	for _, dir := range []string{filepath.Join(path, ".agents"), filepath.Join(path, ".agents", "skills")} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if !create {
				return nil
			}
			if err = os.Mkdir(dir, 0700); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("技能目录不是独立目录，保留原内容：%s", dir)
		}
	}
	return nil
}

func (m *Manager) linkEnabled(path string, ref SkillRef) bool {
	if safeSkillDirectories(path, false) != nil {
		return false
	}
	link := filepath.Join(path, ".agents", "skills", "vam@"+ref.Source+"@"+ref.Name)
	target, err := os.Readlink(link)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(link), target)
	}
	if filepath.Clean(target) != filepath.Join(m.config.Skills, ref.Source, ref.Name) {
		return false
	}
	info, err := os.Stat(filepath.Join(link, "SKILL.md"))
	return err == nil && info.Mode().IsRegular()
}
