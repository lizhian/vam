// Package projects manages project additions without changing shared assets.
package projects

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/storage"
)

type Config struct {
	Home, Root, Codex, Pi, Skills, LegacySkills string
	Instructions                                instructions.Config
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

// Activation keeps the saved project choice separate from its effective
// state. Inheritance masks a choice. A missing skill link can disable it.
type Activation struct {
	Global, Selected, Enabled bool
}

func (a Activation) Added() bool   { return a.Selected && !a.Global }
func (a Activation) Pending() bool { return a.Added() && !a.Enabled }

type Skill struct {
	domain.SkillRef
	Activation
	SourceLabel string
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
	ID, Name, Body string
	Activation
}

type Manager struct {
	config  Config
	library domain.SkillReader
	data    snapshot
}

func (m *Manager) Document(ref domain.SkillRef) (domain.Document, error) {
	if m.library == nil {
		return domain.Document{}, domain.ErrUnsupported
	}
	return m.library.Document(ref.Source, ref.Name, domain.SkillFile)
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

// View returns the available skills even if reading the project's
// instructions fails. An error leaves the instruction controls unavailable.
func (m *Manager) View(path string) (View, error) {
	path = filepath.Clean(path)
	var v View
	links := storage.ProjectLinks(m.config.Skills, path)
	selected := map[domain.SkillRef]bool{}
	if s := m.data.Projects[path]; s != nil {
		for _, ref := range s.Skills {
			selected[ref] = true
		}
	}
	for _, source := range m.catalog().Sources {
		if source.Unconfirmed {
			continue
		}
		label := source.Label()
		for _, s := range source.Skills {
			if s.Expired {
				continue
			}
			ref := domain.SkillRef{Source: source.Name, Name: s.Name}
			state := Activation{Global: s.Enabled, Selected: selected[ref]}
			state.Enabled = state.Global || (state.Added() && links.Enabled(ref.Source, ref.Name))
			v.Skills = append(v.Skills, Skill{SkillRef: ref, SourceLabel: label, Activation: state})
		}
	}
	if err := m.instructionView(path, &v); err != nil {
		return v, err
	}
	return v, nil
}

// A missing entry is evidence of removal only in a complete catalog. Sample
// data in a fallback catalog cannot authorize filesystem changes at all.
type skillIndex struct {
	unconfirmed map[string]bool
	byRef       map[domain.SkillRef]domain.Skill
	err         error
}

func (m *Manager) skillIndex() skillIndex {
	catalog := m.catalog()
	index := skillIndex{err: catalog.Err}
	if errors.Is(catalog.Err, domain.ErrLibraryUnavailable) {
		return index
	}
	index.byRef = make(map[domain.SkillRef]domain.Skill)
	for _, source := range catalog.Sources {
		if source.Unconfirmed {
			if index.unconfirmed == nil {
				index.unconfirmed = make(map[string]bool)
			}
			index.unconfirmed[source.Name] = true
			continue
		}
		for _, skill := range source.Skills {
			index.byRef[domain.SkillRef{Source: source.Name, Name: skill.Name}] = skill
		}
	}
	return index
}

func (m *Manager) SetSkill(path, source, name string, on bool) error {
	path = filepath.Clean(path)
	if err := existing(path); err != nil {
		return err
	}
	ref := domain.SkillRef{Source: source, Name: name}
	if !ref.Valid() {
		return errors.New("无效技能")
	}
	index := m.skillIndex()
	skill, found := index.byRef[ref]
	switch {
	case !found && index.err != nil:
		return index.err
	case !found:
		return domain.ErrNoSkills
	case skill.Expired:
		return domain.ErrExpired
	case skill.Enabled:
		return errors.New("全局继承项不能在项目中修改")
	}
	s := m.editSelection(path)
	if on {
		if err := m.library.CanEnable(source, name); err != nil {
			return err
		}
		// Persist ownership before creating a link, so cleanup can retry.
		s.Managed = choose(s.Managed, ref, true)
	}
	s.Skills = choose(s.Skills, ref, on)
	if err := m.saveSelection(path, s); err != nil {
		return err
	}
	return m.syncSkills(path, index)
}

// SyncResult keeps independent outcomes so a successful skill edit cannot
// dismiss an instruction conflict (or the reverse).
type SyncResult struct {
	Skills, Instructions error
}

func (r SyncResult) Err() error {
	return errors.Join(r.Skills, r.Instructions)
}

// Sync uses a single snapshot per library for the entire batch.
func (m *Manager) Sync() map[string]SyncResult {
	results := make(map[string]SyncResult, len(m.data.Projects))
	if len(m.data.Projects) == 0 {
		return results
	}
	index := m.skillIndex()
	readShared := sync.OnceValue(m.shared)
	for path := range m.data.Projects {
		results[path] = m.syncProject(path, index, readShared)
	}
	return results
}

// Retry reapplies only the selected project's persisted intent.
func (m *Manager) Retry(path string) SyncResult {
	return m.syncProject(filepath.Clean(path), m.skillIndex(), m.shared)
}

func (m *Manager) syncProject(path string, index skillIndex, readShared func() sharedLibrary) SyncResult {
	var result SyncResult
	s := m.data.Projects[path]
	if s == nil {
		return result
	}
	if index.byRef != nil {
		result.Skills = m.syncSkills(path, index)
	}
	if index.err != nil && len(s.Skills)+len(s.Managed) > 0 {
		result.Skills = errors.Join(index.err, result.Skills)
	}
	if s.Instructions {
		result.Instructions = m.syncInstructions(path, readShared())
	}
	return result
}

func (m *Manager) syncSkills(path string, index skillIndex) error {
	s := m.editSelection(path)
	// Revoke known expired or removed choices even offline. Retain ownership
	// until cleanup succeeds. An unreadable skill keeps its prior choice.
	selected := make(map[domain.SkillRef]bool, len(s.Skills))
	active := s.Skills[:0]
	for _, ref := range s.Skills {
		skill, found := index.byRef[ref]
		if skill.Expired || (!found && index.err == nil) {
			s.Managed = choose(s.Managed, ref, true)
		} else if !selected[ref] {
			selected[ref] = true
			active = append(active, ref)
		}
	}
	s.Skills = active
	if err := m.saveSelection(path, s); err != nil {
		return err
	}
	if err := existing(path); err != nil {
		return err
	}
	links := storage.ProjectLinks(m.config.Skills, path)
	var failures []error
	if err := links.RewriteRoot(m.config.LegacySkills); err != nil {
		failures = append(failures, err)
	}
	// Stable traversal prevents an unchanged map from reordering projects.json.
	var managed []domain.SkillRef
	seen := make(map[domain.SkillRef]bool, len(s.Managed))
	for _, ref := range slices.Concat(s.Skills, s.Managed) {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		skill, found := index.byRef[ref]
		if index.unconfirmed[ref.Source] || (selected[ref] && !found) {
			if slices.Contains(s.Managed, ref) {
				managed = append(managed, ref)
			}
			continue
		}
		on := selected[ref] && !skill.Enabled
		var err error
		if on {
			err = m.library.CanEnable(ref.Source, ref.Name)
		}
		if err == nil {
			err = links.Set(ref.Source, ref.Name, on)
		}
		if err != nil {
			failures = append(failures, err)
		}
		if on || err != nil {
			managed = append(managed, ref)
		}
	}
	s.Managed = managed
	if err := m.saveSelection(path, s); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}
