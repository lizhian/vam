package library

import "github.com/lizhian/viva-agents-manager/internal/domain"

// CanEnable checks authoritative expiration metadata, unlike the best-effort
// display snapshot. Projects must fail closed when metadata cannot be read.
func (l *Library) CanEnable(source, skill string) error {
	if !domain.ValidSourceName(source) || !domain.ValidSkillName(skill) {
		return domain.ErrNoSkills
	}
	expired, err := l.expired(source, skill)
	if err != nil {
		return err
	}
	if expired {
		return domain.ErrExpired
	}
	return nil
}
