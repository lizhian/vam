package shell

import (
	"testing"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/pages"
)

type closeGuardProbe struct {
	pages.Page
	called        int
	deferClose    bool
	continueClose func()
}

func (g *closeGuardProbe) BeforeClose(allow func()) bool {
	g.called++
	if g.deferClose {
		g.continueClose = allow
		return false
	}
	return true
}

func (g *closeGuardProbe) NeedsAttention() bool { return g.continueClose != nil }

func TestCloseWaitsForEveryPageWithPendingWork(t *testing.T) {
	s, _ := isolatedWindow(t, domain.NewMemory(), t.TempDir())
	first := &closeGuardProbe{Page: s.pages[0]}
	second := &closeGuardProbe{Page: s.pages[1], deferClose: true}
	third := &closeGuardProbe{Page: s.pages[2], deferClose: true}
	s.pages[0], s.pages[1], s.pages[2] = first, second, third
	closed := 0
	s.requestClose(func() { closed++ })
	if first.called != 1 || second.called != 1 || third.called != 0 || s.page() != second || closed != 0 {
		t.Fatalf("first %d, second %d, third %d, closed %d", first.called, second.called, third.called, closed)
	}
	next := second.continueClose
	second.continueClose = nil
	next()
	if third.called != 1 || s.page() != third || closed != 0 {
		t.Fatal("skipped the next guard or closed too early")
	}
	next = third.continueClose
	third.continueClose = nil
	next()
	if closed != 1 || s.anyNeedsAttention() {
		t.Fatal("close did not complete exactly once")
	}
}
