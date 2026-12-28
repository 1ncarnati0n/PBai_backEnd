package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func (s *Store) RecordRun(ctx context.Context, r domain.CaptureRun) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO capture_runs(recorded,state,detail,attempts) VALUES(?,?,?,?)", formatTime(r.At), r.State, r.Detail, r.Attempts)
	return err
}

func (s *Store) RecentRuns(ctx context.Context) ([]domain.CaptureRun, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT recorded,state,detail,attempts FROM capture_runs ORDER BY id DESC LIMIT 60")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.CaptureRun{}
	for rows.Next() {
		var r domain.CaptureRun
		var at string
		if err := rows.Scan(&at, &r.State, &r.Detail, &r.Attempts); err != nil {
			return nil, err
		}
		if r.At, err = time.Parse(timeLayout, at); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (s *Store) AddNote(ctx context.Context, n domain.InvestmentNote) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO investment_notes(id,snapshot_id,bar_set_id,created,reason,review_condition,review_date) VALUES(?,?,?,?,?,?,?)`,
		n.ID, n.SnapshotID, n.BarSetID, formatTime(n.Created), n.Reason, n.Condition, n.ReviewDate)
	return err
}

func (s *Store) ReviewNote(ctx context.Context, account, id string, at time.Time) error {
	var key string
	err := s.db.QueryRowContext(ctx, `UPDATE investment_notes SET reviewed=COALESCE(reviewed,?)
 WHERE id=? AND snapshot_id IN (SELECT id FROM snapshots WHERE account_id=?) RETURNING id`, formatTime(at), id, account).Scan(&key)
	return notFound(err)
}

func (s *Store) Notes(ctx context.Context, account string) ([]domain.InvestmentNote, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n.id,n.snapshot_id,n.bar_set_id,b.market,b.code,n.created,n.reason,n.review_condition,n.review_date,n.reviewed
 FROM investment_notes n JOIN snapshots s ON n.snapshot_id=s.id JOIN bar_sets b ON b.id=n.bar_set_id
 WHERE s.account_id=? ORDER BY n.created DESC,n.id DESC`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.InvestmentNote{}
	for rows.Next() {
		var n domain.InvestmentNote
		var created string
		var reviewed sql.NullString
		if err := rows.Scan(&n.ID, &n.SnapshotID, &n.BarSetID, &n.Market, &n.Code, &created, &n.Reason, &n.Condition, &n.ReviewDate, &reviewed); err != nil {
			return nil, err
		}
		if n.Created, err = time.Parse(timeLayout, created); err != nil {
			return nil, err
		}
		if reviewed.Valid {
			at, err := time.Parse(timeLayout, reviewed.String)
			if err != nil {
				return nil, err
			}
			n.Reviewed = &at
		}
		list = append(list, n)
	}
	return list, rows.Err()
}
