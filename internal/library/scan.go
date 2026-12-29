package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

// Retain directory identity from discovery through publication. A later
// source in a batch may be replaced while an earlier one is downloading.
type installedSource struct {
	domain.Source
	dir os.FileInfo
}

func (l *Library) scan() domain.Catalog {
	var catalog domain.Catalog
	catalog.Err = l.walkSources("", func(s installedSource) {
		catalog.Sources = append(catalog.Sources, s.Source)
	})
	return catalog
}

// installed checks the actual directory before a mutation. A stale index or
// a same-named symlink must never authorize removal or replacement.
func (l *Library) installed(name string) (installedSource, error) {
	var source installedSource
	if !domain.ValidSourceName(name) {
		return source, domain.ErrNoSkills
	}
	err := l.walkSources(name, func(s installedSource) { source = s })
	if err == nil && source.Name == "" {
		err = domain.ErrNoSkills
	}
	return source, err
}

// walkSources visits complete sources, optionally limiting work to one
// directory. ReadDir sorts both levels. An error is not evidence of removal.
func (l *Library) walkSources(only string, visit func(installedSource)) error {
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		name := entry.Name()
		if only == "" && entry.IsDir() && (strings.HasPrefix(name, swapPrefix) || strings.HasPrefix(name, previousPrefix)) {
			failures = append(failures, fmt.Errorf("来源更新尚未清理：%s", name))
			continue
		}
		if !entry.IsDir() || strings.HasPrefix(name, ".") || (only != "" && name != only) {
			continue
		}
		skills, err := scanSkills(filepath.Join(l.config.Root, name))
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if len(skills) == 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			failures = append(failures, err)
			continue
		}
		source := domain.Source{
			Name: name, Repo: l.sourceAddress(name),
			InstalledAt: info.ModTime(), Skills: skills,
		}
		visit(installedSource{Source: source, dir: info})
	}
	return errors.Join(failures...)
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
