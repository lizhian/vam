package pages

import "testing"

func TestSearchUsesChangesInNormalizedInput(t *testing.T) {
	var field SearchField
	for _, tc := range []struct {
		input, query string
		changed      bool
	}{
		{"   ", "", false}, {"  TDD 数据 ", "tdd 数据", true}, {"tdd 数据", "tdd 数据", false},
		{"TDD 数据", "tdd 数据", false}, {"TDD 数据", "tdd 数据", false}, {"", "", true},
	} {
		field.Field.SetText(tc.input)
		if got := field.Update(); got != tc.changed || field.Query() != tc.query {
			t.Errorf("%q: changed=%v, query=%q", tc.input, got, field.Query())
		}
	}
}
