package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/storage"
)

// Install fetches a repository into the temporary folder and migrates what it
// holds into the library.
//
// Nothing appears under the source's name until the migration has landed: the
// skills are copied into a staging folder inside the library, and one rename
// puts them in place, so a failure before that leaves the library as it was.
func (l *Library) Install(ctx context.Context, repo string, progress func(domain.Progress)) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	catalog := l.scan()
	if catalog.Err != nil {
		return catalog.Err
	}
	source, err := domain.NewRemoteSource(repo, catalog.Sources)
	if err != nil {
		return err
	}
	final := filepath.Join(l.config.Root, source.Name)
	if err := available(final); err != nil {
		return err
	}
	return l.fetch(ctx, source.Repo, progress, func(stage string) error {
		// A path may have appeared while the network was busy.
		if err := available(final); err != nil {
			return err
		}
		if err := os.Rename(stage, final); err != nil {
			return fmt.Errorf("迁移到技能库失败: %w", err)
		}
		return nil
	})
}

func available(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("来源目录已被占用，保留原内容：%s", path)
	}
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// fetch owns the full preparation and publication sequence. The only
// difference between installing and updating is how the staged tree is moved.
func (l *Library) fetch(ctx context.Context, repo string, progress func(domain.Progress), publish func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(l.config.Tmp, fetchPrefix)
	if err != nil {
		return fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(temp)

	if progress != nil {
		progress(domain.ProgressPreparing)
	}
	prepared, err := l.config.Installer.Prepare(ctx, repo, temp)
	if err != nil {
		return err
	}
	if len(prepared) == 0 {
		return domain.ErrNoSkills
	}

	// The staging folder lives inside the library, so the rename that publishes
	// it stays on one volume and is atomic.
	stage, err := os.MkdirTemp(l.config.Root, stagePrefix)
	if err != nil {
		return fmt.Errorf("创建暂存目录失败: %w", err)
	}
	defer os.RemoveAll(stage)

	if err := stageSkills(prepared, stage); err != nil {
		return err
	}
	if err := writeSourceAddress(stage, repo); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if progress != nil {
		progress(domain.ProgressMigrating)
	}
	if err := l.publish(ctx, stage, publish); err != nil {
		return err
	}
	if progress != nil {
		progress(domain.ProgressDone)
	}
	return nil
}

// Catalog readers can proceed during downloads, but must not observe the
// interval between moving an old source aside and publishing its replacement.
func (l *Library) publish(ctx context.Context, stage string, move func(string) error) error {
	l.catalogMu.Lock()
	defer l.catalogMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	err := move(stage)
	l.rebuild()
	return err
}

// stageSkills copies what an installer prepared into a folder of the library's
// own, so publishing it is one rename.
func stageSkills(prepared []domain.PreparedSkill, stage string) error {
	seen := make(map[string]bool, len(prepared))
	for _, item := range prepared {
		if !domain.ValidSkillName(item.Name) {
			return fmt.Errorf("技能名 %q 不可用（@ 为保留分隔符）", item.Name)
		}
		if seen[item.Name] {
			return fmt.Errorf("技能 %s 出现了两次", item.Name)
		}
		seen[item.Name] = true
		target := filepath.Join(stage, item.Name)
		if err := copyTree(item.Path, target); err != nil {
			return fmt.Errorf("复制技能 %s 失败: %w", item.Name, err)
		}
		if err := storage.CheckSkillDocument(target); err != nil {
			return fmt.Errorf("技能 %s 文档无效: %w", item.Name, err)
		}
	}
	return nil
}
