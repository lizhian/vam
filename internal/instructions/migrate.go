package instructions

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
)

// migrateV1 reads only the old hierarchy. Snippet data has already been
// decoded from the same array in storage order. A later save writes v2.
func migrateV1(data []byte, s *Snapshot) error {
	type folder struct {
		ID, Parent string
		Order      int
		children   []*folder
		snippets   []*Snippet
	}
	var old struct {
		Folders  []folder
		Snippets []struct{ Folder string }
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return err
	}

	byID := map[string]*folder{"": {}}
	for i := range old.Folders {
		f := &old.Folders[i]
		if byID[f.ID] != nil {
			return errors.New("旧指令库的文件夹 ID 无效")
		}
		byID[f.ID] = f
	}
	for i := range old.Folders {
		f := &old.Folders[i]
		parent := byID[f.Parent]
		if parent == nil {
			return errors.New("旧指令库的文件夹层级无效")
		}
		parent.children = append(parent.children, f)
	}
	for i, entry := range old.Snippets {
		n := &s.Snippets[i]
		if byID[n.ID] != nil {
			return errors.New("旧指令库的片段 ID 无效")
		}
		parent := byID[entry.Folder]
		if parent == nil {
			return errors.New("旧片段所在的文件夹不存在")
		}
		parent.snippets = append(parent.snippets, n)
	}

	// Folders precede local snippets. Pinned display order never affected
	// generated output. With one parent per ID a cycle is unreachable from root.
	visited := 0
	ordered := make([]*Snippet, 0, len(s.Snippets))
	var walk func(*folder)
	walk = func(f *folder) {
		visited++
		slices.SortStableFunc(f.children, func(a, b *folder) int { return cmp.Compare(a.Order, b.Order) })
		for _, child := range f.children {
			walk(child)
		}
		slices.SortStableFunc(f.snippets, compareSnippetOrder)
		ordered = append(ordered, f.snippets...)
	}
	walk(byID[""])
	if visited != len(byID) {
		return errors.New("旧指令库的文件夹层级无效")
	}
	for i, n := range ordered {
		n.Order = i
	}
	s.Version = snapshotVersion
	return nil
}
