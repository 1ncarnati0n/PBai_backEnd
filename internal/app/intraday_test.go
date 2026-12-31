package app

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

type minuteFeed struct {
	marketdata.Feed
	now   time.Time
	price int64
	asked []int
}

func (f *minuteFeed) Minutes(_ context.Context, _ domain.Market, _ string, pages int) ([]domain.Minute, error) {
	f.asked = append(f.asked, pages)
	p := decimal.NewFromInt(f.price)
	var out []domain.Minute
	for i := pages*marketdata.MinutePage - 1; i >= 0; i-- {
		out = append(out, domain.Minute{At: f.now.Add(-time.Duration(i) * time.Minute), Open: p, High: p, Low: p, Close: p, Volume: p})
	}
	return out, nil
}

func TestMinutesReadOnlyWhatIsNew(t *testing.T) {
	f := &minuteFeed{now: time.Date(2026, 12, 30, 5, 0, 0, 0, time.UTC), price: 10}
	s := &Intraday{Feed: f, Source: "mock"}
	read := func(unit, pages int, close string) {
		t.Helper()
		f.asked = nil
		v, err := s.Minutes(t.Context(), domain.MarketKR, "005930", unit)
		if err != nil || v.Unit != unit || v.Bars[len(v.Bars)-1].Close.String() != close {
			t.Fatal(v.Unit, err)
		}
		if total := len(f.asked); f.asked[total-1] != pages {
			t.Fatalf("unit %d asked for %v pages", unit, f.asked)
		}
		for i, b := range v.Bars {
			if i > 0 && b.At.Sub(v.Bars[i-1].At) != time.Duration(unit)*time.Minute {
				t.Fatalf("unit %d: a gap or a repeat at %s", unit, b.At)
			}
		}
	}
	read(5, 5, "10")
	f.now, f.price = f.now.Add(2*time.Minute), 11
	read(5, 1, "11")
	read(1, 1, "11")
	read(240, 30, "11") // further back than what is kept
	f.now, f.price = f.now.Add(10*time.Hour), 12
	read(240, 30, "12") // more than a page has happened since
	if _, err := s.Minutes(t.Context(), domain.MarketKR, "005930", 7); err != ErrInvalid {
		t.Fatal(err)
	}
}
