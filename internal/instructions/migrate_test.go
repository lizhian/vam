package instructions

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/lizhian/vam/internal/storage"
)

func TestLegacyFoldersFlattenWithoutChangingOutput(t *testing.T) {
	s := fixture(t)
	const old = `{"version":1,"snippets":[{"id":"root","name":"Root","body":"R","order":0,"enabled":true,"pinned":true},{"id":"child","name":"Child","body":"C","order":3,"folder":"parent","enabled":true},{"id":"nested","name":"Nested","body":"N","order":9,"folder":"inner","tags":["legacy"],"enabled":false}],"folders":[{"id":"parent","name":"P","order":1},{"id":"inner","name":"I","parent":"parent","order":0}],"initialized":true}`
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal([]byte(old), &legacy); err != nil {
		t.Fatal(err)
	}
	expected := "C\n\nR\n"
	legacy["baseline"], _ = json.Marshal(digest([]byte(expected)))
	data, _ := json.Marshal(legacy)
	if err := storage.WriteFileAtomic(s.Config.path(), data); err != nil {
		t.Fatal(err)
	}
	if err := storage.WriteFileAtomic(s.Config.Target, []byte(expected)); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(s.Config)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.Config.path())
	if string(before) != string(data) {
		t.Fatal("Open must not write before successful initialization")
	}
	entries := migrated.Data.Ordered()
	if len(entries) != 3 || entries[0].ID != "nested" || entries[1].ID != "child" || entries[2].ID != "root" {
		t.Fatalf("lost legacy traversal order: %+v", entries)
	}
	if migrated.Data.Snippet("nested").Enabled || migrated.Data.Snippet("nested").Tags[0] != "legacy" {
		t.Fatal("lost metadata")
	}
	if err := migrated.Initialize(); err != nil {
		t.Fatal(err)
	}
	if output(t, migrated) != expected {
		t.Fatal("migration changed generated instructions")
	}
	saved, _ := os.ReadFile(s.Config.path())
	for _, field := range []string{`"folders"`, `"folder"`, `"pinned"`} {
		if strings.Contains(string(saved), field) {
			t.Fatalf("obsolete metadata persisted: %s", field)
		}
	}
	restarted, err := Open(s.Config)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Data.Version != 2 || len(restarted.Data.Snippets) != 3 || restarted.Data.Merge() != expected {
		t.Fatal("migration not stable across restart")
	}
}
func TestMalformedLegacyHierarchyDoesNotOverwriteFiles(t *testing.T) {
	s := fixture(t)
	data := []byte(`{"version":1,"folders":[{"id":"a","parent":"b"},{"id":"b","parent":"a"}],"snippets":[]}`)
	if err := storage.WriteFileAtomic(s.Config.path(), data); err != nil {
		t.Fatal(err)
	}
	if err := storage.WriteFileAtomic(s.Config.Target, []byte("untouched")); err != nil {
		t.Fatal(err)
	}
	broken, err := Open(s.Config)
	if err == nil {
		t.Fatal("accepted legacy cycle")
	}
	if broken.Save() == nil {
		t.Fatal("saved invalid library")
	}
	saved, _ := os.ReadFile(s.Config.path())
	if string(saved) != string(data) || output(t, s) != "untouched" {
		t.Fatal("modified files after failed migration")
	}
}

func TestMigrationOrdersLegacySiblingsWithoutIntegerOverflow(t *testing.T) {
	s := fixture(t)
	old := fmt.Sprintf(`{"version":1,"folders":[{"id":"late","order":%d},{"id":"first","order":%d},{"id":"tied","order":%d}],"snippets":[{"id":"b","folder":"first","order":%d},{"id":"a","folder":"first","order":%d},{"id":"c","folder":"tied"},{"id":"d","folder":"late"},{"id":"e"}]}`, math.MaxInt, math.MinInt, math.MinInt, math.MaxInt, math.MinInt)
	if err := storage.WriteFileAtomic(s.Config.path(), []byte(old)); err != nil {
		t.Fatal(err)
	}
	data, err := s.Config.ReadSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	var ids string
	for _, n := range data.Ordered() {
		ids += n.ID
	}
	if ids != "abcde" {
		t.Fatalf("legacy traversal = %q", ids)
	}
}

func TestOrphanAndConflictingLegacyEntriesRejected(t *testing.T) {
	for _, data := range []string{
		`{"version":1,"folders":[{"id":"lost","parent":"missing"}]}`,
		`{"version":1,"folders":[{"id":"same"}],"snippets":[{"id":"same"}]}`,
		`{"version":1,"snippets":[{"id":"lost","folder":"missing"}]}`,
		`{"version":1,"folders":[{"id":"f"},{"id":"f"}]}`,
		`{"version":1,"folders":[{"id":"self","parent":"self"}]}`,
	} {
		s := fixture(t)
		if err := storage.WriteFileAtomic(s.Config.path(), []byte(data)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Config.ReadSnapshot(); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
}

func BenchmarkMigrateLegacyFolders(b *testing.B) {
	var folders, snippets []map[string]string
	parent := ""
	for i := range 400 {
		id := fmt.Sprint("d-", i)
		folders = append(folders, map[string]string{"id": id, "parent": parent})
		snippets = append(snippets, map[string]string{"id": fmt.Sprint("n-", i), "folder": id})
		parent = id
	}
	data, err := json.Marshal(map[string]any{"version": 1, "folders": folders, "snippets": snippets})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		var s Snapshot
		if err := json.Unmarshal(data, &s); err != nil {
			b.Fatal(err)
		}
		if err := migrateV1(data, &s); err != nil || s.Snippets[0].Order != 399 {
			b.Fatal(err)
		}
	}
}
