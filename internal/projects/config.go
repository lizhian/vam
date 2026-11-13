package projects

import (
	"github.com/lizhian/viva-agents-manager/internal/instructions"
	"os"
	"path/filepath"
)

func DefaultConfig(shared instructions.Config) (Config, error) {
	home, err := os.UserHomeDir()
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
	return Config{Root: filepath.Join(home, ".viva-agents-manager", "projects"), Skills: filepath.Join(home, ".viva-agents-manager", "skills"), Codex: codex, Pi: pi, Instructions: shared}, nil
}
