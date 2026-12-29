package instructions

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/lizhian/vam/internal/storage"
)

var (
	ErrConflict   = errors.New("AGENTS.md 已被外部修改，生成已暂停")
	errNotClaimed = errors.New("尚未接管输出文件")
)

// Observation binds a resolution choice to the exact external version shown.
type Observation struct {
	Digest  string
	Body    []byte
	Missing bool
}

type Config struct {
	Root, Target     string
	RequireTargetDir bool // Project roots are owned by the user.
	// RequireSnapshot is consulted only when the snapshot is missing. Existing
	// references rule out first-use initialization.
	RequireSnapshot func() bool
}

type Store struct {
	Config Config
	Data   Snapshot
	loaded bool
}

type View struct {
	Hidden      bool    `json:"hidden,omitempty"`
	EditorSplit float32 `json:"editor_split,omitempty"`
	Mode        string  `json:"mode"`
	Selected    string  `json:"selected"`
	Width       float32 `json:"width"`
}

// Open only reads. First-use initialization is explicit, so navigation and tests
// never claim a user's target merely by constructing a window.
func Open(config Config) (*Store, error) {
	s := &Store{Config: config}
	var err error
	s.Data, err = config.ReadSnapshot()
	if errors.Is(err, os.ErrNotExist) {
		if config.RequireSnapshot != nil && config.RequireSnapshot() {
			return s, fmt.Errorf("无法确认指令库为首次使用，请检查项目配置或恢复指令库后重试：%w", err)
		}
		s.Data.Version = snapshotVersion
		err = nil
	}
	s.loaded = err == nil
	return s, err
}

// ReadSnapshot reads only persisted data. Consumers of existing references
// must distinguish a missing library from a saved library with zero items.
func (c Config) ReadSnapshot() (Snapshot, error) {
	var data Snapshot
	b, err := os.ReadFile(c.path())
	if err != nil {
		return Snapshot{}, err
	}
	if err = json.Unmarshal(b, &data); err != nil {
		return Snapshot{}, fmt.Errorf("读取指令库: %w", err)
	}
	if data.Version == 1 {
		if err = migrateV1(b, &data); err != nil {
			return Snapshot{}, err
		}
	}
	if err = data.Validate(); err != nil {
		return Snapshot{}, err
	}
	return data, nil
}

func (c Config) path() string { return filepath.Join(c.Root, "library.json") }

func (s *Store) Save() error {
	if !s.loaded {
		return errors.New("指令库未成功读取，禁止覆盖")
	}
	if err := s.Data.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.Data, "", "  ")
	if err != nil {
		return err
	}
	// Checking the actual bytes keeps no second mutable copy and still
	// repairs a deleted snapshot before any output is written.
	path := s.Config.path()
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if bytes.Equal(current, b) {
		return nil
	}
	return storage.WriteFileAtomic(path, b)
}

func digest(b []byte) string {
	v := sha256.Sum256(b)
	return hex.EncodeToString(v[:])
}

func (s *Store) Observe() (Observation, error) {
	b, err := os.ReadFile(s.Config.Target)
	if errors.Is(err, os.ErrNotExist) {
		return Observation{Digest: "missing", Missing: true}, nil
	}
	if err != nil {
		return Observation{}, err
	}
	return Observation{Digest: digest(b), Body: b}, nil
}

// Initialize claims a global target on first use and resumes any pending
// generation. Project callers must use their confirmed observation instead.
func (s *Store) Initialize() error {
	if s.Data.Initialized {
		_, err := s.SaveAndGenerate()
		return err
	}
	if err := s.claim(nil); err != nil {
		return err
	}
	return s.generateSaved()
}

// ClaimConfirmed saves the original project content without generating an
// intermediate file before the selected shared snippets have been appended.
func (s *Store) ClaimConfirmed(confirmed Observation) error {
	if s.Data.Initialized {
		return nil
	}
	return s.claim(&confirmed)
}

