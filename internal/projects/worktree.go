package projects

import (
	"errors"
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
	dotGit := filepath.Join(path, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxGitPointerSize {
		return worktreeInfo{}, false
	}
	b, err := os.ReadFile(dotGit)
	if err != nil {
		return worktreeInfo{}, false
	}
	firstLine, _, _ := strings.Cut(string(b), "\n")
	rawGitDir, ok := strings.CutPrefix(strings.TrimSpace(firstLine), "gitdir:")
	if !ok {
		return worktreeInfo{}, false
	}
	rawGitDir = strings.TrimSpace(rawGitDir)
	if rawGitDir == "" {
		return worktreeInfo{}, false
	}
	if !filepath.IsAbs(rawGitDir) {
		rawGitDir = filepath.Join(path, rawGitDir)
	}
	gitDir := filepath.Clean(rawGitDir)

	commonFile := filepath.Join(gitDir, "commondir")
	commonInfo, err := os.Stat(commonFile)
	if err != nil || !commonInfo.Mode().IsRegular() || commonInfo.Size() > maxGitPointerSize {
		return worktreeInfo{}, false
	}
	cb, err := os.ReadFile(commonFile)
	if err != nil {
		return worktreeInfo{}, false
	}
	rawCommon, _, _ := strings.Cut(string(cb), "\n")
	rawCommon = strings.TrimSpace(rawCommon)
	if rawCommon == "" {
		return worktreeInfo{}, false
	}
	if !filepath.IsAbs(rawCommon) {
		rawCommon = filepath.Join(gitDir, rawCommon)
	}
	commonDir := filepath.Clean(rawCommon)

	cdInfo, err := os.Stat(commonDir)
	if err != nil || !cdInfo.IsDir() || filepath.Base(commonDir) != ".git" {
		return worktreeInfo{}, false
	}
	if isBareGitConfig(filepath.Join(commonDir, "config")) {
		return worktreeInfo{}, false
	}

	mainRepo := filepath.Dir(commonDir)
	mainInfo, err := os.Stat(mainRepo)
	if err != nil || !mainInfo.IsDir() {
		return worktreeInfo{}, false
	}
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

func readWorktreeBranch(headPath string) string {
	info, err := os.Stat(headPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxGitPointerSize {
		return ""
	}
	b, err := os.ReadFile(headPath)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	line = strings.TrimSpace(line)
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
	info, err := os.Stat(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxGitConfigSize {
		return true
	}
	b, err := os.ReadFile(configPath)
	if err != nil {
		return true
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
