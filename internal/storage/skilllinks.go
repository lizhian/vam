package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/lizhian/vam/internal/domain"
)

func linkName(source, skill, separator string) string {
	return "vam" + separator + source + separator + skill
}

// SkillLinks manages links to one library. Source and skill are validated
// directory names. Eligibility and the user's selection belong to the caller.
type SkillLinks struct {
	root, dir string
	project   bool
}

func GlobalLinks(root, enabledDir string) SkillLinks {
	return SkillLinks{root: root, dir: enabledDir}
}

func ProjectLinks(root, project string) SkillLinks {
	return SkillLinks{root: root, dir: filepath.Join(project, ".agents", "skills"), project: true}
}

var errLinkedDir = errors.New("技能目录不是独立目录，保留原内容")

// Never create the project root or follow a redirected .agents or skills
// directory. A global directory is explicitly configured and can be shared.
func (l SkillLinks) checkDir(create bool) error {
	if l.dir == "" {
		return domain.ErrUnsupported
	}
	if !l.project {
		if create {
			return os.MkdirAll(l.dir, 0o700)
		}
		return nil
	}
	for _, dir := range []string{filepath.Dir(l.dir), l.dir} {
		info, err := os.Lstat(dir)
		if create && errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(dir, 0o700); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%w：%s", errLinkedDir, dir)
		}
	}
	return nil
}

func (l SkillLinks) path(source, skill string) string {
	return filepath.Join(l.dir, linkName(source, skill, "@"))
}

// Ownership must survive removal of the target. Never EvalSymlinks here.
func linkTarget(link string) (string, error) {
	target, err := os.Readlink(link)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(link), target)
	}
	return filepath.Clean(target), nil
}

type linkState uint8

const (
	linkMissing linkState = iota
	linkOwned
	linkForeign
)

// ENOENT can mean a missing link or an offline parent symlink. A write
// may rely on absence only if the closest existing ancestor is reachable.
func checkLinkParent(dir string) error {
	for {
		info, err := os.Lstat(dir)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				_, err = os.Stat(dir)
			}
			return err
		}
		parent := filepath.Dir(dir)
		if !errors.Is(err, os.ErrNotExist) || dir == parent {
			return err
		}
		dir = parent
	}
}

func inspectLink(link, target string) (linkState, error) {
	info, err := statGeneratedName(link)
	if errors.Is(err, os.ErrNotExist) {
		return linkMissing, checkLinkParent(filepath.Dir(link))
	}
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return linkForeign, nil
	}
	actual, err := linkTarget(link)
	if err != nil {
		return 0, err
	}
	if actual == target {
		return linkOwned, nil
	}
	return linkForeign, nil
}

// Enabled requires both an owned link and a usable skill document.
func (l SkillLinks) Enabled(source, skill string) bool {
	if l.checkDir(false) != nil {
		return false
	}
	link := l.path(source, skill)
	// Reads need no proof of absence. Missing and offline both mean off.
	actual, err := linkTarget(link)
	if err != nil {
		return false
	}
	dir, err := SkillDirectory(l.root, source, skill)
	if err != nil || actual != dir {
		return false
	}
	target, err := os.Stat(dir)
	if err != nil {
		return false
	}
	reached, err := os.Stat(link)
	return err == nil && os.SameFile(target, reached) && CheckSkillDocument(dir) == nil
}

// Link prefixes and former separators can make a generated name longer
// than any legal entry. Check its parent before treating it as absent: the
// same error may instead mean that the whole path exceeds the platform limit.
func statGeneratedName(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if !errors.Is(err, syscall.ENAMETOOLONG) {
		return info, err
	}
	entries, readErr := os.ReadDir(filepath.Dir(path))
	if readErr != nil {
		return nil, readErr
	}
	name := filepath.Base(path)
	for _, entry := range entries {
		if entry.Name() == name {
			return nil, err
		}
	}
	return nil, os.ErrNotExist
}

// Set reports conflicts even when disabling. Repeating a successful change is safe.
func (l SkillLinks) Set(source, skill string, on bool) error {
	if err := l.checkDir(on); err != nil {
		if !on && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	link := l.path(source, skill)
	target := filepath.Join(l.root, source, skill)
	state, err := inspectLink(link, target)
	if err != nil {
		return err
	}
	if state == linkMissing {
		if !on {
			return nil
		}
		// A project can be working from an older library snapshot.
		if l.project {
			if _, err := SkillDirectory(l.root, source, skill); err != nil {
				return err
			}
			if err := CheckSkillDocument(target); err != nil {
				return err
			}
		}
		return os.Symlink(target, link)
	}
	if state == linkForeign {
		return fmt.Errorf("路径已被占用，保留原内容：%s", link)
	}
	if on {
		return nil
	}
	return os.Remove(link)
}

// RemoveIfOwned ignores foreign entries. An unreadable link is different:
// the caller needs that error to keep its cleanup record for another attempt.
func (l SkillLinks) RemoveIfOwned(source, skill string) error {
	if l.dir == "" {
		return nil
	}
	if err := l.checkDir(false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return removeOwnedLink(l.path(source, skill), filepath.Join(l.root, source, skill))
}

func removeOwnedLink(link, target string) error {
	state, err := inspectLink(link, target)
	if err != nil || state != linkOwned {
		return err
	}
	return os.Remove(link)
}
