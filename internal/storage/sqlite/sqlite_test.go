package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestOpenMigratesAndSetsPragmas(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mock", "pbai.db")

	db, v1, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if v1 < 1 {
		t.Fatalf("schema version = %d, want >= 1", v1)
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000"} {
		var got string
		if err := db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("PRAGMA %s = %q, want %q", pragma, got, want)
		}
	}
	db.Close()

	// Reopening an up-to-date database must be a no-op.
	db, v2, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if v2 != v1 {
		t.Fatalf("version after reopen = %d, want %d", v2, v1)
	}
}

// main and stage share the live database: older code must not write to what newer code has changed.
func TestOpenRefusesANewerSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pbai.db")
	db, v, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (?, 1)", v+1); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, _, err := Open(ctx, path); err == nil {
		db.Close()
		t.Error("opened a database of a newer version")
	}
}

func TestBackupKeepsTheFirstCopyOfADay(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pbai.db")
	day := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	backup := func(now time.Time) {
		t.Helper()
		if err := Backup(ctx, path, now); err != nil {
			t.Fatal(err)
		}
	}
	backup(day) // no database yet: nothing to copy, and none is made
	db, _, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() // stays open, so the rows below are still in the write-ahead log
	add := func() {
		t.Helper()
		if _, err := db.Exec("CREATE TABLE IF NOT EXISTS x (n); INSERT INTO x VALUES (1)"); err != nil {
			t.Fatal(err)
		}
	}
	add()
	backup(day)
	add()
	backup(day.Add(time.Hour))
	backup(day.AddDate(0, 0, 1))
	for name, want := range map[string]int{"2026-12-31": 1, "2027-01-01": 2} {
		c, _, err := Open(ctx, path+"."+name)
		if err != nil {
			t.Fatal(err)
		}
		var got int
		if err := c.QueryRow("SELECT count(*) FROM x").Scan(&got); err != nil || got != want {
			t.Errorf("%s: %d rows, want %d (%v)", name, got, want, err)
		}
		c.Close()
	}
}

func TestStoreRefusesAnotherSource(t *testing.T) {
	ctx := context.Background()
	db, _, err := Open(ctx, filepath.Join(t.TempDir(), "pbai.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tc := range []struct {
		source string
		ok     bool
	}{{"mock", true}, {"mock", true}, {"live", false}} {
		if _, err := NewStore(ctx, db, tc.source); (err == nil) != tc.ok {
			t.Errorf("open as %s: err = %v, want ok=%v", tc.source, err, tc.ok)
		}
	}
}

// A failure halfway must not leave a partial snapshot behind.
func TestSnapshotIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	db, _, err := Open(ctx, filepath.Join(t.TempDir(), "pbai.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := NewStore(ctx, db, "mock")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddAccount(ctx, domain.Account{ID: "a", ProviderRef: "1"}); err != nil {
		t.Fatal(err)
	}
	h := domain.Holding{Market: domain.MarketKR, Code: "005930", Currency: domain.KRW}
	if err := s.AddSnapshot(ctx, domain.Snapshot{ID: "s", AccountID: "a", Source: "mock", Holdings: []domain.Holding{h, h}}); err == nil {
		t.Fatal("the same holding twice was stored")
	}
	if _, err := s.Snapshot(ctx, "s"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("partial snapshot left: err = %v", err)
	}
}
