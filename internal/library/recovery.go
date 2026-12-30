package library

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/storage"
)

const (
	fetchPrefix    = "fetch-"
	stagePrefix    = ".staging-"
	swapPrefix     = ".vam-swap-"
	previousPrefix = ".previous-"
	nextVersion    = ".next"
	swapAddress    = ".address"
)

// The presence of .next distinguishes an interrupted swap from a completed
// publication. Keeping the old directory's original name makes rollback possible
// after a restart, including for URL sources with legacy names.
func (l *Library) replace(stage string, source installedSource) error {
	name := source.Name
	final := filepath.Join(l.config.Root, name)
	if err := l.checkReplacement(source); err != nil {
		return err
	}
	work, err := os.MkdirTemp(l.config.Root, swapPrefix)
	if err != nil {
		return fmt.Errorf("创建备份目录失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(work, swapAddress), []byte(source.Repo), 0o600); err != nil {
		return errors.Join(err, discardSwap(work, ""))
	}
	next := filepath.Join(work, nextVersion)
	previous := filepath.Join(work, name)
	if err := os.Rename(stage, next); err != nil {
		return errors.Join(err, discardSwap(work, ""))
	}
	if err := os.Rename(final, previous); err != nil {
		return errors.Join(fmt.Errorf("备份旧版本失败: %w", err), discardSwap(work, nextVersion))
	}
	if err := os.Rename(next, final); err != nil {
		if _, restore := l.recoverSwap(work, ""); restore != nil {
			return fmt.Errorf("写入新版本失败: %v，恢复旧版本也失败，备份位于 %s: %w", err, work, restore)
		}
		return fmt.Errorf("写入新版本失败: %w", err)
	}
	return l.finishUpdate(work, name, source.Repo, false)
}

// recoverSwap also handles a crash immediately before or after either rename.
// Conflicting or unrecognized contents are never overwritten.
func (l *Library) recoverSwap(work, only string) (string, error) {
	if !workDir(filepath.Base(work), swapPrefix) {
		return "", fmt.Errorf("无法识别更新备份，保留原内容：%s", work)
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		return "", err
	}
	var source, address, staged string
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.Type().IsRegular() && name == swapAddress:
			data, err := os.ReadFile(filepath.Join(work, name))
			if err != nil {
				return "", err
			}
			address = string(data)
		case entry.IsDir() && name == nextVersion:
			staged = name
		case entry.IsDir() && source == "" && !strings.HasPrefix(name, ".") && domain.ValidSourceName(name):
			source = name
		default:
			return "", fmt.Errorf("无法识别更新备份，保留原内容：%s", work)
		}
	}
	if len(entries) == 0 {
		if err := l.config.checkAbandoned(work); err != nil {
			return "", err
		}
		return "", os.Remove(work)
	}
	if !domain.ValidInstallSource(address) {
		return "", fmt.Errorf("无法确认更新来源，保留备份：%s", work)
	}
	hasBackup := source != ""
	if hasBackup {
		if !domain.MatchesSourceName(source, address) {
			return "", fmt.Errorf("更新备份与来源不匹配：%s", work)
		}
	} else {
		if only != "" && !domain.MatchesSourceName(only, address) {
			return "", nil
		}
		source, err = l.sourceForMarker(address)
		if err != nil {
			return "", err
		}
	}
	if only != "" && source != only {
		return source, nil
	}
	if hasBackup && staged == "" {
		return source, l.finishUpdate(work, source, address, true)
	}
	if err := l.config.checkAbandoned(work); err != nil {
		return source, err
	}
	if hasBackup {
		final := filepath.Join(l.config.Root, source)
		if err := available(final); err != nil {
			return source, fmt.Errorf("无法恢复 %s: %w", work, err)
		}
		if err := os.Rename(filepath.Join(work, source), final); err != nil {
			return source, err
		}
	}
	// Absolute metadata links can be checked only after rollback. Keep the
	// marker and stage if the live directory is empty or no longer matches.
	if _, err := l.verifyPublication(work, source, address); err != nil {
		return source, err
	}
	return source, discardSwap(work, staged)
}

