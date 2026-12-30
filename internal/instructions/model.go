// Package instructions owns the local instruction library and its generated AGENTS.md.
package instructions

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
)

const snapshotVersion = 2

type Snippet struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Body    string    `json:"body"`
	Tags    []string  `json:"tags,omitempty"`
	Order   int       `json:"order"`
	Enabled bool      `json:"enabled"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

type Snapshot struct {
	Version     int       `json:"version"`
	Snippets    []Snippet `json:"snippets"`
	Initialized bool      `json:"initialized"`
	Baseline    string    `json:"baseline"`
	Pending     string    `json:"pending,omitempty"`
	Paused      bool      `json:"paused,omitempty"`
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func (s *Snapshot) Snippet(id string) *Snippet {
	for i := range s.Snippets {
		if s.Snippets[i].ID == id {
			return &s.Snippets[i]
		}
	}
	return nil
}

func (s *Snapshot) Add(name, body string) string {
	order := 0
	for _, n := range s.Snippets {
		order = max(order, n.Order+1)
	}
	now := time.Now()
	id := newID()
	s.Snippets = append(s.Snippets, Snippet{ID: id, Name: name, Body: body, Order: order, Created: now, Updated: now})
	return id
}

func (s *Snapshot) Enable(id string, value bool) {
	if n := s.Snippet(id); n != nil {
		n.Enabled = value
	}
}

func compareSnippetOrder(a, b *Snippet) int { return cmp.Compare(a.Order, b.Order) }

// Ordered returns a stable view in manual order without moving the stored
// records. The pointers belong to this snapshot and are valid until Add.
func (s *Snapshot) Ordered() []*Snippet {
	list := make([]*Snippet, len(s.Snippets))
	for i := range s.Snippets {
		list[i] = &s.Snippets[i]
	}
	slices.SortStableFunc(list, compareSnippetOrder)
	return list
}

// Move inserts a snippet before another; an empty before appends to the list.
func (s *Snapshot) Move(id, before string) error {
	item := s.Snippet(id)
	if item == nil {
		return errors.New("片段不存在")
	}
	if id == before {
		return nil
	}
	list := s.Ordered()
	from := slices.Index(list, item)
	list = slices.Delete(list, from, from+1)
	at := len(list)
	if before != "" {
		at = slices.IndexFunc(list, func(n *Snippet) bool { return n.ID == before })
		if at < 0 {
			return errors.New("目标片段不存在")
		}
	}
	list = slices.Insert(list, at, item)
	for i, n := range list {
		n.Order = i
	}
	return nil
}

func (s *Snapshot) Merge() string {
	parts := make([]string, 0, len(s.Snippets))
	for _, n := range s.Ordered() {
		if !n.Enabled {
			continue
		}
		body := strings.Trim(n.Body, "\r\n")
		if strings.TrimSpace(body) != "" {
			parts = append(parts, body)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n\n") + "\n"
}

func Matches(n *Snippet, query string) bool {
	if strings.TrimSpace(query) == "" {
		return true
	}
	hay := strings.ToLower(n.Name + "\n" + n.Body + "\n" + strings.Join(n.Tags, " "))
	for _, q := range strings.Split(strings.ToLower(query), "|") {
		q = strings.TrimSpace(q)
		if q != "" && strings.Contains(hay, q) {
			return true
		}
	}
	return false
}

func (s *Snapshot) Validate() error {
	if s.Version != snapshotVersion {
		return errors.New("不支持的指令库版本")
	}
	ids := map[string]bool{}
	for _, n := range s.Snippets {
		if n.ID == "" || ids[n.ID] {
			return errors.New("重复或缺少 ID")
		}
		ids[n.ID] = true
	}
	return nil
}
