package library

import (
	"context"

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

	if ctx.Err() != nil {
		return nil
	}
	blocked, err := l.resumeSwaps("")
	if err != nil {
		return []domain.UpdateResult{{Err: err}}
	}
	var sources []installedSource
	err = l.walkSources(blocked, func(source installedSource) {
		if source.Repo != "" || source.readErr != nil {
			sources = append(sources, source)
		}
	})
	results := make([]domain.UpdateResult, 0, len(sources))
	if err != nil {
		results = append(results, domain.UpdateResult{Err: err})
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

	if err := ctx.Err(); err != nil {
		return domain.UpdateResult{Source: name, Err: err}
	}
	source, err := l.forReplacement(name)
	if err != nil {
		return domain.UpdateResult{Source: name, Err: err}
	}
	if source.Repo == "" {
		return domain.UpdateResult{Source: name, Err: domain.ErrNoSkills}
	}
	return l.update(ctx, source, 0, 1, progress)
}

func (l *Library) update(ctx context.Context, source installedSource, done, total int, progress func(domain.UpdateProgress)) domain.UpdateResult {
	if source.readErr != nil {
		return domain.UpdateResult{Source: source.Label(), Err: source.readErr}
	}
	report := func(stage domain.Progress) {
		if progress != nil {
			progress(domain.UpdateProgress{Source: source.Repo, Done: done, Total: total, Stage: stage})
		}
	}
	err := l.fetch(ctx, source.Repo, report, func(stage string) error {
		return l.replace(stage, source)
	})
	return domain.UpdateResult{Source: source.Repo, Err: err}
}
