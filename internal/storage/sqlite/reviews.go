package sqlite

import (
	"context"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func (s *Store) AddReview(ctx context.Context, r domain.CandidateReview) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO candidate_reviews(candidate_id,at,verdict,reason) VALUES(?,?,?,?)", r.CandidateID, formatTime(r.At), r.Verdict, r.Reason)
	return err
}

func (s *Store) Reviews(ctx context.Context) ([]domain.CandidateReview, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT candidate_id,at,verdict,reason FROM candidate_reviews ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []domain.CandidateReview
	for rows.Next() {
		var r domain.CandidateReview
		var at string
		if err := rows.Scan(&r.CandidateID, &at, &r.Verdict, &r.Reason); err != nil {
			return nil, err
		}
		if r.At, err = time.Parse(timeLayout, at); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}
