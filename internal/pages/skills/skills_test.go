package skills

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lizhian/vam/internal/domain"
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
