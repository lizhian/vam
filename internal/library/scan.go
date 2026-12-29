package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/storage"
)

// Retain directory identity from discovery through publication. A later
// source in a batch may be replaced while an earlier one is downloading.
type installedSource struct {
	domain.Source
	dir     os.FileInfo
	readErr error
}

func (l *Library) scan() domain.Catalog {
	var catalog domain.Catalog
	var failures []error
	err := l.walkSources("", func(s installedSource) {
		if s.readErr != nil {
			failures = append(failures, s.readErr)
		}
		if len(s.Skills) != 0 {
			catalog.Sources = append(catalog.Sources, s.Source)
		}
	})
	if err != nil {
		failures = append(failures, err)
	}
	catalog.Err = errors.Join(failures...)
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
	if err != nil {
		return source, err
	}
	if source.Name == "" {
		return source, domain.ErrNoSkills
	}
	return source, source.readErr
}

// walkSources visits sources with their own read errors, limiting work to one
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
		source := installedSource{Source: domain.Source{Name: name, Repo: l.sourceAddress(name)}}
		info, err := entry.Info()
		if err != nil || !info.IsDir() {
			if err == nil {
				err = fmt.Errorf("来源目录已更换：%s", name)
			}
			source.readErr = err
			visit(source)
			continue
		}
		source.dir = info
		source.InstalledAt = info.ModTime()
		source.Skills, source.readErr = scanSkills(filepath.Join(l.config.Root, name))
		if len(source.Skills) > 0 || source.readErr != nil {
			visit(source)
		}
	}
	return errors.Join(failures...)
}

func scanSkills(dir string) ([]domain.Skill, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	skills := make([]domain.Skill, 0, len(entries))
	var failures []error
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		err := storage.CheckSkillDocument(filepath.Join(dir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		skills = append(skills, domain.Skill{Name: entry.Name()})
	}
	return skills, errors.Join(failures...)
}

// Preflight complete sources before changing names. Unreadable directories
// prevent indexing but their readable skills remain available.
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
