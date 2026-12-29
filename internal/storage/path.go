package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

// RelativeTo returns "." for root itself, or "" for a path outside root.
// This is lexical. Callers following symlinks must resolve both paths first.
func RelativeTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return rel
}

// parentSteps lists the directories removed by each ".." in an absolute
// path. Simply cleaning the whole path would hide those dependencies.
func parentSteps(path string) []string {
	if !strings.Contains(path, "..") {
		return nil
	}
	raw := filepath.ToSlash(path) + "/"
	var dirs []string
	for offset := 0; ; {
		i := strings.Index(raw[offset:], "/../")
		if i < 0 {
			return dirs
		}
		i += offset
		dirs = append(dirs, filepath.Clean(filepath.FromSlash(raw[:i+1])))
		offset = i + 3
	}
}

// DirectoryUnused permits cleanup only when no configured path depends
// on dir. Examine the ancestors of both the original paths and each link
// target: a final EvalSymlinks can hide a required intermediate directory.
func DirectoryUnused(dir os.FileInfo, paths ...string) bool {
	return pathsIndependent(dir, true, paths...)
}

// CanReplaceSource checks live configuration before changing an installed
// source. The global link directory can temporarily be offline. Walk its
// configured path and all aliases even then. Link pruning handles availability.
func (l SkillLinks) CanReplaceSource(dir os.FileInfo, protected ...string) bool {
	return pathsIndependent(dir, false, l.root, l.dir) && DirectoryUnused(dir, protected...)
}

func pathsIndependent(dir os.FileInfo, requireOnline bool, paths ...string) bool {
	seen := make(map[string]bool)
	for i := 0; i < len(paths); i++ {
		if paths[i] == "" {
			continue
		}
		path, err := filepath.Abs(paths[i])
		if err != nil {
			return false
		}
		for ; !seen[path]; path = filepath.Dir(path) {
			seen[path] = true
			info, err := os.Lstat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil || os.SameFile(dir, info) {
				return false
			}
			if info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if requireOnline {
				if _, err := os.Stat(path); err != nil {
					return false
				}
			}
			target, err := rawLinkTarget(path)
			if err != nil {
				return false
			}
			dirs := parentSteps(target)
			if state, err := checkParents(dirs); err != nil || state != linkOwned {
				return false
			}
			paths = append(paths, dirs...)
			paths = append(paths, target)
		}
	}
	return true
}

// IsLibraryDirectory selects real, non-hidden source and skill folders.
// Hidden work directories and aliases must never become installed content.
func IsLibraryDirectory(entry os.DirEntry) bool {
	return entry.IsDir() && !strings.HasPrefix(entry.Name(), ".")
}

// SkillDirectory rejects replaced source and skill directories. The library
// root itself may be reached through a platform or user-configured alias.
func SkillDirectory(root, source, skill string) (string, error) {
	ref := domain.SkillRef{Source: source, Name: skill}
	if !ref.Valid() {
		return "", domain.ErrNoDocument
	}
	dir := root
	for _, name := range []string{source, skill} {
		dir = filepath.Join(dir, name)
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", domain.ErrNoDocument
		}
	}
	return dir, nil
}

// libraryFile returns a path relative to dir. A missing entry is normal during
// discovery. A broken link must instead mark the scan as incomplete.
func libraryFile(dir, file string) (string, error) {
	rel := filepath.FromSlash(file)
	if !filepath.IsLocal(rel) {
		return "", domain.ErrNoDocument
	}
	if filepath.Base(rel) == rel {
		info, err := os.Lstat(filepath.Join(dir, rel))
		if err != nil {
			return "", err
		}
		if info.Mode().IsRegular() {
			return rel, nil
		}
	}
	path, info, err := resolveInDirectory(dir, rel, true)
	if err != nil {
		return "", fmt.Errorf("%w：%s (%v)", domain.ErrNoDocument, filepath.Join(dir, rel), err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("技能文档不是普通文件：%s", filepath.Join(dir, path))
	}
	// A usable entry must also work through its original path, including
	// trailing separators and the platform's limit on symbolic links.
	reached, err := os.Stat(filepath.Join(dir, rel))
	if err != nil || !os.SameFile(reached, info) {
		return "", domain.ErrNoDocument
	}
	return path, nil
}

// A final EvalSymlinks check misses links that leave the directory and return
// through a backup that will be deleted. Walk each component in an os.Root.
// Legacy documents can use absolute links within the root. A moved path
// can prove its earlier reachability only through relative links.
func resolveInDirectory(dir, rel string, allowAbsolute bool) (string, os.FileInfo, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	base := "."
	remaining := filepath.ToSlash(rel)
	for links := 0; remaining != ""; {
		part, rest, _ := strings.Cut(remaining, "/")
		remaining = rest
		next := filepath.Join(base, part)
		if !filepath.IsLocal(next) {
			return "", nil, domain.ErrNoDocument
		}
		info, err := root.Lstat(next)
		if err != nil {
			return "", nil, err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			if remaining == "" {
				return next, info, nil
			}
			if !info.IsDir() {
				return "", nil, domain.ErrNoDocument
			}
			base = next
			continue
		}
		links++
		// Bound cycles as in filepath.EvalSymlinks.
		if links > 255 {
			return "", nil, domain.ErrNoDocument
		}
		target, err := root.Readlink(next)
		if err != nil {
			return "", nil, err
		}
		remaining = filepath.ToSlash(target)
		if filepath.IsAbs(target) {
			if !allowAbsolute {
				return "", nil, domain.ErrNoDocument
			}
			base = "."
			remaining, err = absoluteInternalTarget(dir, remaining)
			if err != nil {
				return "", nil, err
			}
		}
		if rest != "" {
			remaining += "/" + rest
		}
	}
	return "", nil, domain.ErrNoDocument
}

// Recognize the configured root and its physical spelling. Keep ".."
// intact until all preceding links have been resolved.
func absoluteInternalTarget(dir, target string) (string, error) {
	under := func(root string) (string, bool) {
		root = filepath.ToSlash(root)
		if target == root {
			return ".", true
		}
		rel, ok := strings.CutPrefix(target, root+"/")
		// Repeated separators must never turn an internal path back into
		// an absolute target when it is made portable for a directory move.
		return strings.TrimLeft(rel, "/"), ok
	}
	if rel, ok := under(dir); ok {
		return rel, nil
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	rel, ok := under(real)
	if !ok {
		return "", domain.ErrNoDocument
	}
	return rel, nil
}

func CheckSkillDocument(dir string) error {
	_, err := libraryFile(dir, domain.SkillFile)
	return err
}

// OpenLibraryFile confines a document to its skill, or URL metadata to its
// source. Both must remain readable after adjacent backups are removed.
func OpenLibraryFile(dir, file string) (*os.File, error) {
	name, err := libraryFile(dir, file)
	if err != nil {
		return nil, err
	}
	return os.OpenInRoot(dir, name)
}
