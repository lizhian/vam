package domain

import (
	"context"
	"path"
	"slices"
	"sync"
	"time"
)

// Memory is a Store kept in the process. It is what the interface's tests drive,
// and what the application falls back to when the library cannot be opened.
type Memory struct {
	sources []Source
	mu      sync.Mutex
}

// NewMemory returns a store holding the placeholder sources the interface
// started with, so the tree has something to draw before a library exists.
func NewMemory() *Memory {
	return &Memory{
		sources: []Source{
			{Name: "开发", Skills: []Skill{
				{Name: "building-with-viva"}, {Name: "code-review"}, {Name: "tdd"},
			}},
			{Name: "排查", Skills: []Skill{
				{Name: "diagnosing-bugs"},
			}},
			{Name: "调研与写作", Skills: []Skill{
				{Name: "research"}, {Name: "writing-for-agents"},
			}},
		},
	}
}

// Catalog snapshots the sample data. Its contents say nothing about the
// user's installed skills, even when an example has the same name.
func (m *Memory) Catalog() Catalog {
	m.mu.Lock()
	defer m.mu.Unlock()
	sources := slices.Clone(m.sources)
	for i := range sources {
		sources[i].Skills = slices.Clone(sources[i].Skills)
	}
	return Catalog{Sources: sources, Err: ErrLibraryUnavailable}
}

func (m *Memory) CanEnable(source, skill string) error { return ErrLibraryUnavailable }

// Install records the repository as a source, naming its directory the way the
// library would. Nothing is downloaded: this is the fake.
func (m *Memory) Install(ctx context.Context, repo string, progress func(Progress)) error {
	normalized, err := NormalizeSource(repo)
	if err != nil {
		return err
	}
	m.mu.Lock()
	repo = normalized
	for _, source := range m.sources {
		if identity, err := NormalizeSource(source.Repo); err == nil && identity == normalized {
			m.mu.Unlock()
			return ErrAlreadyInstalled
		}
	}
	m.sources = append(m.sources, Source{Name: SafeName(repo), Repo: repo, InstalledAt: time.Now()})
	m.mu.Unlock()
	if progress != nil {
		progress(ProgressDone)
	}
	return nil
}

// UpdateAll reports a successful update for each source that has a repository.
// The memory store fetches nothing, so nothing about it changes.
func (m *Memory) UpdateAll(ctx context.Context, progress func(UpdateProgress)) []UpdateResult {
	var repos []string
	for _, source := range m.Catalog().Sources {
		if source.Repo != "" {
			repos = append(repos, source.Repo)
		}
	}
	results := make([]UpdateResult, 0, len(repos))
	for i, repo := range repos {
		if progress != nil {
			progress(UpdateProgress{Source: repo, Done: i, Total: len(repos), Stage: ProgressPreparing})
		}
		results = append(results, UpdateResult{Source: repo})
	}
	return results
}

// UpdateSource reports the same simulated update for a single remote source.
func (m *Memory) UpdateSource(ctx context.Context, name string, progress func(UpdateProgress)) UpdateResult {
	for _, source := range m.Catalog().Sources {
		if source.Name == name && source.Repo != "" {
			err := ctx.Err()
			if err == nil && progress != nil {
				progress(UpdateProgress{Source: source.Repo, Total: 1, Stage: ProgressPreparing})
			}
			return UpdateResult{Source: source.Repo, Err: err}
		}
	}
	return UpdateResult{Source: name, Err: ErrNoSkills}
}

// Document reads one skill's document. The memory store has no files, so it
// hands back a short one of its own for any file of any skill it holds.
func (m *Memory) Document(source, skill, file string) (Document, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.sources {
		if item.Name != source {
			continue
		}
		for _, candidate := range item.Skills {
			if candidate.Name != skill {
				continue
			}
			name, description := skill, "内存存储里的示例技能。"
			if file != "SKILL.md" {
				name, description = path.Base(file), ""
			}
			return Document{
				Name:        name,
				Description: description,
				Body:        "# " + name + "\n\n内存存储没有真实的文档。\n",
			}, nil
		}
	}
	return Document{}, ErrNoDocument
}

// OpenFolder reports that this store has no folder to show.
func (m *Memory) OpenFolder() error { return ErrUnsupported }

// SetEnabled changes the fake's skills without touching disk.
func (m *Memory) SetEnabled(source, skill string, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.sources {
		if m.sources[i].Name != source {
			continue
		}
		found := false
		for j := range m.sources[i].Skills {
			if skill == "" || m.sources[i].Skills[j].Name == skill {
				if enabled && m.sources[i].Skills[j].Expired {
					if skill != "" {
						return ErrExpired
					}
					continue
				}
				m.sources[i].Skills[j].Enabled = enabled
				found = true
			}
		}
		if found {
			return nil
		}
	}
	return ErrNoSkills
}

// SetExpired updates the fake without changing an installed document.
func (m *Memory) SetExpired(source, skill string, expired bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.sources {
		if m.sources[i].Name != source {
			continue
		}
		for j := range m.sources[i].Skills {
			item := &m.sources[i].Skills[j]
			if item.Name != skill {
				continue
			}
			item.Expired = expired
			if expired {
				item.Enabled = false
			}
			return nil
		}
	}
	return ErrNoSkills
}

func (m *Memory) OpenSkillFolder(source, skill string) error { return ErrUnsupported }

// Remove deletes a source from the in-memory library.
func (m *Memory) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, source := range m.sources {
		if source.Name == name {
			m.sources = append(m.sources[:i], m.sources[i+1:]...)
			return nil
		}
	}
	return ErrNoSkills
}
