// Package projects manages project additions without changing shared assets.
package projects

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/storage"
)

type Config struct {
	Root, Codex, Pi, Skills, LegacySkills string
	Instructions                          instructions.Config
}

type Project struct {
	Path          string
	Tools         []string
	MainRepo      string
	Branch        string
	TempDirName   string
	TempDirParent string
	TempDirRel    string
	LastActive    time.Time
}

type SkillRef struct{ Source, Name string }

type Skill struct {
	SkillRef
	SourceLabel               string
	Enabled, Global, Selected bool
}

type ProjectSummary struct {
	Skills       int
	Snippets     int
	Instructions bool
}

func (s ProjectSummary) Configured() bool {
	return s.Skills > 0 || s.Instructions
}

type View struct {
	Skills              []Skill
	Snippets            []Snippet
	Initialized, Paused bool
	Retained            []instructions.Snippet
}

type Snippet struct {
	ID, Name, Body            string
	Enabled, Global, Selected bool
}

type Manager struct {
	config  Config
	library domain.SkillReader
	data    snapshot
}

func (m *Manager) Document(ref SkillRef) (domain.Document, error) {
	if m.library == nil {
		return domain.Document{}, domain.ErrUnsupported
	}
	return m.library.Document(ref.Source, ref.Name, "SKILL.md")
}

func existing(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("项目必须为绝对路径")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("项目不是目录")
	}
	return nil
}

func (m *Manager) catalog() domain.Catalog {
	if m.library == nil {
		return domain.Catalog{Err: domain.ErrLibraryUnavailable}
	}
	return m.library.Catalog()
}

func (m *Manager) Summary(path string) ProjectSummary {
	if m == nil {
		return ProjectSummary{}
	}
	s := m.data.Projects[filepath.Clean(path)]
	if s == nil {
		return ProjectSummary{}
	}
	return ProjectSummary{
		Skills:       len(s.Skills),
		Snippets:     len(s.Snippets),
		Instructions: s.Instructions,
	}
}

func (m *Manager) View(path string) (View, error) {
	var v View
	links := storage.ProjectLinks(m.config.Skills, path)
	selected := map[SkillRef]bool{}
	if s := m.data.Projects[path]; s != nil {
		for _, ref := range s.Skills {
			selected[ref] = true
		}
	}
	for _, source := range m.catalog().Sources {
		label := source.Label()
		for _, s := range source.Skills {
			if s.Expired {
				continue
			}
			ref := SkillRef{source.Name, s.Name}
			v.Skills = append(v.Skills, Skill{SkillRef: ref, SourceLabel: label, Global: s.Enabled, Selected: selected[ref], Enabled: s.Enabled || (selected[ref] && links.Enabled(ref.Source, ref.Name))})
		}
	}
	if err := m.instructionView(path, &v); err != nil {
		return v, err
	}
	return v, nil
}

func (m *Manager) SetSkill(path, source, name string, on bool) error {
	path = filepath.Clean(path)
	if err := existing(path); err != nil {
		return err
	}
	ref := SkillRef{source, name}
	if !validRef(ref) {
		return errors.New("无效技能")
	}
	catalog := m.catalog()
	if catalog.Err != nil {
		return catalog.Err
	}
	found := false
	for _, s := range catalog.Sources {
		for _, skill := range s.Skills {
			if s.Name == source && skill.Name == name {
				found = true
				if skill.Expired {
					return domain.ErrExpired
				}
				if skill.Enabled {
					return errors.New("全局继承项不能在项目中修改")
				}
			}
		}
	}
	if !found {
		return domain.ErrNoSkills
	}
	s := m.editSelection(path)
	if on {
		if err := m.library.CanEnable(ref.Source, ref.Name); err != nil {
			return err
		}
		// Persist ownership before creating a link, so cleanup can retry.
		s.Managed = choose(s.Managed, ref, true)
	}
	s.Skills = choose(s.Skills, ref, on)
	if err := m.saveSelection(path, s); err != nil {
		return err
	}
	return m.syncProject(path, catalog)
}

// Sync reconciles configured projects independently; unavailable roots are never created.
func (m *Manager) Sync() map[string]error {
	results := map[string]error{}
	if len(m.data.Projects) == 0 {
		return results
	}
	catalog := m.catalog()
	for path := range m.data.Projects {
		results[path] = m.syncProject(path, catalog)
	}
	return results
}

func (m *Manager) syncProject(path string, catalog domain.Catalog) error {
	s := m.data.Projects[path]
	var skillErr, instructionErr error
	if catalog.Err == nil {
		skillErr = m.syncSkills(path, catalog.Sources)
	} else if len(s.Skills)+len(s.Managed) > 0 {
		skillErr = catalog.Err
	}
	if s.Instructions {
		if err := existing(path); err != nil {
			return errors.Join(skillErr, err)
		}
		instructionErr = m.syncInstructions(path)
	}
	return errors.Join(skillErr, instructionErr)
}

func (m *Manager) syncSkills(path string, sources []domain.Source) error {
	s := m.editSelection(path)
	statuses := map[SkillRef]domain.Skill{}
	for _, source := range sources {
		for _, skill := range source.Skills {
			statuses[SkillRef{source.Name, skill.Name}] = skill
		}
	}
	// Revoke expired/removed intent even when a project is offline. Keep its
	// managed references so cleanup can retry when the directory returns.
	var active []SkillRef
	for _, ref := range s.Skills {
		skill, found := statuses[ref]
		if found && !skill.Expired {
			active = append(active, ref)
		} else {
			s.Managed = append(s.Managed, ref)
		}
	}
	s.Skills = active
	if err := m.saveSelection(path, s); err != nil {
		return err
	}
	if err := existing(path); err != nil {
		return err
	}
	var kept, managed []SkillRef
	var failures []error
	links := storage.ProjectLinks(m.config.Skills, path)
	if err := links.RewriteRoot(m.config.LegacySkills); err != nil {
		failures = append(failures, err)
	}
	selected := map[SkillRef]bool{}
	all := map[SkillRef]bool{}
	for _, ref := range s.Skills {
		selected[ref] = true
		all[ref] = true
	}
	for _, ref := range s.Managed {
		all[ref] = true
	}
	for ref := range all {
		skill, found := statuses[ref]
		on := selected[ref] && found && !skill.Expired && !skill.Enabled
		err := error(nil)
		if on {
			err = m.library.CanEnable(ref.Source, ref.Name)
		}
		if err == nil {
			err = links.Set(ref.Source, ref.Name, on)
		}
		if err != nil {
			failures = append(failures, err)
			managed = append(managed, ref)
			if selected[ref] && found && !skill.Expired {
				kept = append(kept, ref)
			}
			continue
		}
		if on {
			managed = append(managed, ref)
		}
		if selected[ref] && found && !skill.Expired {
			kept = append(kept, ref)
		}
	}
	s.Skills = kept
	s.Managed = managed
	if err := m.saveSelection(path, s); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}
