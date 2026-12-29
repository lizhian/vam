package library

import (
	"errors"
	"fmt"
	"log"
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
		if entry.Name() != name || !entry.IsDir() {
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

// sourceAddress reads URL identity from disk, even with a missing/rebuilt index.
// Invalid metadata leaves the skills visible as local files, never updates them
// from an unverified address.
func (l *Library) sourceAddress(name string) string {
	if repo := domain.RepoOf(name); repo != "" {
		return repo
	}
	address, err := storage.ReadSourceAddress(filepath.Join(l.config.Root, name))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		log.Printf("library: 来源 %s 的地址元数据不可用: %v", name, err)
		return ""
	}
	return address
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
	source.Repo = l.sourceAddress(name)
	source.Skills, source.readErr = scanSkills(path, storage.CheckSkillDocument)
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
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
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

var errInvalidSkillName = errors.New("技能名不可用（@ 为保留分隔符）")

// Both installer output and on-disk trees are untrusted. Validate a name
// before copying it or using it as evidence for a link change.
func checkSkillName(name string) error {
	if !domain.ValidSkillName(name) {
		return fmt.Errorf("%w：%q", errInvalidSkillName, name)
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
