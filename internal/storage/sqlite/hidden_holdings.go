package sqlite

import (
	"context"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/storage/sqlite/dbgen"
)

func (s *Store) HideHolding(ctx context.Context, accountID string, x domain.Security, at time.Time) error {
	return s.q.UpsertHiddenHolding(ctx, dbgen.UpsertHiddenHoldingParams{AccountID: accountID, Market: string(x.Market), Code: x.Code, Name: x.Name, HiddenAt: formatTime(at)})
}

func (s *Store) UnhideHolding(ctx context.Context, accountID string, m domain.Market, code string) error {
	n, err := s.q.DeleteHiddenHolding(ctx, dbgen.DeleteHiddenHoldingParams{AccountID: accountID, Market: string(m), Code: code})
	if err == nil && n == 0 {
		return domain.ErrNotFound
	}
	return err
}

// HiddenHoldings gives market, code and name.
func (s *Store) HiddenHoldings(ctx context.Context, accountID string) ([]domain.Security, error) {
	rows, err := s.q.ListHiddenHoldings(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Security, len(rows))
	for i, r := range rows {
		out[i] = domain.Security{Market: domain.Market(r.Market), Code: r.Code, Name: r.Name}
	}
	return out, nil
}
