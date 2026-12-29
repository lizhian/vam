package library

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/domain"
)

// UpdateAll fetches every source that has a repository again and replaces what
// the library holds with it.
//
// A source is replaced whole, so a skill the repository no longer has is gone
// afterwards: what the library holds and what the repository holds are the same
// thing. A source that fails keeps what it had, and the rest still update.
func (l *Library) UpdateAll(ctx context.Context, progress func(domain.UpdateProgress)) []domain.UpdateResult {
	l.mu.Lock()
	defer l.mu.Unlock()

	var sources []domain.Source
	catalog := l.scan("")
	for _, source := range catalog.Sources {
		if source.Repo != "" {
			sources = append(sources, source)
		}
	}
	results := make([]domain.UpdateResult, 0, len(sources))
	if catalog.Err != nil {
		results = append(results, domain.UpdateResult{Source: l.config.Root, Err: catalog.Err})
	}
	for i, source := range sources {
		if ctx.Err() != nil {
			return results
		}
		results = append(results, l.update(ctx, source, i, len(sources), progress))
	}
	return results
}

// UpdateSource fetches and replaces one installed remote source.
func (l *Library) UpdateSource(ctx context.Context, name string, progress func(domain.UpdateProgress)) domain.UpdateResult {
	l.mu.Lock()
	defer l.mu.Unlock()

	source, err := l.installed(name)
	if err != nil {
		return domain.UpdateResult{Source: name, Err: err}
	}
	if source.Repo == "" {
		return domain.UpdateResult{Source: name, Err: domain.ErrNoSkills}
	}
	return l.update(ctx, source, 0, 1, progress)
}

func (l *Library) update(ctx context.Context, source domain.Source, done, total int, progress func(domain.UpdateProgress)) domain.UpdateResult {
	report := func(stage domain.Progress) {
		if progress != nil {
			progress(domain.UpdateProgress{Source: source.Repo, Done: done, Total: total, Stage: stage})
		}
	}
	err := l.fetch(ctx, source.Repo, report, func(stage string) error {
		return l.replace(stage, source.Name)
	})
	if err == nil {
		if pruneErr := l.pruneEnabled(source); pruneErr != nil {
			err = fmt.Errorf("技能已更新，清理已移除技能的软链失败: %w", pruneErr)
		}
	}
	return domain.UpdateResult{Source: source.Repo, Err: err}
}

func (l *Library) replace(stage, name string) error {
	final := filepath.Join(l.config.Root, name)
	// The old folder is moved aside rather than removed, so a swap that fails
	// half way can put back exactly what was there.
	previous, err := os.MkdirTemp(l.config.Root, ".previous-")
	if err != nil {
		return fmt.Errorf("创建备份目录失败: %w", err)
	}
	if err := os.Remove(previous); err != nil {
		return fmt.Errorf("创建备份目录失败: %w", err)
	}
	if err := os.Rename(final, previous); err != nil {
		return fmt.Errorf("备份旧版本失败: %w", err)
	}
	if err := os.Rename(stage, final); err != nil {
		if restore := os.Rename(previous, final); restore != nil {
			return fmt.Errorf("写入新版本失败: %v; 恢复旧版本也失败: %w", err, restore)
		}
		return fmt.Errorf("写入新版本失败: %w", err)
	}
	if err := os.RemoveAll(previous); err != nil {
		log.Printf("library: 删除旧版本失败: %v", err)
	}
	return nil
}