// A stop before the first rename or after rollback leaves just the
// address and possibly .next. Older URL installs may use a full hash.
func (l *Library) sourceForMarker(address string) (string, error) {
	name := domain.SafeName(address)
	if domain.ValidRepo(address) {
		return name, nil
	}
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return "", err
	}
	// A readable URL spelling may also be an unrelated local directory.
	// Prefer the verified address, retaining an unmatched single candidate
	// only to report its failure against the right source.
	var candidates, verified []string
	for _, entry := range entries {
		if !storage.IsLibraryDirectory(entry) || !domain.MatchesSourceName(entry.Name(), address) {
			continue
		}
		candidates = append(candidates, entry.Name())
		if current, err := storage.ReadSourceAddress(filepath.Join(l.config.Root, entry.Name())); err == nil && current == address {
			verified = append(verified, entry.Name())
		}
	}
	if len(verified) == 1 {
		return verified[0], nil
	}
	if len(candidates) > 1 {
		return "", fmt.Errorf("无法确定更新来源：%s", strings.Join(candidates, "、"))
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return name, nil
}

func (l *Library) verifyPublication(work, source, address string) (domain.Source, error) {
	current, err := l.installed(source, address)
	if err != nil {
		return domain.Source{}, fmt.Errorf("无法确认更新结果，保留备份 %s：%w", work, err)
	}
	if current.Repo != address {
		return domain.Source{}, fmt.Errorf("无法确认更新结果，保留备份：%s", work)
	}
	// A URL must already carry its own verified address. A repository
	// can need the swap marker to disambiguate an older spelling.
	if domain.ValidRepo(address) {
		if err := storage.RecordSourceAddress(filepath.Join(l.config.Root, source), address); err != nil {
			return domain.Source{}, err
		}
	}
	return current.Source, nil
}

// The old tree has moved. Absolute document links may now resolve into
// the new version. Validate entry types without following these links, and
// stop on unknown content even in a skill retained by the new publication.
func checkPreviousEntry(dir string) error {
	path := filepath.Join(dir, domain.SkillFile)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("无法识别旧版技能入口，保留备份：%s", path)
	}
	return nil
}

var errPendingCleanup = errors.New("技能已更新，清理尚未完成")

// The previous tree is the recovery record for links dropped by this
// update. Do not discard it until pruning has succeeded.
func (l *Library) finishUpdate(work, source, address string, recovering bool) error {
	previous, err := scanSkills(filepath.Join(work, source), checkPreviousEntry)
	if err != nil {
		return err
	}
	current, err := l.verifyPublication(work, source, address)
	if err != nil {
		return err
	}
	// A recovered directory predates the current configuration. A newly
	// created private swap cannot be part of a pre-existing configured path.
	if recovering {
		if err := l.config.checkAbandoned(work); err != nil {
			return fmt.Errorf("%w: %w", errPendingCleanup, err)
		}
	}
	if l.config.EnabledDir != "" {
		if err := l.pruneEnabled(current, previous); err != nil {
			return fmt.Errorf("%w，清理已移除技能的软链失败: %w", errPendingCleanup, err)
		}
	}
	return discardSwap(work, source)
}

// Remove just the verified payload first. If a subtree is busy or the
// process stops, the remaining work still has its recovery marker. Using
// Remove for the final directory also preserves any unexpected additions.
func discardSwap(work, payload string) error {
	if payload != "" {
		if err := os.RemoveAll(filepath.Join(work, payload)); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(work, swapAddress)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(work)
}

// MkdirTemp appends a decimal random number. A shared prefix alone is
// insufficient evidence to delete a directory with unrelated contents.
func workDir(name string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if suffix, ok := strings.CutPrefix(name, prefix); ok {
			number, err := strconv.ParseUint(suffix, 10, 32)
			return err == nil && strconv.FormatUint(number, 10) == suffix
		}
	}
	return false
}

