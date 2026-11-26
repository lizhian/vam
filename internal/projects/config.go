package projects

import (
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/storage"
)

func DefaultConfig(shared instructions.Config) (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}
	dir, err := storage.Dir()
	if err != nil {
		return Config{}, err
	}
	legacyDir, err := storage.LegacyDir()
	if err != nil {
		return Config{}, err
	}
	if shared.Root == "" {
		shared, err = instructions.DefaultConfig()
		if err != nil {
			return Config{}, err
		}
	}
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	pi := os.Getenv("PI_CODING_AGENT_DIR")
	if pi == "" {
		pi = filepath.Join(home, ".pi", "agent")
	}
	return Config{Root: filepath.Join(dir, "projects"), Skills: filepath.Join(dir, "skills"), LegacySkills: filepath.Join(legacyDir, "skills"), Codex: codex, Pi: pi, Instructions: shared}, nil
}
