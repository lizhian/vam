package pages

import (
	"strings"

	"github.com/vivaui/viva/ui"
)

// SearchField caches the normalized value until the input changes. A change
// in case or surrounding whitespace alone must not reset scroll or folding.
type SearchField struct {
	Field      ui.Field
	raw, query string
}

func (s *SearchField) Update() bool {
	raw := s.Field.Text()
	if raw == s.raw {
		return false
	}
	s.raw = raw
	next := strings.ToLower(strings.TrimSpace(raw))
	changed := s.query != next
	s.query = next
	return changed
}

func (s *SearchField) Query() string { return s.query }

// MatchesSkill uses the displayed source label and the skill name, never
// the encoded directory name. Both are normalized when the catalog changes.
func (s *SearchField) MatchesSkill(lowerLabel, lowerName string) bool {
	return s.query == "" || strings.Contains(lowerLabel, s.query) || strings.Contains(lowerName, s.query)
}
