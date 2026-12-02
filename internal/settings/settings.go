// Package settings persists application-level preferences under ~/.vam/settings.json.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/lizhian/vam/internal/storage"
)

const (
	FileName = "settings.json"

	DefaultIdleCloseMinutes = 5
	MinIdleCloseMinutes     = 1
	MaxIdleCloseMinutes     = 1440
)

// Settings holds application-level preferences.
type Settings struct {
	AutoCloseEnabled bool `json:"auto_close_enabled"`
	IdleCloseMinutes int  `json:"idle_close_minutes"`
}

// Default returns the initial settings when no configuration file exists.
func Default() Settings {
	return Settings{
		AutoCloseEnabled: false,
		IdleCloseMinutes: DefaultIdleCloseMinutes,
	}
}

// Normalize coerces unset or out-of-range fields into valid bounds.
func (s Settings) Normalize() Settings {
	if s.IdleCloseMinutes <= 0 {
		s.IdleCloseMinutes = DefaultIdleCloseMinutes
	} else if s.IdleCloseMinutes > MaxIdleCloseMinutes {
		s.IdleCloseMinutes = MaxIdleCloseMinutes
	}
	return s
}

// IdleDuration returns the normalized idle timeout duration.
func (s Settings) IdleDuration() time.Duration {
	return time.Duration(s.Normalize().IdleCloseMinutes) * time.Minute
}

// ClampMinutes constrains an explicit user-supplied minute value to [MinIdleCloseMinutes, MaxIdleCloseMinutes].
func ClampMinutes(minutes int) int {
	if minutes < MinIdleCloseMinutes {
		return MinIdleCloseMinutes
	}
	if minutes > MaxIdleCloseMinutes {
		return MaxIdleCloseMinutes
	}
	return minutes
}

// DefaultPath returns ~/.vam/settings.json.
func DefaultPath() (string, error) {
	dir, err := storage.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, FileName), nil
}

// Store reads and atomically writes settings to a JSON file.
type Store struct {
	path string
}

// NewStore returns a store backed by path. An empty path acts as an in-memory no-op store.
func NewStore(path string) *Store {
	return &Store{path: path}
}

// OpenDefault returns a store backed by ~/.vam/settings.json.
func OpenDefault() (*Store, error) {
	path, err := DefaultPath()
	if err != nil {
		return nil, err
	}
	return NewStore(path), nil
}

// Load reads settings from disk. Missing files return Default() without error;
// unreadable or malformed files return Default() alongside the error.
func (s *Store) Load() (Settings, error) {
	if s == nil || s.path == "" {
		return Default(), nil
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), fmt.Errorf("读取软件设置失败: %w", err)
	}
	var cfg Settings
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), fmt.Errorf("解析软件设置失败: %w", err)
	}
	return cfg.Normalize(), nil
}

// Save normalizes and atomically persists cfg to disk.
func (s *Store) Save(cfg Settings) error {
	if s == nil || s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(cfg.Normalize(), "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(s.path, data)
}

func atomicWrite(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}
