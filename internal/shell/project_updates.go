package shell

import (
	"context"
	"github.com/lizhian/viva-agents-manager/internal/domain"
)

func (s notifyingStore) CanEnable(source, skill string) error {
	if store, ok := s.Store.(interface{ CanEnable(string, string) error }); ok {
		return store.CanEnable(source, skill)
	}
	return domain.ErrUnsupported
}

// notifyingStore preserves the skill library interface while notifying the window
// after mutations (including partial failures) that can affect project output.
type notifyingStore struct {
	domain.Store
	changed func()
}

func (s notifyingStore) SetEnabled(source, skill string, on bool) error {
	err := s.Store.SetEnabled(source, skill, on)
	s.changed()
	return err
}
func (s notifyingStore) SetExpired(source, skill string, on bool) error {
	err := s.Store.SetExpired(source, skill, on)
	s.changed()
	return err
}
func (s notifyingStore) Install(ctx context.Context, repo string, progress func(domain.Progress)) error {
	err := s.Store.Install(ctx, repo, progress)
	s.changed()
	return err
}
func (s notifyingStore) UpdateAll(ctx context.Context, progress func(domain.UpdateProgress)) []domain.UpdateResult {
	result := s.Store.UpdateAll(ctx, progress)
	s.changed()
	return result
}
