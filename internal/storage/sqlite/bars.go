package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/storage/sqlite/dbgen"
)

// AddBarSet inserts the set and all its bars, or nothing.
func (s *Store) AddBarSet(ctx context.Context, set domain.BarSet) error {
	return s.addSets(ctx, set)
}
func (s *Store) AddChartPair(ctx context.Context, adjusted, raw domain.BarSet) error {
	return s.addSets(ctx, adjusted, raw)
}
func (s *Store) addSets(ctx context.Context, sets ...domain.BarSet) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, set := range sets {
		if err := s.insertSeries(ctx, tx, set); err != nil {
			return err
		}
	}
	if len(sets) == 2 {
		if _, err := tx.ExecContext(ctx, "INSERT INTO bar_pairs VALUES (?,?)", sets[0].ID, sets[1].ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) insertSeries(ctx context.Context, tx *sql.Tx, set domain.BarSet) error {
	q := s.q.WithTx(tx)
	adjusted := int64(0)
	if set.Adjusted {
		adjusted = 1
	}
	if err := q.InsertBarSet(ctx, dbgen.InsertBarSetParams{
		ID: set.ID, Market: string(set.Market), Code: set.Code, Provider: set.Provider, Adjusted: adjusted, CapturedAt: formatTime(set.CapturedAt),
	}); err != nil {
		return err
	}
	payload, err := json.Marshal(set.Bars)
	if err != nil {
		return err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	var owner string
	err = tx.QueryRowContext(ctx, "SELECT owner FROM bar_payloads WHERE digest=? LIMIT 1", digest).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		owner = set.ID
	} else if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO bar_payloads VALUES (?,?,?)", set.ID, digest, owner); err != nil {
		return err
	}
	if owner != set.ID {
		return nil
	}
	for _, b := range set.Bars {
		if err := q.InsertBar(ctx, dbgen.InsertBarParams{
			SetID: set.ID, TradeDate: b.Date,
			Open: b.Open.String(), High: b.High.String(), Low: b.Low.String(), Close: b.Close.String(), Volume: b.Volume.String(),
		}); err != nil {
			return fmt.Errorf("bar %s: %w", b.Date, err)
		}
	}
	return nil
}

func (s *Store) BarSet(ctx context.Context, id string) (domain.BarSet, error) {
	r, err := s.q.GetBarSet(ctx, id)
	if err != nil {
		return domain.BarSet{}, notFound(err)
	}
	at, err := time.Parse(timeLayout, r.CapturedAt)
	if err != nil {
		return domain.BarSet{}, err
	}
	var owner string
	if err := s.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT owner FROM bar_payloads WHERE set_id=?),?)", id, id).Scan(&owner); err != nil {
		return domain.BarSet{}, err
	}
	rows, err := s.q.ListBars(ctx, owner)
	if err != nil {
		return domain.BarSet{}, err
	}
	set := domain.BarSet{
		ID: r.ID, Market: domain.Market(r.Market), Code: r.Code, Provider: r.Provider, Adjusted: r.Adjusted == 1, CapturedAt: at,
		Bars: make([]domain.Bar, len(rows)),
	}
	if err := s.db.QueryRowContext(ctx, "SELECT raw_id FROM bar_pairs WHERE adjusted_id=?", id).Scan(&set.RawID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.BarSet{}, err
	}
	var p decimals
	for i, b := range rows {
		set.Bars[i] = domain.Bar{Date: b.TradeDate, Open: p.parse(b.Open), High: p.parse(b.High), Low: p.parse(b.Low), Close: p.parse(b.Close), Volume: p.parse(b.Volume)}
	}
	return set, p.err
}

// LatestBarSet is the security's newest set of adjusted bars.
func (s *Store) LatestBarSet(ctx context.Context, m domain.Market, code string) (domain.BarSet, error) {
	id, err := s.q.LatestAdjustedBarSetID(ctx, dbgen.LatestAdjustedBarSetIDParams{Market: string(m), Code: code})
	if err != nil {
		return domain.BarSet{}, notFound(err)
	}
	return s.BarSet(ctx, id)
}
