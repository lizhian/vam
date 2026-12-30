package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

const legacySeparator = "_@_"

// Try the older, more specific delimiter first when a name contains both.
var legacySeparators = [...]string{legacySeparator, "___"}

// RewriteRoot repairs current and legacy links, including dangling ones.
// Migration skips redirected project directories. Explicit changes report them.
func (l SkillLinks) RewriteRoot(oldRoot string) error {
	if oldRoot == "" || l.root == "" || filepath.Clean(oldRoot) == filepath.Clean(l.root) {
		return nil
	}
	if err := l.checkDir(false); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLinkedDir) {
			return nil
		}
		return err
	}
	entries, err := os.ReadDir(l.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// A data-root move also relocates siblings of skills. A raw target
	// can legitimately pass through one of them before returning to skills.
	from, to := oldRoot, l.root
	layout := Paths(filepath.Dir(filepath.Dir(oldRoot)))
	if oldRoot == layout.LegacySkills && l.root == layout.Skills {
		from, to = layout.Legacy, layout.Data
	}
	var failures []error
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 || !strings.HasPrefix(entry.Name(), "vam") {
			continue
		}
		linkPath := filepath.Join(l.dir, entry.Name())
		raw, err := rawLinkTarget(linkPath)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		resolved := filepath.Clean(raw)
		rel := RelativeTo(oldRoot, resolved)
		if !matchesLink(entry.Name(), rel) {
			continue
		}
		state, err := checkMovedParents(raw, from, to)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if state != linkOwned {
			continue
		}
		link := skillLink{path: linkPath, target: resolved}
		if err := link.replace(filepath.Join(l.root, rel)); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// A path through a future absolute location or through ../.vam can become
// reachable for the first time after the move. Only a traversal confined
// to the relocated tree can establish that these steps moved with it.
func checkMovedParents(raw, from, to string) (linkState, error) {
	dirs := parentSteps(raw)
	if len(dirs) == 0 {
		return linkOwned, nil
	}
	moved, err := os.Stat(to)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	for i, dir := range dirs {
		sub := RelativeTo(from, dir)
		if sub == "" {
			// Steps outside the old tree must have worked independently
			// of the new root, including through a directory alias.
			if moved != nil && !DirectoryUnused(moved, dir) {
				return linkBroken, nil
			}
			continue
		}
		if _, _, err := resolveInDirectory(to, sub, false); err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, domain.ErrNoDocument) {
				return linkBroken, nil
			}
			return 0, err
		}
		dirs[i] = filepath.Join(to, sub)
	}
	return checkParents(dirs)
}

// Reconstruct the expected name from the target. Splitting a link name on
// its separator would be ambiguous for repository and legacy directory names.
func matchesLink(name, rel string) bool {
	source, skill, ok := strings.Cut(filepath.ToSlash(rel), "/")
	if !ok || strings.Contains(skill, "/") {
		return false
	}
	if name == linkName(source, skill, "@") {
		return true
	}
	for _, sep := range legacySeparators {
		if name == linkName(source, skill, sep) {
			return true
		}
	}
	return false
}

func (link skillLink) replace(target string) error {
	dir := filepath.Dir(link.path)
	for range 8 {
		var buf [6]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return err
		}
		tmpPath := filepath.Join(dir, ".vam-migrate-"+hex.EncodeToString(buf[:]))
		err := os.Symlink(target, tmpPath)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if state, err := link.inspect(); err != nil || !state.owned() {
			_ = os.Remove(tmpPath)
			if err != nil {
				return err
			}
			return fmt.Errorf("软链已变化，保留原内容：%s", link.path)
		}
		if err := os.Rename(tmpPath, link.path); err != nil {
			_ = os.Remove(tmpPath)
			return err
		}
		return nil
	}
	return fmt.Errorf("无法创建临时软链：%s", link.path)
}

type migratedLink struct {
	old, new skillLink
	created  bool
}