func (s *Store) claim(confirmed *Observation) error {
	if !s.loaded {
		return errors.New("指令库读取失败")
	}
	current, err := s.Observe()
	if err != nil {
		return err
	}
	if confirmed != nil && current.Digest != confirmed.Digest {
		return ErrConflict
	}
	if !utf8.Valid(current.Body) {
		return errors.New("已有 AGENTS.md 必须为 UTF-8，未接管")
	}
	before := s.Data
	if len(current.Body) > 0 {
		id := s.Data.Add("原有指令", string(current.Body))
		s.Data.Enable(id, true)
	}
	s.Data.Initialized = true
	s.Data.Baseline = current.Digest
	if err := s.Save(); err != nil {
		s.Data = before
		return err
	}
	return nil
}

func (s *Store) conflict() error {
	s.Data.Paused = true
	if err := s.Save(); err != nil {
		return errors.Join(ErrConflict, err)
	}
	return ErrConflict
}

// SaveAndGenerate distinguishes failure to persist a draft from failure to
// generate the derived file. Projects can use the saved source in the latter case.
func (s *Store) SaveAndGenerate() (saved bool, err error) {
	if err := s.Save(); err != nil {
		return false, err
	}
	if !s.Data.Initialized {
		return true, errNotClaimed
	}
	return true, s.generateSaved()
}

func (s *Store) generateSaved() error {
	current, err := s.Observe()
	if err != nil {
		return err
	}
	if s.Data.Paused {
		return ErrConflict
	}
	// Pending is durable before output. Either digest is recoverable after a crash.
	if s.Data.Pending != "" && current.Digest == s.Data.Pending {
		s.Data.Baseline = current.Digest
		s.Data.Pending = ""
		if err = s.Save(); err != nil {
			return err
		}
	}
	if current.Digest != s.Data.Baseline {
		return s.conflict()
	}
	body := []byte(s.Data.Merge())
	next := digest(body)
	if current.Digest == next {
		if s.Data.Pending == "" {
			return nil
		}
		s.Data.Pending = ""
		return s.Save()
	}
	s.Data.Pending = next
	if err = s.Save(); err != nil {
		return err
	}
	check, err := s.Observe()
	if err != nil {
		return err
	}
	if check.Digest != current.Digest {
		return s.conflict()
	}
	write := storage.WriteFileAtomic
	if s.Config.RequireTargetDir {
		write = storage.WriteFileAtomicInDir
	}
	if err = write(s.Config.Target, body); err != nil {
		return err
	}
	s.Data.Baseline = next
	s.Data.Pending = ""
	return s.Save()
}

// Resolve reports a saved decision separately from a failed output. Once a
// decision is durable, retry generation without importing the same body twice.
func (s *Store) Resolve(observed Observation, keep bool) (saved bool, err error) {
	if !s.Data.Initialized {
		return false, errNotClaimed
	}
	now, err := s.Observe()
	if err != nil {
		return false, err
	}
	if now.Digest != observed.Digest {
		return false, s.conflict()
	}
	if !s.Data.Paused && now.Digest == s.Data.Baseline {
		return s.SaveAndGenerate()
	}
	before := s.Data
	if keep && !now.Missing {
		if !utf8.Valid(now.Body) {
			return false, errors.New("外部 AGENTS.md 必须为 UTF-8，未导入")
		}
		s.Data.Add("外部修改的指令", string(now.Body))
	}
	s.Data.Baseline = now.Digest
	s.Data.Pending = ""
	s.Data.Paused = false
	saved, err = s.SaveAndGenerate()
	if !saved {
		s.Data = before
	}
	return saved, err
}

// LoadView reads optional editor preferences. The editor supplies defaults
// for absent, unreadable and out-of-range settings.
func (s *Store) LoadView() View {
	b, err := os.ReadFile(filepath.Join(s.Config.Root, "view.json"))
	var view View
	if err != nil || json.Unmarshal(b, &view) != nil {
		return View{}
	}
	return view
}

func (s *Store) SaveView(v View) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return storage.WriteFileAtomic(filepath.Join(s.Config.Root, "view.json"), b)
}

// UpToDate reports whether the durable generation baseline matches this library.
// It does not read the target: external edits are checked before writes and at startup.
func (s *Store) UpToDate() bool {
	return s.Data.Initialized && !s.Data.Paused && s.Data.Pending == "" && s.Data.Baseline == digest([]byte(s.Data.Merge()))
}
