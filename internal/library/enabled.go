package library

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/domain"
)

func (l *Library) withEnabled(sources []domain.Source) []domain.Source {
	reported := false
	for i := range sources {
		for j := range sources[i].Skills {
			skill := &sources[i].Skills[j]
			expired, err := l.expired(sources[i].Name, skill.Name)
			if err != nil && !reported {
				log.Printf("library: 读取过期标记失败: %v", err)
				reported = true
			}
			skill.Expired = expired
			skill.Enabled = !skill.Expired && l.links.Enabled(sources[i].Name, skill.Name)
		}
	}
	return sources
}

// SetEnabled changes only links owned by this library, never a conflicting
// file or another program's link. Bulk changes keep successful results and
// return failures together; the next Catalog call reads the actual disk state.
func (l *Library) SetEnabled(source, skill string, enabled bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.config.EnabledDir == "" {
		return domain.ErrUnsupported
	}
	if !domain.ValidSourceName(source) || (skill != "" && !domain.ValidSkillName(skill)) {
		return domain.ErrNoSkills
	}
	var selected []domain.Skill
	foundSource := false
	for _, candidate := range l.scan() {
		if candidate.Name != source {
			continue
		}
		foundSource = true
		for _, item := range candidate.Skills {
			if skill == "" || item.Name == skill {
				if enabled {
					expired, err := l.expired(source, item.Name)
					if err != nil {
						return err
					}
					if expired {
						if skill != "" {
							return domain.ErrExpired
						}
						continue
					}
				}
				selected = append(selected, item)
			}
		}
	}
	if len(selected) == 0 {
		if skill == "" && foundSource {
			return nil
		}
		return domain.ErrNoSkills
	}
	var failures []error
	for _, item := range selected {
		if err := l.links.Set(source, item.Name, enabled); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", item.Name, err))
		}
	}
	return errors.Join(failures...)
}

// pruneEnabled removes only owned links for skills a successful update removed.
func (l *Library) pruneEnabled(source domain.Source) error {
	if l.config.EnabledDir == "" {
		return nil
	}
	var failures []error
	for _, skill := range source.Skills {
		if _, err := os.Stat(filepath.Join(l.config.Root, source.Name, skill.Name, "SKILL.md")); !os.IsNotExist(err) {
			continue
		}
		if err := l.links.RemoveIfOwned(source.Name, skill.Name); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
