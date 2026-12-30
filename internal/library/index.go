package library

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/sqlitefile"
	"github.com/lizhian/vam/internal/storage"
)

// The array position is the SQLite user_version before each migration.
// Existing entries are append-only. Schema changes and version advance commit together.
var migrations = [...]string{
	`CREATE TABLE skill_sources (
	id INTEGER PRIMARY KEY,
	safe TEXT NOT NULL UNIQUE,
	installed_at INTEGER NOT NULL
);
CREATE TABLE skills (
	id INTEGER PRIMARY KEY,
	source_id INTEGER NOT NULL REFERENCES skill_sources(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	installed_at INTEGER NOT NULL,
	UNIQUE(source_id, name)
);`,
	`CREATE TABLE expired_skills (
	source TEXT NOT NULL,
	skill TEXT NOT NULL,
	PRIMARY KEY(source, skill)
);`,
}

// prepareRoot distinguishes a first run from a missing library before
// creating directories. The old index can warn about a missing root, never
// supply installed skills. An existing empty root remains authoritative.
func (c Config) prepareRoot() error {
	info, err := os.Stat(c.Root)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("技能库路径不是目录：%s", c.Root)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	info, err = os.Stat(c.DBPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		db, err := sqlitefile.OpenReadOnly(c.DBPath)
		if err != nil {
			return err
		}
		defer db.Close()
		var populated bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM skill_sources)").Scan(&populated); err != nil {
			return fmt.Errorf("无法确认丢失的技能目录 %s 是否为空: %w", c.Root, err)
		}
		if populated {
			return fmt.Errorf("原技能目录 %s 不存在，已保留索引和项目选择，请恢复目录后重启", c.Root)
		}
	}
	return os.MkdirAll(c.Root, 0o700)
}

// openIndex opens the SQLite file and brings it up to the current schema.
func openIndex(path string) (*sql.DB, error) {
	db, err := sqlitefile.Open(path)
	if err != nil {
		return nil, err
	}
	// One connection: the index is a cache of a few hundred rows, and a single
	// writer keeps the rebuilds from queueing on each other.
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA journal_mode = WAL`,
		`PRAGMA busy_timeout = 5000`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, err
		}
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > len(migrations) {
		return fmt.Errorf("library: 不支持索引版本 %d（当前版本 %d）", version, len(migrations))
	}
	for ; version < len(migrations); version++ {
		if _, err := tx.Exec(migrations[version]); err != nil {
			return fmt.Errorf("library: 迁移到 %d 失败: %w", version+1, err)
		}
		// PRAGMA takes no parameters. The value is the migration position.
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version+1)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// A failed rebuild invalidates the old rows, but leaves expiration data usable.
// Call during startup or with catalogMu held.
func (l *Library) rebuild() {
	if l.db == nil {
		return
	}
	catalog := l.scan()
	err := catalog.Err
	if err == nil {
		err = l.replaceIndex(catalog.Sources)
	}
	l.indexReady = err == nil
	if err != nil {
		log.Printf("library: 重建索引失败，改用磁盘扫描: %v", err)
	}
}

// replaceIndex rewrites only derived rows. Expiration marks have no foreign
// keys to the disposable index and must survive every replacement.
func (l *Library) replaceIndex(sources []domain.Source) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{`DELETE FROM skills`, `DELETE FROM skill_sources`} {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	for _, source := range sources {
		installed := source.InstalledAt.Unix()
		result, err := tx.Exec(`INSERT INTO skill_sources(safe, installed_at) VALUES(?,?)`, source.Name, installed)
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		for _, skill := range source.Skills {
			if _, err := tx.Exec(`INSERT INTO skills(source_id, name, installed_at) VALUES(?,?,?)`, id, skill.Name, installed); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// indexed reads the sources back out of the index, in the order the tree shows
// them: by directory, and by skill name inside one.
func (l *Library) indexed() ([]domain.Source, error) {
	rows, err := l.db.Query(`
SELECT s.safe, s.installed_at, k.name, e.skill IS NOT NULL
FROM skill_sources s LEFT JOIN skills k ON k.source_id = s.id
LEFT JOIN expired_skills e ON e.source = s.safe AND e.skill = k.name
ORDER BY s.safe, k.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sources []domain.Source
	for rows.Next() {
		var (
			safe        string
			installedAt int64
			name        sql.NullString
			expired     bool
		)
		if err := rows.Scan(&safe, &installedAt, &name, &expired); err != nil {
			return nil, err
		}
		if len(sources) == 0 || sources[len(sources)-1].Name != safe {
			address, err := storage.ReadSourceAddress(filepath.Join(l.config.Root, safe))
			if err != nil {
				return nil, err
			}
			sources = append(sources, domain.Source{
				Name:        safe,
				Repo:        address,
				InstalledAt: time.Unix(installedAt, 0),
				Skills:      []domain.Skill{},
			})
		}
		if name.Valid {
			last := &sources[len(sources)-1]
			last.Skills = append(last.Skills, domain.Skill{Name: name.String, Expired: expired})
		}
	}
	return sources, rows.Err()
}
