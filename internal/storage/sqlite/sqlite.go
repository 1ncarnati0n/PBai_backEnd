// Package sqlite opens the PBai database and applies the embedded Goose migrations.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// Open opens (creating if needed) the database at path and migrates it to the
// latest version. It returns the schema version after migration.
func Open(ctx context.Context, path string) (*sql.DB, int64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, 0, fmt.Errorf("create db dir: %w", err)
	}
	// modernc runs each _pragma on every new connection, one statement each.
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, 0, err
	}
	// shortcut: one connection serialises all access; raise it with a read pool if reads queue up.
	db.SetMaxOpenConns(1)

	version, err := migrate(ctx, db)
	if err != nil {
		db.Close()
		return nil, 0, err
	}
	return db, version, nil
}

// Backup copies the database beside itself before the first start of a day.
// shortcut: old copies are never deleted; prune them by hand if they pile up.
func Backup(ctx context.Context, path string, now time.Time) error {
	to := path + "." + now.Format(time.DateOnly)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil // nothing recorded yet
	}
	if _, err := os.Stat(to); err == nil {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return err
	}
	defer db.Close()
	part := to + ".part" // a copy cut short must not pass for a whole one
	if err := os.Remove(part); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", part); err != nil {
		return fmt.Errorf("back up the database: %w", err)
	}
	return os.Rename(part, to)
}

func migrate(ctx context.Context, db *sql.DB) (int64, error) {
	dir, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return 0, err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, dir)
	if err != nil {
		return 0, fmt.Errorf("migrations: %w", err)
	}
	has, err := p.GetDBVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("schema version: %w", err)
	}
	known := p.ListSources()
	if newest := known[len(known)-1].Version; has > newest { // older code, after newer code moved this database on
		return 0, fmt.Errorf("the database has schema %d but this code only knows %d: run the newer branch, or put back a copy from before", has, newest)
	}
	if _, err := p.Up(ctx); err != nil {
		return 0, fmt.Errorf("migrate: %w", err)
	}
	return p.GetDBVersion(ctx)
}
