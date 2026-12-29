package library

import (
	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/storage"
)

// CanEnable checks authoritative expiration metadata, unlike the best-effort
// display snapshot. Projects must fail closed when metadata cannot be read.
func (l *Library) CanEnable(source, skill string) error {
	ref := domain.SkillRef{Source: source, Name: skill}
	if !ref.Valid() {
		return domain.ErrNoSkills
	}
	// A project may be acting on a stale or partially readable catalog.
	if storage.HasLegacySpelling(source) {
		item, err := l.installed(source, "")
		if len(item.Skills) == 0 {
			return err
		}
	}
	return l.checkExpiration(source, skill)
}

func (l *Library) checkExpiration(source, skill string) error {
	expired, err := l.expired(source, skill)
	if err != nil {
		return err
	}
	if expired {
		return domain.ErrExpired
	}
	return nil
}
