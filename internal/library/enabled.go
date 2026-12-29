package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lizhian/vam/internal/domain"
)

func (l *Library) readEnabled(sources []domain.Source) {
	for _, source := range sources {
		for i := range source.Skills {
			skill := &source.Skills[i]
			skill.Enabled = !skill.Expired && l.links.Enabled(source.Name, skill.Name)
		}
	}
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
	if skill != "" && !domain.ValidSkillName(skill) {
		return domain.ErrNoSkills
	}
	item, scanErr := l.installed(source)
	if scanErr != nil && len(item.Skills) == 0 {
		return scanErr
	}
	var selected []string
	for _, candidate := range item.Skills {
		if skill != "" && candidate.Name != skill {
			continue
		}
		if enabled {
			err := l.CanEnable(source, candidate.Name)
			if skill == "" && errors.Is(err, domain.ErrExpired) {
				continue
			}
			if err != nil {
				return err
			}
		}
		selected = append(selected, candidate.Name)
	}
	if len(selected) == 0 && skill != "" {
		if scanErr != nil {
			return scanErr
		}
		return domain.ErrNoSkills
	}
	var failures []error
	if skill == "" && scanErr != nil {
		failures = append(failures, scanErr)
	}
	for _, name := range selected {
		if err := l.links.Set(source, name, enabled); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

// pruneEnabled removes only owned links for skills a successful update removed.
func (l *Library) pruneEnabled(source string, previous []domain.Skill) error {
	var failures []error
	for _, skill := range previous {
		_, err := os.Stat(filepath.Join(l.config.Root, source, skill.Name, "SKILL.md"))
		if err == nil {
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
			continue
		}
		if err := l.links.RemoveIfOwned(source, skill.Name); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
