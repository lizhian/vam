// Package sqlitefile opens literal filesystem paths with explicit access.
// Schema, transactions and connection policy belong to the database owner.
package sqlitefile

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Open opens the application's writable database, creating it if needed.
func Open(path string) (*sql.DB, error) {
	return open(path, "rwc")
}

// OpenReadOnly cannot create a missing database or run write statements.
func OpenReadOnly(path string) (*sql.DB, error) {
	return open(path, "ro")
}

func open(path, mode string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name := filepath.ToSlash(abs)
	// A Windows drive must be part of the path, not the URL authority.
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: "mode=" + mode}
	return sql.Open("sqlite", uri.String())
}
