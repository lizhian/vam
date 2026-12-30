package library

import (
	"fmt"
	"slices"

	"github.com/lizhian/vam/internal/domain"
)

// expired reads user metadata, not the disposable directory index. A failure
// must be reported before enabling anything, so a missing database cannot
// silently bypass an existing expiration mark.
func (l *Library) expired(source, skill string) (bool, error) {
	if l.db == nil {
		return false, fmt.Errorf("无法读取过期标记：数据库不可用")
	}
	var expired bool
	err := l.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM expired_skills WHERE source=? AND skill=?)`, source, skill).Scan(&expired)
	return expired, err
}

// readExpiration is only used when the derived index cannot be joined.
func (l *Library) readExpiration(sources []domain.Source) error {
	for _, source := range sources {
		if source.Unconfirmed {
			continue
		}
		for i := range source.Skills {
			skill := &source.Skills[i]
			expired, err := l.expired(source.Name, skill.Name)
			if err != nil {
				return err
			}
			skill.Expired = expired
		}
	}
	return nil
}

// SetExpired first disables the skill, then persists the user's mark. If saving
// fails the skill stays off. Clearing a mark never recreates a link.
func (l *Library) SetExpired(source, skill string, expired bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !domain.ValidSkillName(skill) {
		return domain.ErrNoSkills
	}
	if l.db == nil {
		return fmt.Errorf("无法保存过期标记：数据库不可用")
	}
	item, err := l.installed(source, "")
	if !slices.ContainsFunc(item.Skills, func(s domain.Skill) bool { return s.Name == skill }) {
		if err != nil {
			return err
		}
		return domain.ErrNoSkills
	}
	if expired {
		if l.config.EnabledDir != "" {
			if err := l.links.Set(source, skill, false); err != nil {
				return err
			}
		}
		_, err := l.db.Exec(`INSERT OR IGNORE INTO expired_skills(source,skill) VALUES(?,?)`, source, skill)
		return err
	}
	_, err = l.db.Exec(`DELETE FROM expired_skills WHERE source=? AND skill=?`, source, skill)
	return err
}