// MigrateSource upgrades a scanned source and both previous link formats.
// The library supplies the verified skill names from that source.
// Preflight the entire source, create new links, rename, then remove old links.
func (l SkillLinks) MigrateSource(old string, skills []domain.Skill, protected ...string) error {
	name, err := l.migratedName(old, skills)
	if err != nil {
		return err
	}

	final := filepath.Join(l.root, name)
	if old != name {
		info, err := os.Lstat(filepath.Join(l.root, old))
		if err != nil {
			return err
		}
		if !info.IsDir() || !l.CanReplaceSource(info, protected...) {
			return fmt.Errorf("来源 %s 包含配置所需的路径或目录已变化，保留原内容", old)
		}
		if _, err := os.Lstat(final); err == nil {
			return fmt.Errorf("目标路径已存在：%s", final)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	links, err := l.planLinkMigration(old, name, skills)
	if err != nil {
		return err
	}
	rollback := func() {
		for _, link := range links {
			if link.created {
				_ = link.new.removeIfOwned()
			}
		}
	}
	for i := range links {
		link := &links[i]
		state, err := link.new.inspect()
		if err != nil {
			rollback()
			return err
		}
		if state.owned() {
			continue
		}
		if err := os.Symlink(link.new.target, link.new.path); err != nil {
			rollback()
			return err
		}
		link.created = true
	}
	if old != name {
		if err := l.renameSource(old, name, skills); err != nil {
			rollback()
			return err
		}
	}
	// A name inferred solely from legacy spelling must not turn into
	// permanent address evidence. Only the confirmed current name qualifies.
	if old == name && domain.RepoOf(name) != "" {
		if err := l.preserveCurrentName(name); err != nil {
			return err
		}
	}
	for _, link := range links {
		// With the final directory now in place, repair a pre-existing
		// unusable current link before retiring the legacy one.
		state, err := link.new.inspect()
		if err != nil {
			return err
		}
		if err := link.new.ensureUsable(state); err != nil {
			return fmt.Errorf("迁移后的软链不可用，保留旧链接：%w", err)
		}
		if err := link.old.removeIfOwned(); err != nil {
			return err
		}
	}
	return nil
}

// Prepare an existing, usable entry for relocation. Missing or already
// invalid documents neither authorize an edit nor prevent moving other skills.
func prepareEntryMove(dir, file string) (bool, error) {
	entry := filepath.Join(dir, file)
	info, err := os.Lstat(entry)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return info.Mode().IsRegular(), nil
	}
	if _, err := libraryFile(dir, file); err != nil {
		return false, nil
	}
	target, err := os.Readlink(entry)
	if err != nil {
		return false, err
	}
	if !filepath.IsAbs(target) {
		return true, nil
	}
	rel, err := absoluteInternalTarget(dir, filepath.ToSlash(target))
	if err != nil {
		return false, err
	}
	relative := filepath.FromSlash(rel)
	if !filepath.IsLocal(relative) {
		return false, domain.ErrNoDocument
	}
	link := skillLink{path: entry, target: filepath.Clean(target)}
	return true, link.replace(relative)
}

func (l SkillLinks) renameSource(old, name string, skills []domain.Skill) error {
	from, to := filepath.Join(l.root, old), filepath.Join(l.root, name)
	files := make([]movingEntry, 0, len(skills))
	for _, skill := range skills {
		if _, err := prepareEntryMove(filepath.Join(from, skill.Name), domain.SkillFile); err != nil {
			return err
		}
		files = append(files, movingEntry{path: filepath.Join(skill.Name, domain.SkillFile), valid: true})
	}
	if err := recordRename(l.root, old, name); err != nil {
		return err
	}
	return renameSkillTree(from, to, files)
}

type movingEntry struct {
	path  string
	valid bool
}

// Check the final location before changing any old activation link. An
// intermediate document link may still depend on the previous absolute path.
func renameSkillTree(from, to string, files []movingEntry) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	for _, file := range files {
		dir, name := filepath.Split(file.path)
		_, err := libraryFile(filepath.Join(to, dir), name)
		if (err == nil) == file.valid {
			continue
		}
		if err == nil {
			err = fmt.Errorf("迁移会使原本不可用的文件生效：%s", file.path)
		}
		return errors.Join(err, os.Rename(to, from))
	}
	return nil
}

