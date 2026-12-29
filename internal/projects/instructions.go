package projects

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lizhian/vam/internal/instructions"
)

const sharedPrefix = "shared:"

var ErrTakeover = errors.New("需要确认接管项目 AGENTS.md")

func (m *Manager) output(path string) (*instructions.Store, error) {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
	return instructions.Open(instructions.Config{Root: filepath.Join(m.config.Root, "outputs", key), Target: filepath.Join(path, "AGENTS.md")})
}

func (m *Manager) shared() (*instructions.Store, error) {
	if m.config.Instructions.Root == "" {
		return &instructions.Store{Data: instructions.Snapshot{Version: 2}}, nil
	}
	return instructions.Open(m.config.Instructions)
}

func selectedIDs(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func (m *Manager) instructionView(path string, v *View) error {
	shared, err := m.shared()
	if err != nil {
		return err
	}
	s := m.data.Projects[path]
	var ids map[string]bool
	if s != nil {
		ids = selectedIDs(s.Snippets)
	}
	for _, n := range shared.Data.Ordered() {
		selected := ids[n.ID]
		v.Snippets = append(v.Snippets, Snippet{ID: n.ID, Name: n.Name, Body: n.Body, Global: n.Enabled, Selected: selected, Enabled: n.Enabled || selected})
	}
	out, err := m.output(path)
	if err != nil {
		return err
	}
	v.Initialized = out.Data.Initialized
	v.Paused = out.Data.Paused
	for _, n := range out.Data.Snippets {
		if !strings.HasPrefix(n.ID, sharedPrefix) {
			v.Retained = append(v.Retained, n)
		}
	}
	return nil
}

func (m *Manager) Observe(path string) (instructions.Observation, error) {
	if err := existing(path); err != nil {
		return instructions.Observation{}, err
	}
	out, err := m.output(path)
	if err != nil {
		return instructions.Observation{}, err
	}
	return out.Observe()
}

// Takeover binds explicit confirmation to the version shown to the user.
func (m *Manager) Takeover(path string, observed instructions.Observation) error {
	return m.takeover(path, observed, "")
}

// TakeoverSnippet persists the confirmed selection before any output is generated.
func (m *Manager) TakeoverSnippet(path string, observed instructions.Observation, id string) error {
	shared, err := m.shared()
	if err != nil {
		return err
	}
	n := shared.Data.Snippet(id)
	if n == nil || n.Enabled {
		return errors.New("片段不存在或已全局启用")
	}
	return m.takeover(path, observed, id)
}

func (m *Manager) takeover(path string, observed instructions.Observation, id string) error {
	if err := existing(path); err != nil {
		return err
	}
	out, err := m.output(path)
	if err != nil {
		return err
	}
	now, err := out.Observe()
	if err != nil {
		return err
	}
	if now.Digest != observed.Digest {
		return instructions.ErrConflict
	}
	s := m.editSelection(path)
	s.Instructions = true
	if id != "" {
		s.Snippets = choose(s.Snippets, id, true)
	}
	observed.Body = slices.Clone(observed.Body)
	s.Takeover = &observed
	if err = m.saveSelection(path, s); err != nil {
		return err
	}
	return m.syncInstructions(path)
}

func (m *Manager) SetSnippet(path, id string, on bool) error {
	if err := existing(path); err != nil {
		return err
	}
	shared, err := m.shared()
	if err != nil {
		return err
	}
	n := shared.Data.Snippet(id)
	if n == nil {
		return errors.New("片段不存在")
	}
	if n.Enabled {
		return errors.New("全局继承项不能在项目中修改")
	}
	out, err := m.output(path)
	if err != nil {
		return err
	}
	if !out.Data.Initialized {
		return ErrTakeover
	}
	s := m.editSelection(path)
	s.Instructions = true
	s.Snippets = choose(s.Snippets, id, on)
	if err = m.saveSelection(path, s); err != nil {
		return err
	}
	return m.syncInstructions(path)
}

func (m *Manager) syncInstructions(path string) error {
	s := m.editSelection(path)
	out, err := m.output(path)
	if err != nil {
		return err
	}
	if !out.Data.Initialized {
		if s.Takeover == nil {
			return ErrTakeover
		}
		now, err := out.Observe()
		if err != nil {
			return err
		}
		if now.Digest != s.Takeover.Digest {
			return instructions.ErrConflict
		}
		if err = out.Initialize(); err != nil {
			return err
		}
	}
	s.Takeover = nil
	shared, err := m.shared()
	if err != nil {
		return err
	}
	// Retained project-only instructions stay first; shared bodies are refreshed by stable identity.
	out.Data.Snippets = slices.DeleteFunc(out.Data.Snippets, func(n instructions.Snippet) bool { return strings.HasPrefix(n.ID, sharedPrefix) })
	for i := range out.Data.Snippets {
		out.Data.Snippets[i].Order = i
	}
	var kept []string
	selected := selectedIDs(s.Snippets)
	for _, n := range shared.Data.Ordered() {
		if !selected[n.ID] {
			continue
		}
		kept = append(kept, n.ID)
		if n.Enabled {
			continue
		}
		copy := *n
		copy.ID = sharedPrefix + n.ID
		copy.Enabled = true
		copy.Order = len(out.Data.Snippets)
		out.Data.Snippets = append(out.Data.Snippets, copy)
	}
	s.Snippets = kept
	if err = m.saveSelection(path, s); err != nil {
		return err
	}
	return out.Generate()
}

func (m *Manager) Resolve(path string, observed instructions.Observation, keep bool) error {
	if err := existing(path); err != nil {
		return err
	}
	out, err := m.output(path)
	if err != nil {
		return err
	}
	if err = out.Resolve(observed, keep); err != nil {
		return err
	}
	if m.data.Projects[path] != nil {
		return m.syncInstructions(path)
	}
	return nil
}
