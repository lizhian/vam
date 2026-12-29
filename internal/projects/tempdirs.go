package projects

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// TempConversationDir defines a user-named root folder whose matching projects
// (itself and any descendant directories) are grouped together in Projects.
type TempConversationDir struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Available is a live check. Offline directories remain valid saved rules.
func (d TempConversationDir) Available() bool { return existing(d.Path) == nil }

// InitialTempDir chooses a usable directory for the system picker. Saving
// the same input uses the same startup home, even if HOME has since changed.
func (m *Manager) InitialTempDir(raw string) string {
	path, err := m.expandTempDirPath(raw)
	if err == nil && existing(path) == nil {
		return path
	}
	return m.config.Home
}

func (m *Manager) expandTempDirPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("目录路径不能为空")
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, "~"+string(filepath.Separator)) {
		home := m.config.Home
		if home == "" {
			return "", errors.New("无法解析主目录")
		}
		if raw == "~" {
			raw = home
		} else {
			raw = filepath.Join(home, raw[2:])
		}
	}
	if !filepath.IsAbs(raw) {
		return "", errors.New("目录路径必须为绝对路径（支持 ~/ 开头）")
	}
	return filepath.Clean(raw), nil
}

func validateTempConversationDirs(dirs []TempConversationDir) error {
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		if strings.TrimSpace(d.Name) == "" || d.Path == "" || !filepath.IsAbs(d.Path) || filepath.Clean(d.Path) != d.Path {
			return errors.New("无效临时对话目录记录")
		}
		canon := canonicalPath(d.Path)
		if seen[canon] {
			return errors.New("无效临时对话目录记录")
		}
		seen[canon] = true
	}
	return nil
}

// TempConversationDirs returns a copy of configured temporary conversation directories.
func (m *Manager) TempConversationDirs() []TempConversationDir {
	if m == nil {
		return nil
	}
	return slices.Clone(m.data.TempConversationDirs)
}

// SaveTempConversationDir adds (when originalPath is empty) or updates a
// temporary conversation directory entry and persists projects.json.
func (m *Manager) SaveTempConversationDir(originalPath string, dir TempConversationDir) error {
	if m == nil {
		return errors.New("项目配置未初始化")
	}
	name := strings.TrimSpace(dir.Name)
	if name == "" {
		return errors.New("组名不能为空")
	}
	cleanPath, err := m.expandTempDirPath(dir.Path)
	if err != nil {
		return err
	}
	candCanon := canonicalPath(cleanPath)

	editIdx := -1
	if originalPath != "" {
		origClean := filepath.Clean(originalPath)
		origCanon := canonicalPath(origClean)
		for i, entry := range m.data.TempConversationDirs {
			if entry.Path == origClean || canonicalPath(entry.Path) == origCanon {
				editIdx = i
				break
			}
		}
		if editIdx < 0 {
			return errors.New("未找到要编辑的临时对话目录")
		}
	}

	for i, entry := range m.data.TempConversationDirs {
		if i == editIdx {
			continue
		}
		if canonicalPath(entry.Path) == candCanon {
			return errors.New("该目录已配置")
		}
	}

	data := m.data
	data.TempConversationDirs = slices.Clone(data.TempConversationDirs)
	next := TempConversationDir{Name: name, Path: cleanPath}
	if editIdx >= 0 {
		data.TempConversationDirs[editIdx] = next
	} else {
		data.TempConversationDirs = append(data.TempConversationDirs, next)
	}
	return m.commit(data)
}

// DeleteTempConversationDir removes the matching rule without altering any
// project selections, skill symlinks, or AGENTS.md files.
func (m *Manager) DeleteTempConversationDir(path string) error {
	if m == nil {
		return errors.New("项目配置未初始化")
	}
	targetClean := filepath.Clean(path)
	targetCanon := canonicalPath(targetClean)
	var next []TempConversationDir
	removed := false
	for _, entry := range m.data.TempConversationDirs {
		if entry.Path == targetClean || canonicalPath(entry.Path) == targetCanon {
			removed = true
			continue
		}
		next = append(next, entry)
	}
	if !removed {
		return nil
	}
	data := m.data
	data.TempConversationDirs = next
	return m.commit(data)
}
