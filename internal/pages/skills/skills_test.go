package skills

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/lizhian/vam/internal/domain"
	"github.com/vivaui/viva/gfx"
)

func TestSkillOrder(t *testing.T) {
	skills := []domain.Skill{
		{Name: "a-expired", Expired: true},
		{Name: "z-off"},
		{Name: "z-on", Enabled: true},
		{Name: "a-off"},
		{Name: "z-expired", Expired: true, Enabled: true},
		{Name: "a-on", Enabled: true},
	}
	slices.SortFunc(skills, compareSkills)
	want := []string{"a-on", "z-on", "a-off", "z-off", "a-expired", "z-expired"}
	for i, skill := range skills {
		if skill.Name != want[i] {
			t.Fatalf("position %d = %s, want %s", i, skill.Name, want[i])
		}
	}
}

func TestUpdateNoticeDistinguishesCatalogAndSourceFailures(t *testing.T) {
	results := []domain.UpdateResult{
		{Source: "a/b", Err: errors.New("download failed")},
		{Source: "c/d"},
	}
	text, failed := updateResultLabel(domain.UpdateBatch{Results: results, ScanErr: errors.New("unresolved backup")}, false)
	for _, part := range []string{"1 个来源已更新", "1 个失败", "a/b", "download failed", "读取技能库失败", "unresolved backup"} {
		if !failed || !strings.Contains(text, part) {
			t.Errorf("message %q missing %q", text, part)
		}
	}
}

type controlledStore struct {
	domain.Store
	installs, updates int
}

func (s *controlledStore) Install(ctx context.Context, _ string, report func(domain.Progress)) error {
	s.installs++
	report(domain.ProgressPreparing)
	report(domain.ProgressMigrating)
	<-ctx.Done()
	return ctx.Err()
}

func (s *controlledStore) UpdateAll(_ context.Context, report func(domain.UpdateProgress)) domain.UpdateBatch {
	s.updates++
	for i := range 30 {
		report(domain.UpdateProgress{Source: "a/b", Done: i, Total: 30})
	}
	return domain.UpdateBatch{Results: []domain.UpdateResult{{Source: "a/b"}}}
}

func TestOneTransferUntilTheWindowConsumesCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &controlledStore{Store: domain.NewMemory()}
		tree := new(gfx.Tree)
		changes := 0
		p := New(tree, tree.Feature("test"), store, nil, func() { changes++ })
		p.openDialog()
		p.startInstall("a/b")
		p.startUpdate("")
		synctest.Wait()
		p.Wake()
		if !p.Busy() || !p.modal.Open || store.installs != 1 || store.updates != 0 {
			t.Fatal("progress ended the install or allowed a second worker")
		}
		p.dismiss()
		p.dismiss()
		synctest.Wait()
		p.startUpdate("")
		synctest.Wait()
		if !p.Busy() || store.updates != 0 {
			t.Fatal("cancel released the operation before wake")
		}
		p.Wake()
		if p.Busy() || p.modal.Open || p.installErr != "" || changes != 0 {
			t.Fatal("canceled install published a change or left stale UI")
		}

		p.startUpdate("")
		synctest.Wait()
		p.startInstall("another/repo")
		synctest.Wait()
		if !p.Busy() || store.installs != 1 || store.updates != 1 || changes != 0 {
			t.Fatal("completion left the worker thread before wake")
		}
		p.Wake()
		p.Wake()
		if p.Busy() || changes != 1 || p.notice.text != "1 个来源已更新" || p.notice.failed {
			t.Fatalf("lost or replayed result: changes=%d notice=%+v", changes, p.notice)
		}
	})
}
