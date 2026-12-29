package projects

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/storage"
)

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

func Open(config Config, library domain.SkillReader) (*Manager, error) {
	m := &Manager{config: config, library: library}
	b, err := os.ReadFile(filepath.Join(config.Root, "projects.json"))
	if errors.Is(err, os.ErrNotExist) {
		m.data = snapshot{Version: 1, Projects: map[string]*selection{}}
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m.data); err != nil {
		return nil, err
	}
	if m.data.Version != 1 || m.data.Projects == nil {
		return nil, errors.New("不支持或损坏的项目配置")
	}
	for path, s := range m.data.Projects {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || s == nil {
			return nil, errors.New("无效项目记录")
		}
		for _, refs := range [][]SkillRef{s.Skills, s.Managed} {
			for _, ref := range refs {
				if !validRef(ref) {
					return nil, errors.New("无效技能记录")
				}
			}
		}
	}
	if err := validateTempConversationDirs(m.data.TempConversationDirs); err != nil {
		return nil, err
	}
	return m, nil
}

func validRef(ref SkillRef) bool {
	return domain.ValidSourceName(ref.Source) && domain.ValidSkillName(ref.Name)
}

// editSelection detaches all mutable slices. A failed write must never leave
// intent for a later Sync, or an unrelated settings edit, to publish.
func (m *Manager) editSelection(path string) selection {
	current := m.data.Projects[path]
	if current == nil {
		return selection{}
	}
	next := *current
	next.Skills = slices.Clone(current.Skills)
	next.Managed = slices.Clone(current.Managed)
	next.Snippets = slices.Clone(current.Snippets)
	return next
}

// choose edits the detached selection and preserves the order of other items.
func choose[T comparable](list []T, item T, on bool) []T {
	if !on {
		return slices.DeleteFunc(list, func(v T) bool { return v == item })
	}
	if !slices.Contains(list, item) {
		return append(list, item)
	}
	return list
}

func (m *Manager) saveSelection(path string, next selection) error {
	current := m.data.Projects[path]
	if current != nil && current.Instructions == next.Instructions && current.Takeover == next.Takeover &&
		slices.Equal(current.Skills, next.Skills) && slices.Equal(current.Managed, next.Managed) && slices.Equal(current.Snippets, next.Snippets) {
		return nil
	}
	data := m.data
	data.Projects = maps.Clone(data.Projects)
	data.Projects[path] = &next
	return m.commit(data)
}

// commit is the sole publication point for projects.json and the in-memory copy.
func (m *Manager) commit(next snapshot) error {
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := storage.WriteFileAtomic(filepath.Join(m.config.Root, "projects.json"), data); err != nil {
		return err
	}
	m.data = next
	return nil
}
