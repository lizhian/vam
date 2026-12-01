package projects

import (
	"errors"
	"fmt"
	"os"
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

// ExpandTempDirPath trims raw, expands a leading "~" or "~/", and requires a
// clean absolute directory path.
func ExpandTempDirPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("目录路径不能为空")
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("无法解析主目录: %w", err)
		}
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
	cleanPath, err := ExpandTempDirPath(dir.Path)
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

	prev := slices.Clone(m.data.TempConversationDirs)
	next := TempConversationDir{Name: name, Path: cleanPath}
	if editIdx >= 0 {
		m.data.TempConversationDirs[editIdx] = next
	} else {
		m.data.TempConversationDirs = append(m.data.TempConversationDirs, next)
	}
	if err := m.save(); err != nil {
		m.data.TempConversationDirs = prev
		return err
	}
	return nil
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
	prev := m.data.TempConversationDirs
	m.data.TempConversationDirs = next
	if err := m.save(); err != nil {
		m.data.TempConversationDirs = prev
		return err
	}
	return nil
}
