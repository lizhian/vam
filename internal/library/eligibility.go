package library

import "github.com/lizhian/vam/internal/domain"

// CanEnable checks authoritative expiration metadata, unlike the best-effort
// display snapshot. Projects must fail closed when metadata cannot be read.
func (l *Library) CanEnable(source, skill string) error {
	ref := domain.SkillRef{Source: source, Name: skill}
	if !ref.Valid() {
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
