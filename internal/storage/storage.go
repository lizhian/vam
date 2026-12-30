// Package storage owns local paths, atomic writes, managed skill links and
// migration from prior on-disk layouts.
package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/domain"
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

// Migrate moves ~/.viva-agents-manager to ~/.vam and atomically rewrites
// managed symlinks pointing to the legacy skills root.
// Read project paths only after moving the directory, through the owner
// of the project file format. This keeps storage independent of Projects.
func Migrate(home string, projectPaths func(string) ([]string, error)) error {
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
		files, err := prepareSkillsMove(paths.LegacySkills)
		if err != nil {
			return fmt.Errorf("准备迁移技能入口失败: %w", err)
		}
		if err := renameSkillTree(oldDir, newDir, files); err != nil {
			return fmt.Errorf("迁移数据目录 %s 到 %s 失败: %w", oldDir, newDir, err)
		}
	case newErr == nil:
		if !newInfo.IsDir() || newInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("数据路径 %s 不是独立目录", newDir)
		}
	default:
		return nil
	}

	var failures []error
	if err := GlobalLinks(paths.Skills, paths.Enabled).RewriteRoot(paths.LegacySkills); err != nil {
		failures = append(failures, err)
	}
	projects, err := projectPaths(paths.Projects)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, path := range projects {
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
		if err := ProjectLinks(paths.Skills, path).RewriteRoot(paths.LegacySkills); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Only inspect the two levels owned by the library. Do not follow a
// redirected skills root, source or skill into unrelated content.
func prepareSkillsMove(root string) ([]movingEntry, error) {
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	sources, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var files []movingEntry
	prepare := func(rel, file string) error {
		valid, err := prepareEntryMove(filepath.Join(root, rel), file)
		if err != nil {
			return err
		}
		files = append(files, movingEntry{path: filepath.Join(filepath.Base(root), rel, file), valid: valid})
		return nil
	}
	for _, source := range sources {
		if !IsLibraryDirectory(source) {
			continue
		}
		if err := prepare(source.Name(), sourceMetadata); err != nil {
			return nil, err
		}
		skills, err := os.ReadDir(filepath.Join(root, source.Name()))
		if err != nil {
			return nil, err
		}
		for _, skill := range skills {
			if !IsLibraryDirectory(skill) {
				continue
			}
			if err := prepare(filepath.Join(source.Name(), skill.Name()), domain.SkillFile); err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}