// A private work directory must not carry any persistent configuration.
func (c Config) separateFromData(info os.FileInfo) bool {
	return storage.DirectoryUnused(info, c.Root, c.EnabledDir, c.DBPath)
}

// Additionally protect the download root itself, even if it is reached
// through an intermediate link inside the directory about to be deleted.
func (c Config) checkAbandoned(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || !c.separateFromData(info) || !storage.DirectoryUnused(info, c.Tmp) {
		return fmt.Errorf("无法确认临时目录与配置路径相互独立，保留目录：%s", path)
	}
	return nil
}

// Only clean a dedicated, non-redirected download directory. A configured
// alias may point to the library or the agents' shared links.
func (l *Library) clearTmp() {
	path := filepath.Clean(l.config.Tmp)
	expected, err := os.Lstat(path)
	if err != nil || !expected.IsDir() {
		return
	}
	if !l.config.separateFromData(expected) {
		return
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return
	}
	defer root.Close()
	if info, err := root.Stat("."); err != nil || !os.SameFile(expected, info) {
		return
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !workDir(entry.Name(), fetchPrefix, "install-", "update-") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !storage.DirectoryUnused(info, l.config.Tmp) {
			continue
		}
		if err := root.RemoveAll(entry.Name()); err != nil {
			log.Printf("library: 清理临时目录失败: %v", err)
		}
	}
}

// On startup only a verified publication awaiting cleanup can be
// exposed. An unknown backup or a failed rollback must still stop startup.
func (l *Library) prepareSources() error {
	blocked, err := l.resumeSwaps("")
	if err != nil {
		return err
	}
	for name, err := range blocked {
		if !errors.Is(err, errPendingCleanup) {
			return err
		}
		log.Printf("library: %s: %v", name, err)
	}
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || blocked[name] != nil {
			continue
		}
		path := filepath.Join(l.config.Root, name)
		switch {
		case workDir(name, previousPrefix, stagePrefix, ".update-"):
			if err := l.config.checkAbandoned(path); err != nil {
				log.Printf("library: %v", err)
				continue
			}
			if strings.HasPrefix(name, previousPrefix) {
				// Older versions lost the source name. Only remove empty folders.
				err = os.Remove(path)
			} else {
				err = os.RemoveAll(path)
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("library: 清理 %s 失败，保留原内容: %v", path, err)
			}
		case storage.IsLibraryDirectory(entry):
			// Unreadable sources prevent indexing, but their readable skills
			// remain available. Only migrate a fully verified name and tree.
			skills, err := scanSkills(path, storage.CheckSkillDocument)
			if err != nil {
				continue
			}
			if err := l.links.MigrateSource(name, skills, l.config.Tmp, l.config.DBPath); err != nil {
				return fmt.Errorf("迁移来源 %s 失败，保留冲突内容：%w", name, err)
			}
		}
	}
	return nil
}

// At startup and under the mutation lock, settle previous publications
// before renaming, replacing or removing their sources. Retry directly
// from disk so a returning skill cannot inherit a stale enabled link.
func (l *Library) resumeSwaps(only string) (map[string]error, error) {
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return nil, err
	}
	var blocked map[string]error
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), swapPrefix) {
			continue
		}
		if blocked == nil {
			// Do not take the catalog lock or rebuild in the normal case.
			blocked = make(map[string]error)
			l.catalogMu.Lock()
			defer l.catalogMu.Unlock()
			defer l.rebuild()
		}
		name, err := l.recoverSwap(filepath.Join(l.config.Root, entry.Name()), only)
		if err != nil {
			if name == "" || only != "" || blocked[name] != nil {
				return nil, err
			}
			blocked[name] = err
		}
	}
	return blocked, nil
}
