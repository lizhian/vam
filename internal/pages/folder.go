package pages

import (
	"fmt"

	"github.com/vivaui/viva/app"
)

// FolderOpener runs filesystem lookup and desktop integration off the window
// thread. Open, Busy and Wake belong to the window. A buffered result lets the
// worker finish even if the window closes before its next wake.
type FolderOpener struct {
	result <-chan error
}

func (o *FolderOpener) Busy() bool { return o.result != nil }

func (o *FolderOpener) Open(invalidator *app.Invalidator, locate func() (string, error)) {
	if o.Busy() {
		return
	}
	result := make(chan error, 1)
	o.result = result
	go func() {
		dir, err := locate()
		if err == nil {
			err = app.RevealPath(dir)
		}
		result <- err
		if invalidator != nil {
			invalidator.Invalidate()
		}
	}()
}

// Wake consumes a completed result at most once, without waiting for the OS.
func (o *FolderOpener) Wake() error {
	select {
	case err := <-o.result:
		o.result = nil
		if err != nil {
			return fmt.Errorf("打开目录失败：%w", err)
		}
	default:
	}
	return nil
}
