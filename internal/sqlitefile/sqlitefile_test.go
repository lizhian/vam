package sqlitefile_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lizhian/vam/internal/sqlitefile"
)

func TestReadOnlyNeverCreatesOrChangesADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "路径 %2F # index.db")
	read, err := sqlitefile.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := read.Ping(); err == nil {
		t.Error("opened a missing file")
	}
	read.Close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created missing database", err)
	}
	db, err := sqlitefile.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE data (value TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	read, err = sqlitefile.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	if _, err := read.Exec("INSERT INTO data VALUES('changed')"); err == nil {
		t.Error("modified read-only database")
	}
	var count int
	if err := read.QueryRow("SELECT COUNT(*) FROM data").Scan(&count); err != nil || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
}
