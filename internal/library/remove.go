package library

import (
	"fmt"
	"os"
	"path/filepath"
)

// Remove deletes one source and only the enabled links owned by this library.
func (l *Library) Remove(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	selected, err := l.installed(name)
	if err != nil {
		return err
	}
	for _, skill := range selected.Skills {
		if err := l.links.RemoveIfOwned(name, skill.Name); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(l.config.Root, name)); err != nil {
		return err
	}
	l.rebuild()
	if l.db != nil {
		if _, err := l.db.Exec(`DELETE FROM expired_skills WHERE source=?`, name); err != nil {
			return fmt.Errorf("来源已删除，清理过期标记失败: %w", err)
		}
	}
	return nil
}
