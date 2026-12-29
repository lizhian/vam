package library

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizhian/vam/internal/domain"
)

const (
	swapPrefix  = ".vam-swap-"
	nextVersion = ".next"
)

// The presence of .next distinguishes an interrupted swap from a completed
// publication. Keeping the old directory's original name makes rollback possible
// after a restart, including for URL sources with legacy names.
func (l *Library) replace(stage, name string, original os.FileInfo) error {
	final := filepath.Join(l.config.Root, name)
	current, err := os.Lstat(final)
	if err != nil {
		return err
	}
	if !os.SameFile(original, current) {
		return fmt.Errorf("更新期间来源目录已更换，保留原内容：%s", final)
	}
	work, err := os.MkdirTemp(l.config.Root, swapPrefix)
	if err != nil {
		return fmt.Errorf("创建备份目录失败: %w", err)
	}
	next := filepath.Join(work, nextVersion)
	previous := filepath.Join(work, name)
	if err := os.Rename(stage, next); err != nil {
		_ = os.Remove(work)
		return err
	}
	if err := os.Rename(final, previous); err != nil {
		_ = os.RemoveAll(work)
		return fmt.Errorf("备份旧版本失败: %w", err)
	}
	if err := os.Rename(next, final); err != nil {
		if restore := l.recoverSwap(work); restore != nil {
			return fmt.Errorf("写入新版本失败: %v，恢复旧版本也失败，备份位于 %s: %w", err, work, restore)
		}
		return fmt.Errorf("写入新版本失败: %w", err)
	}
	if err := os.RemoveAll(work); err != nil {
		log.Printf("library: 删除旧版本失败: %v", err)
	}
	return nil
}

// recoverSwap also handles a crash immediately before or after either rename.
// Conflicting or unrecognized contents are never overwritten.
func (l *Library) recoverSwap(work string) error {
	entries, err := os.ReadDir(work)
	if err != nil {
		return err
	}
	var source string
	var pending bool
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.IsDir() && name == nextVersion:
			pending = true
		case entry.IsDir() && source == "" && !strings.HasPrefix(name, ".") && domain.ValidSourceName(name):
			source = name
		default:
			return fmt.Errorf("无法识别更新备份，保留原内容：%s", work)
		}
	}
	if source != "" {
		final := filepath.Join(l.config.Root, source)
		if pending {
			if err := available(final); err != nil {
				return fmt.Errorf("无法恢复 %s: %w", work, err)
			}
			if err := os.Rename(filepath.Join(work, source), final); err != nil {
				return err
			}
		} else if info, err := os.Lstat(final); err != nil || !info.IsDir() {
			return fmt.Errorf("无法确认更新结果，保留备份：%s", work)
		}
	}
	return os.RemoveAll(work)
}

func (l *Library) recoverUpdates() error {
	entries, err := os.ReadDir(l.config.Root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		path := filepath.Join(l.config.Root, name)
		switch {
		case strings.HasPrefix(name, swapPrefix):
			if err := l.recoverSwap(path); err != nil {
				return err
			}
		case strings.HasPrefix(name, ".previous-"):
			// Older versions lost the source name. Only remove empty folders.
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("library: 旧版备份无法确定来源，保留目录 %s: %v", path, err)
			}
		case strings.HasPrefix(name, ".staging-"), strings.HasPrefix(name, ".update-"):
			if err := os.RemoveAll(path); err != nil {
				log.Printf("library: 清理 %s 失败: %v", name, err)
			}
		}
	}
	return nil
}
