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
	err := l.walkSources(nil, func(s installedSource) {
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

// forReplacement must settle the previous publication before using this
// directory as the old version of a new update or removing it.
func (l *Library) forReplacement(name string) (installedSource, error) {
	if name == "" {
		return installedSource{}, domain.ErrNoSkills
	}
	if _, err := l.resumeSwaps(name); err != nil {
		return installedSource{}, err
	}
	return l.installed(name)
}

// Recheck at commit time, after any download and before even removing
// a link. Configured paths can be redirected into the tree at runtime.
func (l *Library) checkReplacement(source installedSource) error {
	final := filepath.Join(l.config.Root, source.Name)
	current, err := os.Lstat(final)
	if err != nil {
		return err
	}
	if !os.SameFile(source.dir, current) {
		return fmt.Errorf("操作期间来源目录已更换，保留原内容：%s", final)
	}
	// A metadata edit does not change directory identity.
	address, err := storage.ReadSourceAddress(final)
	if err != nil {
		return err
	}
	if address != source.Repo {
		return fmt.Errorf("操作期间来源地址已更换，保留原内容：%s", final)
	}
	if !l.links.CanReplaceSource(current) || !storage.DirectoryUnused(current, l.config.Tmp, l.config.DBPath) {
		return fmt.Errorf("来源包含配置依赖的路径，保留原内容：%s", final)
	}
	return nil
}

func sourceDirectory(entry os.DirEntry) bool {
	return entry.IsDir() && !strings.HasPrefix(entry.Name(), ".")
}

func (l *Library) installed(name string) (installedSource, error) {
	if !domain.ValidSourceName(name) || strings.HasPrefix(name, ".") {
		return installedSource{}, domain.ErrNoSkills
	}
	// Lookup by path alone may accept a case or Unicode alias. Expiration,
	// recovery and link ownership all use the exact on-disk directory name.
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return installedSource{}, err
	}
	for _, entry := range entries {
		if entry.Name() != name || !sourceDirectory(entry) {
			continue
		}
		source := l.readSource(name)
		if len(source.Skills) == 0 && source.readErr == nil {
			break
		}
		return source, source.readErr
	}
	return installedSource{}, domain.ErrNoSkills
}

// Both targeted mutations and full scans inspect the directory itself before
// reading its address. A directory that disappears mid-scan is a read error.
func (l *Library) readSource(name string) installedSource {
	source := installedSource{Source: domain.Source{Name: name}}
	path := filepath.Join(l.config.Root, name)
	info, err := os.Lstat(path)
	if err != nil {
		source.readErr = err
		return source
	}
	if !info.IsDir() {
		source.readErr = fmt.Errorf("来源目录已更换：%s", name)
		return source
	}
	source.dir = info
	source.InstalledAt = info.ModTime()
	address, addressErr := storage.ReadSourceAddress(path)
	skills, scanErr := scanSkills(path, storage.CheckSkillDocument)
	if scanErr != nil {
		// A partially scanned legacy directory can still have live old
		// links. Its identity is unsafe for both selection and expiration.
		resolved, err := l.links.ResolveSourceName(name, skills)
		if err != nil || resolved != name {
			source.readErr = errors.Join(scanErr, err, fmt.Errorf("来源 %s 尚未完成名称迁移", name))
			return source
		}
	}
	source.Repo, source.Skills = address, skills
	source.readErr = errors.Join(addressErr, scanErr)
	return source
}

// Recovery failures belong to the affected source during a batch update.
// Ordinary readers instead mark a catalog containing unfinished work incomplete.
func (l *Library) walkSources(blocked map[string]error, visit func(installedSource)) error {
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		name := entry.Name()
		if !sourceDirectory(entry) {
			if !entry.IsDir() {
				continue
			}
			pending := blocked == nil && strings.HasPrefix(name, swapPrefix)
			if strings.HasPrefix(name, previousPrefix) {
				// A previous version may be the only surviving copy. Even an
				// unrecognized suffix matters if there might be contents.
				contents, err := os.ReadDir(filepath.Join(l.config.Root, name))
				if err != nil {
					failures = append(failures, err)
					continue
				}
				pending = len(contents) > 0
			}
			if pending {
				failures = append(failures, fmt.Errorf("来源更新尚未清理：%s", name))
			}
			continue
		}
		source := l.readSource(name)
		if pending := blocked[name]; pending != nil {
			source.readErr = errors.Join(pending, source.readErr)
			delete(blocked, name)
		}
		if len(source.Skills) > 0 || source.readErr != nil {
			visit(source)
		}
	}
	for name, err := range blocked {
		visit(installedSource{Source: domain.Source{Name: name}, readErr: err})
	}
	return errors.Join(failures...)
}

// Both installer output and on-disk trees are untrusted. Validate a name
// before copying it or using it as evidence for a link change.
func checkSkillName(name string) error {
	if !domain.ValidSkillName(name) {
		return fmt.Errorf("技能名 %q 不可用（@ 为保留分隔符）", name)
	}
	return nil
}

func scanSkills(dir string, checkEntry func(string) error) ([]domain.Skill, error) {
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
		err := checkEntry(filepath.Join(dir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = checkSkillName(entry.Name())
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		skills = append(skills, domain.Skill{Name: entry.Name()})
	}
	return skills, errors.Join(failures...)
}
