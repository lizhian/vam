// Package storage owns local paths, atomic writes, managed skill links and
// migration from prior on-disk layouts.
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
)

const (
	DirName       = ".vam"
	LegacyDirName = ".viva-agents-manager"
)

// Layout names the paths shared by startup, migration and live stores.
// Resolving them is pure. Only the application entry point chooses a home.
type Layout struct {
	Data, Legacy, Skills, LegacySkills, Enabled, Projects string
}

func Paths(home string) Layout {
	data := filepath.Join(home, DirName)
	legacy := filepath.Join(home, LegacyDirName)
	return Layout{
		Data: data, Legacy: legacy,
		Skills:       filepath.Join(data, "skills"),
		LegacySkills: filepath.Join(legacy, "skills"),
		Enabled:      filepath.Join(home, ".agents", "skills"),
		Projects:     filepath.Join(data, "projects"),
	}
}

type projectsSnapshot struct {
	Projects map[string]json.RawMessage `json:"projects"`
}

// Migrate moves ~/.viva-agents-manager to ~/.vam and atomically rewrites
// managed symlinks pointing to the legacy skills root.
func Migrate(home string) error {
	paths := Paths(home)
	oldDir, newDir := paths.Legacy, paths.Data

	oldInfo, oldErr := os.Lstat(oldDir)
	if oldErr != nil && !errors.Is(oldErr, os.ErrNotExist) {
		return oldErr
	}
	newInfo, newErr := os.Lstat(newDir)
	if newErr != nil && !errors.Is(newErr, os.ErrNotExist) {
		return newErr
	}

	switch {
	case oldErr == nil && newErr == nil:
		return fmt.Errorf("数据目录迁移冲突：旧目录 %s 与新目录 %s 同时存在，已保留两边原内容；请手动处理后重启应用", oldDir, newDir)
	case oldErr == nil:
		if !oldInfo.IsDir() || oldInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("旧数据路径 %s 不是独立目录，已中止迁移", oldDir)
		}
		if err := os.Rename(oldDir, newDir); err != nil {
			return fmt.Errorf("迁移数据目录 %s 到 %s 失败: %w", oldDir, newDir, err)
		}
	case newErr == nil:
		if !newInfo.IsDir() || newInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("数据路径 %s 不是独立目录", newDir)
		}
	default:
		return nil
	}

	oldSkillsRoot, newSkillsRoot := paths.LegacySkills, paths.Skills
	var failures []error
	if err := GlobalLinks(newSkillsRoot, paths.Enabled).RewriteRoot(oldSkillsRoot); err != nil {
		failures = append(failures, err)
	}
	if err := rewriteProjectLinks(paths.Projects, oldSkillsRoot, newSkillsRoot); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func rewriteProjectLinks(projectDir, oldSkillsRoot, newSkillsRoot string) error {
	data, err := os.ReadFile(filepath.Join(projectDir, "projects.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var snap projectsSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		log.Printf("storage: 读取项目配置失败，跳过项目软链迁移: %v", err)
		return nil
	}
	paths := make([]string, 0, len(snap.Projects))
	for path := range snap.Projects {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var failures []error
	for _, path := range paths {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			continue
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !info.IsDir() {
			continue
		}
		if err := ProjectLinks(newSkillsRoot, path).RewriteRoot(oldSkillsRoot); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