func (l SkillLinks) planLinkMigration(old, name string, skills []domain.Skill) ([]migratedLink, error) {
	if l.dir == "" {
		return nil, nil
	}
	// Also finish cleanup after interruption between the directory rename and
	// removing the old links. Their expected target still uses the old safe name.
	var links []migratedLink
	for _, sep := range legacySeparators {
		legacyName := strings.ReplaceAll(name, "@", sep)
		// A surviving directory owns its own evidence. Only an absent
		// former name can be a leftover from an interrupted rename.
		if legacyName != old {
			if _, err := statGeneratedName(filepath.Join(l.root, legacyName)); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		for _, skill := range skills {
			previous := l.link(legacyName, skill.Name, sep)
			state, err := previous.inspect()
			if err != nil {
				if name == old {
					// No rename depends on these links. Leave them untouched
					// and retry on the next startup.
					return nil, nil
				}
				return nil, err
			}
			// Missing legacy targets are normal after an interrupted rename,
			// but a broken traversal was never an effective enabled link.
			if state != linkOwned && state != linkDangling {
				continue
			}
			next := l.link(name, skill.Name, "@")
			state, err = next.inspect()
			if err != nil {
				return nil, err
			}
			if state == linkForeign {
				return nil, fmt.Errorf("目标路径已存在：%s", next.path)
			}
			links = append(links, migratedLink{old: previous, new: next})
		}
	}
	return links, nil
}

func legacySource(name string) (separator, repo string) {
	for _, sep := range legacySeparators {
		if strings.Contains(name, sep) && (sep == legacySeparator || !strings.Contains(name, "@")) {
			return sep, strings.ReplaceAll(name, sep, "/")
		}
	}
	return "", ""
}

// HasLegacySpelling reports when a directory name alone cannot establish
// whether the source has already been migrated.
func HasLegacySpelling(name string) bool {
	sep, _ := legacySource(name)
	return sep != ""
}

// CurrentSourceAddress reports whether the directory name can be used for
// links and expiration marks. Current links may establish the spelling even
// when conflicting metadata prevents remote updates.
func (l SkillLinks) CurrentSourceAddress(name string, skills []domain.Skill, swapAddress string) (address string, current bool, err error) {
	sep, _ := legacySource(name)
	if sep == "" {
		address, err = ReadSourceAddress(filepath.Join(l.root, name))
		return address, true, err
	}
	address, current, err = l.resolveLegacy(name, sep, skills, swapAddress)
	if !current && err == nil {
		err = fmt.Errorf("来源 %s 尚未完成名称迁移，请修复后重启", name)
	}
	return address, current, err
}

// Startup and live scans must agree on which spelling is authoritative.
// No evidence means the old format. Only startup may perform the rename.
func (l SkillLinks) resolveLegacy(name, sep string, skills []domain.Skill, swapAddress string) (address string, current bool, err error) {
	address, fileErr := readAddressFile(filepath.Join(l.root, name))
	if fileErr != nil {
		// A current address file already proves the spelling, independently
		// of other skills' current links. Only consult those links if needed.
		current, err = l.hasLink(name, "@", skills)
		if err != nil {
			return "", false, err
		}
		if errors.Is(fileErr, errRenamePrepared) {
			if current {
				return "", false, fmt.Errorf("已准备改名的来源 %s 出现当前格式链接", name)
			}
			return "", false, nil
		}
		if os.IsNotExist(fileErr) {
			address, fileErr = domain.RepoOf(name), nil
			current = current || (swapAddress != "" && address == swapAddress)
		}
		if !current {
			return "", false, fileErr
		}
	}
	legacy, err := l.hasLink(name, sep, skills)
	if err != nil {
		return "", false, err
	}
	if legacy {
		return "", false, fmt.Errorf("来源 %q 同时存在新旧格式链接，无法确定名称", name)
	}
	return address, true, fileErr
}

func (l SkillLinks) migratedName(old string, skills []domain.Skill) (string, error) {
	if sep, repo := legacySource(old); sep != "" {
		_, current, err := l.resolveLegacy(old, sep, skills, "")
		if err != nil {
			return "", err
		}
		if current {
			return old, nil
		}
		if !domain.ValidRepo(repo) {
			return "", fmt.Errorf("来源 %q 无法迁移：无法还原仓库名", old)
		}
		return domain.SafeName(repo), nil
	}
	if !domain.ValidSourceName(old) {
		return "", fmt.Errorf("来源 %q 不可用：@ 为保留分隔符", old)
	}
	return old, nil
}

func (l SkillLinks) hasLink(source, sep string, skills []domain.Skill) (bool, error) {
	if l.dir == "" || !domain.ValidSourceName(source) {
		return false, nil
	}
	for _, skill := range skills {
		state, err := l.link(source, skill.Name, sep).inspect()
		if err != nil || state.owned() {
			return state.owned(), err
		}
	}
	return false, nil
}
