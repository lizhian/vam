package instructions

import (
	"fmt"
	"slices"
	"testing"
)

func TestMovePreservesIdentityAndStableOrder(t *testing.T) {
	s := Snapshot{Version: 2, Snippets: []Snippet{
		{ID: "later", Body: "L", Enabled: true, Order: 9},
		{ID: "a", Body: "A", Enabled: true, Order: -1},
		{ID: "b", Body: "B", Enabled: true, Order: -1},
		{ID: "hidden", Body: "discard", Order: 2},
	}}
	if got := s.Merge(); got != "A\n\nB\n\nL\n" {
		t.Fatalf("unstable ties: %q", got)
	}
	for _, op := range []struct{ id, before, want string }{
		{"later", "b", "A\n\nL\n\nB\n"},
		{"a", "", "L\n\nB\n\nA\n"},
		{"b", "b", "L\n\nB\n\nA\n"},
	} {
		if err := s.Move(op.id, op.before); err != nil {
			t.Fatal(err)
		}
		if got := s.Merge(); got != op.want {
			t.Fatalf("move %q before %q produced %q", op.id, op.before, got)
		}
	}
	if s.Snippets[0].ID != "later" || s.Snippets[1].ID != "a" {
		t.Fatal("changed physical snapshot order")
	}
	before := slices.Clone(s.Snippets)
	for _, op := range [][2]string{{"missing", "a"}, {"a", "missing"}} {
		if s.Move(op[0], op[1]) == nil {
			t.Fatal("accepted missing ID")
		}
		for i, n := range s.Snippets {
			if n.Order != before[i].Order {
				t.Fatal("failed move touched ordering")
			}
		}
	}
}

func BenchmarkMergeSnippets(b *testing.B) {
	s := Snapshot{Version: 2}
	for i := range 1000 {
		s.Snippets = append(s.Snippets, Snippet{ID: fmt.Sprint("snippet-", i), Body: "Instruction", Enabled: i%3 != 0, Order: 1000 - i})
	}
	b.ReportAllocs()
	for b.Loop() {
		if s.Merge() == "" {
			b.Fatal("empty merge")
		}
	}
}
