package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestRunsSurviveRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "review.db")
	open := func() (*Store, func()) {
		db, _, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		s, err := NewStore(ctx, db, "mock")
		if err != nil {
			t.Fatal(err)
		}
		return s, func() { db.Close() }
	}
	s, closeDB := open()
	for _, state := range []string{"incomplete", "failed", "ok"} {
		if err := s.RecordRun(ctx, domain.CaptureRun{At: time.Now(), State: state, Attempts: 2}); err != nil {
			t.Fatal(err)
		}
	}
	closeDB()
	s, closeDB = open()
	defer closeDB()
	list, err := s.RecentRuns(ctx)
	if err != nil || len(list) != 3 || list[0].State != "ok" || list[2].Attempts != 2 {
		t.Fatal(list, err)
	}
}
