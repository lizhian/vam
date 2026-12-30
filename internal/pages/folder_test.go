package pages_test

import (
	"errors"
	"testing"
	"testing/synctest"

	"github.com/lizhian/vam/internal/pages"
)

func TestFolderOpenerDeliversOneResultOnWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var opener pages.FolderOpener
		lookupErr := errors.New("missing directory")
		release := make(chan struct{})
		opener.Open(nil, func() (string, error) {
			<-release
			return "", lookupErr
		})
		opener.Open(nil, func() (string, error) {
			t.Error("started a second lookup")
			return "", lookupErr
		})
		synctest.Wait()
		if err := opener.Wake(); err != nil || !opener.Busy() {
			t.Fatalf("consumed an unfinished lookup: %v", err)
		}
		close(release)
		synctest.Wait()
		if err := opener.Wake(); !errors.Is(err, lookupErr) || opener.Busy() {
			t.Fatalf("missing lookup failure or stuck busy state: %v", err)
		}
		if err := opener.Wake(); err != nil {
			t.Fatalf("replayed the same error: %v", err)
		}
	})
}
