package projects

import (
	"os"
	"path/filepath"
)

func (m *Manager) linkEnabled(path string, ref SkillRef) bool {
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
