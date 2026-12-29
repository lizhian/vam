package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

const legacySeparator = "_@_"

// Try the older, more specific delimiter first when a name contains both.
var legacySeparators = [...]string{legacySeparator, "___"}

// RewriteRoot repairs current and legacy links, including dangling ones.
// Migration skips redirected project directories. Explicit changes report them.
func (l SkillLinks) RewriteRoot(oldRoot string) error {
	if oldRoot == "" || l.root == "" || filepath.Clean(oldRoot) == filepath.Clean(l.root) {
		return nil
	}
	if err := l.checkDir(false); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLinkedDir) {
			return nil
		}
		return err
	}
	entries, err := os.ReadDir(l.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 || !strings.HasPrefix(entry.Name(), "vam") {
			continue
		}
		linkPath := filepath.Join(l.dir, entry.Name())
		resolved, err := linkTarget(linkPath)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		rel := RelativeTo(oldRoot, resolved)
		if !matchesLink(entry.Name(), rel) {
			continue
		}
		if err := replaceSymlinkAtomic(l.dir, linkPath, filepath.Join(l.root, rel)); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Reconstruct the expected name from the target. Splitting a link name on
// its separator would be ambiguous for repository and legacy directory names.
func matchesLink(name, rel string) bool {
	source, skill, ok := strings.Cut(filepath.ToSlash(rel), "/")
	if !ok || strings.Contains(skill, "/") {
		return false
	}
	if name == linkName(source, skill, "@") {
		return true
	}
	for _, sep := range legacySeparators {
		if name == linkName(source, skill, sep) {
			return true
		}
	}
	return false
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

type migratedLink struct {
	old, new, target string
	created          bool
}

// MigrateSource upgrades one global source and both previous link formats.
// Preflight the entire source, create new links, rename, then remove old links.
func (l SkillLinks) MigrateSource(old string, skills []domain.Skill) error {
	for _, skill := range skills {
		if !domain.ValidSkillName(skill.Name) {
			return fmt.Errorf("技能 %q 不可用：@ 为保留分隔符", skill.Name)
		}
	}
	name, err := l.migratedName(old, skills)
	if err != nil {
		return err
	}

	final := filepath.Join(l.root, name)
	if old != name {
		if _, err := os.Lstat(final); err == nil {
			return fmt.Errorf("目标路径已存在：%s", final)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	// Also finish cleanup after interruption between the directory rename and
	// removing the old links. Their expected target still uses the old safe name.
	var links []migratedLink
	if l.dir != "" {
		for _, sep := range legacySeparators {
			legacyName := strings.ReplaceAll(name, "@", sep)
			// A surviving directory owns its own evidence. Only an absent
			// former name can be a leftover from an interrupted rename.
			if legacyName != old {
				if _, err := statGeneratedName(filepath.Join(l.root, legacyName)); err == nil {
					continue
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			for _, skill := range skills {
				previous := filepath.Join(l.dir, linkName(legacyName, skill.Name, sep))
				if !ownsLink(previous, filepath.Join(l.root, legacyName, skill.Name)) {
					continue
				}
				next := l.path(name, skill.Name)
				desired := filepath.Join(final, skill.Name)
				if _, err := os.Lstat(next); err == nil {
					if !ownsLink(next, desired) {
						return fmt.Errorf("目标路径已存在：%s", next)
					}
				} else if !os.IsNotExist(err) {
					return err
				}
				links = append(links, migratedLink{old: previous, new: next, target: desired})
			}
		}
	}
	rollback := func() {
		for _, link := range links {
			if link.created {
				_ = os.Remove(link.new)
			}
		}
	}
	for i := range links {
		link := &links[i]
		if ownsLink(link.new, link.target) {
			continue
		}
		if err := os.Symlink(link.target, link.new); err != nil {
			rollback()
			return err
		}
		link.created = true
	}
	if old != name {
		if err := os.Rename(filepath.Join(l.root, old), final); err != nil {
			rollback()
			return err
		}
	}
	for _, link := range links {
		if err := os.Remove(link.old); err != nil {
			return err
		}
	}
	return nil
}

func (l SkillLinks) migratedName(old string, skills []domain.Skill) (string, error) {
	for _, sep := range legacySeparators {
		if !strings.Contains(old, sep) || (sep != legacySeparator && strings.Contains(old, "@")) {
			continue
		}
		// a_@_b can also mean a_/_b today, and a___b can be a local
		// name. Exact links are stronger evidence than the spelling.
		if l.dir != "" && domain.ValidSourceName(old) && l.hasLink(old, "@", skills) {
			if l.hasLink(old, sep, skills) {
				return "", fmt.Errorf("来源 %q 同时存在新旧格式链接，无法确定名称", old)
			}
			return old, nil
		}
		repo := strings.ReplaceAll(old, sep, "/")
		if !domain.ValidRepo(repo) {
			return "", fmt.Errorf("来源 %q 无法迁移：无法还原仓库名", old)
		}
		return domain.SafeName(repo), nil
	}
	if !domain.ValidSourceName(old) {
		return "", fmt.Errorf("来源 %q 不可用：@ 为保留分隔符", old)
	}
	return old, nil
}

func (l SkillLinks) hasLink(source, sep string, skills []domain.Skill) bool {
	for _, skill := range skills {
		link := filepath.Join(l.dir, linkName(source, skill.Name, sep))
		if ownsLink(link, filepath.Join(l.root, source, skill.Name)) {
			return true
		}
	}
	return false
}
