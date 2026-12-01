// Package projects manages project additions without changing shared assets.
package projects

import (
	"encoding/json"
	"errors"
	"fmt"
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
type selection struct {
	Takeover     *instructions.Observation `json:"takeover,omitempty"`
	Snippets     []string                  `json:"snippets,omitempty"`
	Instructions bool                      `json:"instructions,omitempty"`
	Skills       []SkillRef                `json:"skills,omitempty"`
	Managed      []SkillRef                `json:"managed,omitempty"`
}
type snapshot struct {
	Version              int                   `json:"version"`
	Projects             map[string]*selection `json:"projects"`
	TempConversationDirs []TempConversationDir `json:"tempConversationDirs,omitempty"`
}
type SkillLibrary interface{ Sources() []domain.Source }

func (m *Manager) Document(ref SkillRef) (domain.Document, error) {
	if library, ok := m.library.(interface {
		Document(string, string, string) (domain.Document, error)
	}); ok {
		return library.Document(ref.Source, ref.Name, "SKILL.md")
	}
	return domain.Document{}, domain.ErrUnsupported
}

type Manager struct {
	config  Config
	library SkillLibrary
	data    snapshot
}

func Open(config Config, library SkillLibrary) (*Manager, error) {
	m := &Manager{config: config, library: library, data: snapshot{Version: 1, Projects: map[string]*selection{}}}
	b, err := os.ReadFile(filepath.Join(config.Root, "projects.json"))
	if err == nil {
		var data snapshot
		if err = json.Unmarshal(b, &data); err != nil {
			return nil, err
		}
		m.data = data
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if m.data.Version != 1 || m.data.Projects == nil {
		return nil, errors.New("不支持或损坏的项目配置")
	}
	for path, s := range m.data.Projects {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || s == nil {
			return nil, errors.New("无效项目记录")
		}
		for _, ref := range append(append([]SkillRef{}, s.Skills...), s.Managed...) {
			if !validRef(ref) {
				return nil, errors.New("无效技能记录")
			}
		}
	}
	if err := validateTempConversationDirs(m.data.TempConversationDirs); err != nil {
		return nil, err
	}
	return m, nil
}
func (m *Manager) canEnable(ref SkillRef) error {
	if library, ok := m.library.(interface{ CanEnable(string, string) error }); ok {
		return library.CanEnable(ref.Source, ref.Name)
	}
	return domain.ErrUnsupported
}

func validRef(ref SkillRef) bool {
	return domain.ValidSourceName(ref.Source) && domain.ValidSkillName(ref.Name)
}
func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
func atomicJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".projects-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func (m *Manager) save() error {
	return atomicJSON(filepath.Join(m.config.Root, "projects.json"), m.data)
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
func (m *Manager) sources() []domain.Source {
	if m.library == nil {
		return nil
	}
	return m.library.Sources()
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
	selected := map[SkillRef]bool{}
	if s := m.data.Projects[path]; s != nil {
		for _, ref := range s.Skills {
			selected[ref] = true
		}
	}
	for _, source := range m.sources() {
		label := source.Label()
		for _, s := range source.Skills {
			if s.Expired {
				continue
			}
			ref := SkillRef{source.Name, s.Name}
			v.Skills = append(v.Skills, Skill{SkillRef: ref, SourceLabel: label, Global: s.Enabled, Selected: selected[ref], Enabled: s.Enabled || (selected[ref] && m.linkEnabled(path, ref))})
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
	found := false
	for _, s := range m.sources() {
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
	s := m.data.Projects[path]
	if s == nil {
		s = &selection{}
		m.data.Projects[path] = s
	}
	var next []SkillRef
	for _, r := range s.Skills {
		if r != ref {
			next = append(next, r)
		}
	}
	if on {
		if err := m.canEnable(ref); err != nil {
			return err
		}
		next = append(next, ref)
	}
	s.Skills = next
	// Persist ownership/cleanup intent before creating the link (crash recovery).
	if on {
		s.Managed = append(s.Managed, ref)
	}
	if err := m.save(); err != nil {
		return err
	}
	return m.syncProject(path, s)
}

// Sync reconciles configured projects independently; unavailable roots are never created.
func (m *Manager) Sync() map[string]error {
	results := map[string]error{}
	for path, s := range m.data.Projects {
		results[path] = m.syncProject(path, s)
	}
	return results
}
func (m *Manager) syncProject(path string, s *selection) error {
	statuses := map[SkillRef]domain.Skill{}
	for _, source := range m.sources() {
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
	if err := m.save(); err != nil {
		return err
	}
	if err := existing(path); err != nil {
		return err
	}
	var kept, managed []SkillRef
	var failures []error
	if m.config.LegacySkills != "" && m.config.Skills != "" && safeSkillDirectories(path, false) == nil {
		if err := storage.RewriteManagedLinks(filepath.Join(path, ".agents", "skills"), m.config.LegacySkills, m.config.Skills); err != nil {
			failures = append(failures, err)
		}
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
			err = m.canEnable(ref)
		}
		if err == nil {
			err = m.setLink(path, ref, on)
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
	if err := m.save(); err != nil {
		failures = append(failures, err)
	}
	if s.Instructions {
		if err := m.syncInstructions(path, s); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
func (m *Manager) setLink(path string, ref SkillRef, on bool) error {
	if err := safeSkillDirectories(path, on); err != nil {
		return err
	}
	link := filepath.Join(path, ".agents", "skills", "vam@"+ref.Source+"@"+ref.Name)
	target := filepath.Join(m.config.Skills, ref.Source, ref.Name)
	_, err := os.Lstat(link)
	if errors.Is(err, os.ErrNotExist) {
		if !on {
			return nil
		}
		if _, err = os.Stat(filepath.Join(target, "SKILL.md")); err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			return err
		}
		return os.Symlink(target, link)
	}
	if err != nil {
		return err
	}
	actual, err := os.Readlink(link)
	if err == nil && !filepath.IsAbs(actual) {
		actual = filepath.Join(filepath.Dir(link), actual)
	}
	if err != nil || filepath.Clean(actual) != filepath.Clean(target) {
		return fmt.Errorf("路径已被占用，保留原内容：%s", link)
	}
	if !on {
		return os.Remove(link)
	}
	return nil
}
