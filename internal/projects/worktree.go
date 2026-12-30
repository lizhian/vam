package projects

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxGitPointerSize = 64 * 1024
	maxGitConfigSize  = 1 << 20
)

type worktreeInfo struct {
	MainRepo string
	Branch   string
}

// resolveWorktree checks whether path itself is a Git linked worktree root
// belonging to an existing non-bare main repository. It uses filesystem metadata
// only and never spawns git subprocesses.
func resolveWorktree(path string) (worktreeInfo, bool) {
	gitDir := pointerPath(path, ".git", "gitdir:")
	if gitDir == "" {
		return worktreeInfo{}, false
	}
	commonDir := pointerPath(gitDir, "commondir", "")
	if filepath.Base(commonDir) != ".git" {
		return worktreeInfo{}, false
	}
	cdInfo, err := os.Stat(commonDir)
	if err != nil || !cdInfo.IsDir() {
		return worktreeInfo{}, false
	}
	if isBareGitConfig(filepath.Join(commonDir, "config")) {
		return worktreeInfo{}, false
	}

	mainRepo := filepath.Dir(commonDir)
	if canonicalPath(mainRepo) == canonicalPath(path) {
		return worktreeInfo{}, false
	}

	return worktreeInfo{
		MainRepo: mainRepo,
		Branch:   readWorktreeBranch(filepath.Join(gitDir, "HEAD")),
	}, true
}

func canonicalPath(path string) string {
	path = filepath.Clean(path)
	if realPath, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(realPath)
	}
	return path
}

// A worktree must have its own regular .git pointer. Metadata in the Git
// admin directory may be linked. Bound the actual read as well as the stat.
func readGitFile(path string, limit int64) ([]byte, error) {
	stat := os.Stat
	if filepath.Base(path) == ".git" {
		stat = os.Lstat
	}
	info, err := stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, os.ErrInvalid
	}
	return data, err
}

func pointerLine(path string) string {
	data, err := readGitFile(path, maxGitPointerSize)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line)
}

func pointerPath(dir, file, prefix string) string {
	raw, ok := strings.CutPrefix(pointerLine(filepath.Join(dir, file)), prefix)
	raw = strings.TrimSpace(raw)
	if !ok || raw == "" {
		return ""
	}
	if !filepath.IsAbs(raw) {
		return filepath.Join(dir, raw)
	}
	return filepath.Clean(raw)
}

func readWorktreeBranch(headPath string) string {
	line := pointerLine(headPath)
	rest, ok := strings.CutPrefix(line, "ref:")
	if !ok {
		return ""
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(rest), "refs/heads/")
	if !ok {
		return ""
	}
	return branch
}

func isBareGitConfig(configPath string) bool {
	b, err := readGitFile(configPath, maxGitConfigSize)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	inCore := false
	bare := false
	for rawLine := range strings.SplitSeq(string(b), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			if end := strings.IndexByte(line, ']'); end >= 0 {
				section := strings.TrimSpace(line[1:end])
				inCore = strings.EqualFold(section, "core")
			} else {
				inCore = false
			}
			continue
		}
		if !inCore {
			continue
		}
		key, rawVal, hasEq := strings.Cut(line, "=")
		key = strings.TrimSpace(stripConfigComment(key))
		if !strings.EqualFold(key, "bare") {
			continue
		}
		if !hasEq {
			bare = true
			continue
		}
		val := strings.TrimSpace(stripConfigComment(rawVal))
		val = strings.Trim(val, `"'`)
		val = strings.TrimSpace(val)
		switch strings.ToLower(val) {
		case "true", "yes", "on", "1":
			bare = true
		case "false", "no", "off", "0", "":
			bare = false
		}
	}
	return bare
}

func stripConfigComment(s string) string {
	inQuote := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inQuote {
			escaped = true
			continue
		}
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && (c == '#' || c == ';') {
			return s[:i]
		}
	}
	return s
}
