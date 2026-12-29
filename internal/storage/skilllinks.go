package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// A managed name and its expected target stay paired through preflight,
// migration, cleanup and rollback.
type skillLink struct{ path, target string }

func (l SkillLinks) link(source, skill, sep string) skillLink {
	return skillLink{path: filepath.Join(l.dir, linkName(source, skill, sep)), target: filepath.Join(l.root, source, skill)}
}

// Ownership must survive a missing skill, but lexical cleaning must
// never turn a redirected parent into an owned path. Check each ".."
// against the OS before losing that information. Ordinary direct targets
// require no additional lookups.
func linkTarget(link string) (target string, traversable bool, err error) {
	raw, err := os.Readlink(link)
	if err != nil {
		return "", false, err
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Dir(link) + string(filepath.Separator) + raw
	}
	target = filepath.Clean(raw)
	if !strings.Contains(raw, "..") {
		return target, true, nil
	}
	path := filepath.ToSlash(raw) + "/"
	for offset := 0; ; {
		i := strings.Index(path[offset:], "/../")
		if i < 0 {
			return target, true, nil
		}
		i += offset
		offset = i + 3
		step := filepath.FromSlash(path[:offset])
		reached, err := os.Stat(step)
		if errors.Is(err, os.ErrNotExist) {
			// A missing intermediate component does not make a link
			// usable evidence for migration. A dangling redirect is foreign.
			before, statErr := os.Lstat(filepath.FromSlash(path[:i]))
			if statErr == nil && before.Mode()&os.ModeSymlink != 0 {
				return "", false, nil
			}
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				return "", false, statErr
			}
			return target, false, nil
		}
		if err != nil {
			return "", false, err
		}
		expected, err := os.Stat(filepath.Clean(step))
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		if !os.SameFile(reached, expected) {
			return "", false, nil
		}
	}
}

type linkState uint8

const (
	linkMissing linkState = iota
	linkOwned
	linkDangling // canonical target currently absent, e.g. after a directory rename
	linkBroken   // an intermediate component is missing
	linkForeign
)

func (state linkState) owned() bool {
	return state == linkOwned || state == linkDangling || state == linkBroken
}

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

func (link skillLink) inspect() (linkState, error) {
	info, err := statGeneratedName(link.path)
	if errors.Is(err, os.ErrNotExist) {
		return linkMissing, checkLinkParent(filepath.Dir(link.path))
	}
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return linkForeign, nil
	}
	return link.destination()
}

// A lexically owned link can be broken (missing/..) or reach a different
// tree. Broken links are still ours to repair or remove. Redirects are not.
func (link skillLink) destination() (linkState, error) {
	actual, traversable, err := linkTarget(link.path)
	if err != nil {
		return 0, err
	}
	if actual != link.target {
		return linkForeign, nil
	}
	if !traversable {
		return linkBroken, nil
	}
	reached, err := os.Stat(link.path)
	if errors.Is(err, os.ErrNotExist) {
		return linkDangling, nil
	}
	if err != nil {
		return 0, err
	}
	expected, err := os.Stat(link.target)
	if errors.Is(err, os.ErrNotExist) {
		return linkForeign, nil
	}
	if err != nil {
		return 0, err
	}
	if !os.SameFile(reached, expected) {
		return linkForeign, nil
	}
	return linkOwned, nil
}

// Enabled requires both an owned link and a usable skill document.
func (l SkillLinks) Enabled(source, skill string) bool {
	if l.checkDir(false) != nil {
		return false
	}
	// Reads need no proof of absence. Missing and offline both mean off.
	state, err := l.link(source, skill, "@").destination()
	if err != nil || state != linkOwned {
		return false
	}
	dir, err := SkillDirectory(l.root, source, skill)
	return err == nil && CheckSkillDocument(dir) == nil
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

// A current global link can be the last evidence of the remote identity,
// even if another document prevented migration of the complete source.
func (l SkillLinks) preserveCurrentName(source string) error {
	if repo := domain.RepoOf(source); repo != "" {
		return RecordSourceAddress(filepath.Join(l.root, source), repo)
	}
	return nil
}

// Set reports conflicts even when disabling. Repeating a successful change is safe.
func (l SkillLinks) Set(source, skill string, on bool) error {
	if err := l.checkDir(on); err != nil {
		if !on && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	link := l.link(source, skill, "@")
	state, err := link.inspect()
	if err != nil {
		return err
	}
	if state == linkForeign {
		return fmt.Errorf("路径已被占用，保留原内容：%s", link.path)
	}
	if !on {
		if state == linkMissing {
			return nil
		}
		if !l.project {
			if err := l.preserveCurrentName(source); err != nil {
				return err
			}
		}
		return os.Remove(link.path)
	}
	// Projects may be applying an older snapshot, including to an existing link.
	if l.project {
		if _, err := SkillDirectory(l.root, source, skill); err != nil {
			return err
		}
		if err := CheckSkillDocument(link.target); err != nil {
			return err
		}
	}
	if state == linkMissing {
		return os.Symlink(link.target, link.path)
	}
	return link.ensureUsable(state)
}

// Repair an owned link only after the source is at its final location.
func (link skillLink) ensureUsable(state linkState) error {
	if state == linkOwned {
		return nil
	}
	if state == linkBroken {
		if _, err := os.Stat(link.target); err != nil {
			return err
		}
		return link.replace(link.target)
	}
	return fmt.Errorf("软链目标不可用：%s", link.path)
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
	return l.link(source, skill, "@").removeIfOwned()
}

func (link skillLink) removeIfOwned() error {
	state, err := link.inspect()
	if err != nil || !state.owned() {
		return err
	}
	return os.Remove(link.path)
}
