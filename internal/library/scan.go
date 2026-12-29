package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

// scan lists complete sources, optionally limiting work to one directory.
// ReadDir sorts both levels. An unreadable entry is not evidence of removal.
func (l *Library) scan(only string) domain.Catalog {
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return domain.Catalog{Err: err}
	}
	var catalog domain.Catalog
	for _, entry := range entries {
		name := entry.Name()
		if only == "" && entry.IsDir() && strings.HasPrefix(name, swapPrefix) {
			catalog.Err = errors.Join(catalog.Err, fmt.Errorf("来源更新尚未清理：%s", name))
			continue
		}
		if !entry.IsDir() || strings.HasPrefix(name, ".") || (only != "" && name != only) {
			continue
		}
		skills, err := scanSkills(filepath.Join(l.config.Root, name))
		if err != nil {
			catalog.Err = errors.Join(catalog.Err, err)
			continue
		}
		if len(skills) == 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			catalog.Err = errors.Join(catalog.Err, err)
			continue
		}
		catalog.Sources = append(catalog.Sources, domain.Source{
			Name: name, Repo: l.sourceAddress(name),
			InstalledAt: info.ModTime(), Skills: skills,
		})
	}
	return catalog
}

// installed checks the actual directory before a mutation. A stale index or
// a same-named symlink must never authorize removal or replacement.
func (l *Library) installed(name string) (domain.Source, error) {
	if !domain.ValidSourceName(name) {
		return domain.Source{}, domain.ErrNoSkills
	}
	catalog := l.scan(name)
	if catalog.Err != nil {
		return domain.Source{}, catalog.Err
	}
	if len(catalog.Sources) == 0 {
		return domain.Source{}, domain.ErrNoSkills
	}
	return catalog.Sources[0], nil
}

func scanSkills(dir string) ([]domain.Skill, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	skills := make([]domain.Skill, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		_, err := os.Stat(filepath.Join(dir, entry.Name(), "SKILL.md"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		skills = append(skills, domain.Skill{Name: entry.Name()})
	}
	return skills, nil
}

// Preflight complete sources before changing names. Unreadable directories
// are also excluded from indexing and reported by the catalog.
func (l *Library) migrateNames() error {
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		old := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(old, ".") {
			continue
		}
		skills, err := scanSkills(filepath.Join(l.config.Root, old))
		if err != nil {
			continue
		}
		if err := l.links.MigrateSource(old, skills); err != nil {
			return fmt.Errorf("迁移来源 %s 失败，保留冲突内容：%w", old, err)
		}
	}
	return nil
}
