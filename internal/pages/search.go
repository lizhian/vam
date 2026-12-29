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

// MatchesEither searches two independent, normalized fields. Skills use
// their displayed source label and name, snippets use title and body.
func (s *SearchField) MatchesEither(first, second string) bool {
	return s.query == "" || strings.Contains(first, s.query) || strings.Contains(second, s.query)
}
