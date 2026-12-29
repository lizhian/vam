package projects

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lizhian/vam/internal/instructions"
)

const sharedPrefix = "shared:"

var ErrTakeover = errors.New("需要确认接管项目 AGENTS.md")

func (m *Manager) output(path string) (*instructions.Store, error) {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
	return instructions.Open(instructions.Config{
		Root:             filepath.Join(m.config.Root, "outputs", key),
		Target:           filepath.Join(path, "AGENTS.md"),
		RequireTargetDir: true,
	})
}

// UsesSharedSnippets includes projects that are currently offline.
func (m *Manager) UsesSharedSnippets() bool {
	for _, s := range m.data.Projects {
		if len(s.Snippets) > 0 {
			return true
		}
	}
	return false
}

// Project generation consumes saved data only. A missing file is normal
// before first use, but cannot authorize removing previously selected IDs.
type sharedLibrary struct {
	ordered []*instructions.Snippet
	err     error
}

func (m *Manager) shared() sharedLibrary {
	if m.config.Instructions.Root == "" {
		return sharedLibrary{err: os.ErrNotExist}
	}
	data, err := m.config.Instructions.ReadSnapshot()
	if err != nil {
		return sharedLibrary{err: err}
	}
	return sharedLibrary{ordered: data.Ordered()}
}

func (l sharedLibrary) check(s *selection) error {
	if errors.Is(l.err, os.ErrNotExist) && (s == nil || len(s.Snippets) == 0) {
		return nil
	}
	return l.err
}

func (shared sharedLibrary) selectable(id string) error {
	for _, n := range shared.ordered {
		if n.ID == id {
			if n.Enabled {
				return errors.New("全局继承项不能在项目中修改")
			}
			return nil
		}
	}
	return errors.New("片段不存在")
}

func selectedIDs(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func (m *Manager) instructionView(path string, v *View) error {
	s := m.data.Projects[path]
	shared := m.shared()
	if err := shared.check(s); err != nil {
		return err
	}
	var ids map[string]bool
	if s != nil {
		ids = selectedIDs(s.Snippets)
	}
	for _, n := range shared.ordered {
		state := Activation{Global: n.Enabled, Selected: ids[n.ID]}
		state.Enabled = state.Global || state.Selected
		v.Snippets = append(v.Snippets, Snippet{ID: n.ID, Name: n.Name, Body: n.Body, Activation: state})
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
	path = filepath.Clean(path)
	if err := existing(path); err != nil {
		return instructions.Observation{}, err
	}
	out, err := m.output(path)
	if err != nil {
		return instructions.Observation{}, err
	}
	return out.Observe()
}

func (m *Manager) writableOutput(path string, shared sharedLibrary) (*instructions.Store, error) {
	if err := existing(path); err != nil {
		return nil, err
	}
	if err := shared.check(m.data.Projects[path]); err != nil {
		return nil, err
	}
	return m.output(path)
}

// Takeover binds explicit confirmation to the version shown to the user.
func (m *Manager) Takeover(path string, observed instructions.Observation) error {
	return m.takeover(path, observed, "")
}

// TakeoverSnippet persists the confirmed selection before any output is generated.
func (m *Manager) TakeoverSnippet(path string, observed instructions.Observation, id string) error {
	if id == "" {
		return errors.New("片段不存在或已全局启用")
	}
	return m.takeover(path, observed, id)
}

func (m *Manager) takeover(path string, observed instructions.Observation, id string) error {
	path = filepath.Clean(path)
	shared := m.shared()
	out, err := m.writableOutput(path, shared)
	if err != nil {
		return err
	}
	if id != "" && shared.selectable(id) != nil {
		return errors.New("片段不存在或已全局启用")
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
	return m.generate(path, out, shared)
}

func (m *Manager) SetSnippet(path, id string, on bool) error {
	path = filepath.Clean(path)
	shared := m.shared()
	out, err := m.writableOutput(path, shared)
	if err != nil {
		return err
	}
	if err := shared.selectable(id); err != nil {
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
	return m.generate(path, out, shared)
}

func (m *Manager) syncInstructions(path string, shared sharedLibrary) error {
	out, err := m.writableOutput(path, shared)
	if err != nil {
		return err
	}
	return m.generate(path, out, shared)
}

func (m *Manager) generate(path string, out *instructions.Store, shared sharedLibrary) error {
	if !out.Data.Initialized {
		confirmed := m.data.Projects[path].Takeover
		if confirmed == nil {
			return ErrTakeover
		}
		if err := out.ClaimConfirmed(*confirmed); err != nil {
			return err
		}
	}
	if err := m.compose(path, out, shared); err != nil {
		return err
	}
	_, err := out.SaveAndGenerate()
	return err
}

// compose refreshes project-only copies before either generation or conflict
// resolution. Never publish the previous shared bodies as an intermediate file.
func (m *Manager) compose(path string, out *instructions.Store, shared sharedLibrary) error {
	s := m.editSelection(path)
	s.Takeover = nil
	// Retained project-only instructions stay first; shared bodies are refreshed by stable identity.
	out.Data.Snippets = slices.DeleteFunc(out.Data.Snippets, func(n instructions.Snippet) bool { return strings.HasPrefix(n.ID, sharedPrefix) })
	for i := range out.Data.Snippets {
		out.Data.Snippets[i].Order = i
	}
	var kept []string
	selected := selectedIDs(s.Snippets)
	for _, n := range shared.ordered {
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
	return m.saveSelection(path, s)
}

func (m *Manager) Resolve(path string, observed instructions.Observation, keep bool) error {
	path = filepath.Clean(path)
	shared := m.shared()
	out, err := m.writableOutput(path, shared)
	if err != nil {
		return err
	}
	if m.data.Projects[path] == nil || !out.Data.Initialized {
		return ErrTakeover
	}
	if err := m.compose(path, out, shared); err != nil {
		return err
	}
	_, err = out.Resolve(observed, keep)
	return err
}
