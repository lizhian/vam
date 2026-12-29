// Package storage defines vam's local data directory layout and handles
// migrating existing installations from ~/.viva-agents-manager to ~/.vam.
package storage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	if err := RewriteManagedLinks(paths.Enabled, oldSkillsRoot, newSkillsRoot); err != nil {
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
		ok, err := isIndependentProjectSkillsDir(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !ok {
			continue
		}
		if err := RewriteManagedLinks(filepath.Join(path, ".agents", "skills"), oldSkillsRoot, newSkillsRoot); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func isIndependentProjectSkillsDir(projectPath string) (bool, error) {
	if projectPath == "" || !filepath.IsAbs(projectPath) {
		return false, nil
	}
	info, err := os.Stat(projectPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, nil
	}
	for _, dir := range []string{
		filepath.Join(projectPath, ".agents"),
		filepath.Join(projectPath, ".agents", "skills"),
	} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false, nil
		}
	}
	return true, nil
}

// RewriteManagedLinks atomically updates managed vam* symlinks in skillsDir
// whose targets sit under oldSkillsRoot so they point to the matching path under newSkillsRoot.
func RewriteManagedLinks(skillsDir, oldSkillsRoot, newSkillsRoot string) error {
	oldRoot := filepath.Clean(oldSkillsRoot)
	newRoot := filepath.Clean(newSkillsRoot)
	if oldRoot == newRoot {
		return nil
	}
	entries, err := os.ReadDir(skillsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if !isManagedLinkName(entry.Name()) || entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		linkPath := filepath.Join(skillsDir, entry.Name())
		target, err := os.Readlink(linkPath)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		resolved := target
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(skillsDir, resolved)
		}
		resolved = filepath.Clean(resolved)
		rel, err := filepath.Rel(oldRoot, resolved)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if err := replaceSymlinkAtomic(skillsDir, linkPath, filepath.Join(newRoot, rel)); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func isManagedLinkName(name string) bool {
	return strings.HasPrefix(name, "vam@") ||
		strings.HasPrefix(name, "vam_@_") ||
		strings.HasPrefix(name, "vam___")
}

func replaceSymlinkAtomic(dir, linkPath, target string) error {
	for range 8 {
		var buf [6]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return err
		}
		tmpPath := filepath.Join(dir, ".vam-migrate-"+hex.EncodeToString(buf[:]))
		err := os.Symlink(target, tmpPath)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.Rename(tmpPath, linkPath); err != nil {
			_ = os.Remove(tmpPath)
			return err
		}
		return nil
	}
	return fmt.Errorf("无法为迁移创建临时软链：%s", linkPath)
}
