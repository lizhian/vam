package projects

import (
	"encoding/json"
	"errors"
	"log"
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
	Skills       []domain.SkillRef         `json:"skills,omitempty"`
	Managed      []domain.SkillRef         `json:"managed,omitempty"`
}

type snapshot struct {
	Version              int                   `json:"version"`
	Projects             map[string]*selection `json:"projects"`
	TempConversationDirs []TempConversationDir `json:"tempConversationDirs,omitempty"`
}

const snapshotVersion = 1

func snapshotPath(root string) string { return filepath.Join(root, "projects.json") }

func Open(config Config, library domain.SkillReader) (*Manager, error) {
	data, err := readSnapshot(config.Root)
	if err != nil {
		return nil, err
	}
	return &Manager{config: config, library: library, data: data}, nil
}

// PathsForMigration authorizes only the paths in a complete, supported
// snapshot. Malformed data is left for the Projects page to report. An I/O
// failure still interrupts migration rather than claiming a successful read.
func PathsForMigration(root string) ([]string, error) {
	data, err := readSnapshot(root)
	if err != nil {
		var ioErr *os.PathError
		if errors.As(err, &ioErr) {
			return nil, err
		}
		log.Printf("projects: 读取项目配置失败，跳过项目软链迁移: %v", err)
		return nil, nil
	}
	return slices.Sorted(maps.Keys(data.Projects)), nil
}

func readSnapshot(root string) (snapshot, error) {
	b, err := os.ReadFile(snapshotPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return snapshot{Version: snapshotVersion, Projects: map[string]*selection{}}, nil
	}
	if err != nil {
		return snapshot{}, err
	}
	var data snapshot
	if err := json.Unmarshal(b, &data); err != nil {
		return snapshot{}, err
	}
	if data.Version != snapshotVersion || data.Projects == nil {
		return snapshot{}, errors.New("不支持或损坏的项目配置")
	}
	for path, s := range data.Projects {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || s == nil {
			return snapshot{}, errors.New("无效项目记录")
		}
		for _, refs := range [][]domain.SkillRef{s.Skills, s.Managed} {
			for _, ref := range refs {
				if !ref.Valid() {
					return snapshot{}, errors.New("无效技能记录")
				}
			}
		}
	}
	if err := validateTempConversationDirs(data.TempConversationDirs); err != nil {
		return snapshot{}, err
	}
	return data, nil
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
	if err := storage.WriteFileAtomic(snapshotPath(m.config.Root), data); err != nil {
		return err
	}
	m.data = next
	return nil
}
