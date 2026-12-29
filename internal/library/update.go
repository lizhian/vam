package library

import (
	"context"
	"fmt"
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
	original, err := os.Lstat(filepath.Join(l.config.Root, source.Name))
	if err != nil {
		return domain.UpdateResult{Source: source.Repo, Err: err}
	}
	if !original.IsDir() {
		return domain.UpdateResult{Source: source.Repo, Err: domain.ErrNoSkills}
	}
	err = l.fetch(ctx, source.Repo, report, func(stage string) error {
		return l.replace(stage, source.Name, original)
	})
	if err == nil {
		if pruneErr := l.pruneEnabled(source); pruneErr != nil {
			err = fmt.Errorf("技能已更新，清理已移除技能的软链失败: %w", pruneErr)
		}
	}
	return domain.UpdateResult{Source: source.Repo, Err: err}
}
