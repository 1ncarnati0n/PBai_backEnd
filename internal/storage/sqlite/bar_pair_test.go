package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestPairSharesRowsAndRollsBack(t *testing.T) {
	ctx := t.Context()
	db, _, err := Open(ctx, filepath.Join(t.TempDir(), "pbai.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := NewStore(ctx, db, "mock")
	if err != nil {
		t.Fatal(err)
	}
	price := decimal.NewFromInt(42)
	adj := domain.BarSet{ID: "a", Market: domain.MarketKR, Code: "005930", Provider: "mock", Adjusted: true, CapturedAt: time.Now(), Bars: []domain.Bar{{Date: "2026-01-02", Open: price, High: price, Low: price, Close: price}}}
	raw := adj
	raw.ID, raw.Adjusted = "r", false
	if err := store.AddChartPair(ctx, adj, raw); err != nil {
		t.Fatal(err)
	}
	adj.ID = "next"
	if err := store.AddChartPair(ctx, adj, raw); err == nil {
		t.Fatal("duplicate ID accepted")
	}
	var bars, sets int
	if err := db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM bars),(SELECT count(*) FROM bar_sets)").Scan(&bars, &sets); err != nil || bars != 1 || sets != 2 {
		t.Fatal(err, bars, sets)
	}
}
