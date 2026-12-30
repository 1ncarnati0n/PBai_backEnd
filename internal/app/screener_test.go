package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

// failing answers with a listing's own error, if it has one.
type failing struct {
	scripted
	errs map[string]error
}

func (f *failing) RecentBars(_ context.Context, _ domain.Market, code string) (domain.BarSet, error) {
	f.reads++
	return domain.BarSet{Provider: "mock", Adjusted: true, Bars: f.bars}, f.errs[code]
}

func screening(t *testing.T, n int) (*failing, func(offset int) (ScreenPage, error)) {
	t.Helper()
	var all []domain.Security
	for i := range n {
		all = append(all, sec(domain.MarketUS, fmt.Sprintf("S%02d", i), "n", "STOCK"))
	}
	store, r := newStore(t), &failing{scripted: scripted{bars: flat(63, 100)}, errs: map[string]error{}}
	c := NewCharts(r, store, "mock")
	c.now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
	s := NewSecurities(&listed{all: all}, nil, store)
	return r, func(offset int) (ScreenPage, error) { return s.Screen(ctx, c, "", "", "", offset) }
}

// A refusal ends the page, is reported, and leaves no listing behind.
func TestScreenStopsWhenRefused(t *testing.T) {
	for _, refusal := range []error{&marketdata.RateLimitError{RetryAfter: time.Minute}, marketdata.ErrCredentials, marketdata.ErrForbidden} {
		r, screen := screening(t, 12)
		r.errs["S03"] = refusal
		p, err := screen(0)
		if err != nil || len(p.Rows) != 3 || p.Total != 12 || r.reads != 4 {
			t.Fatalf("%v: %d of %d after %d reads, %v", refusal, len(p.Rows), p.Total, r.reads, err)
		}
		if _, err = screen(3); !errors.Is(err, refusal) || r.reads != 5 {
			t.Fatalf("%v: %v after %d reads", refusal, err, r.reads)
		}
		delete(r.errs, "S03")
		if p, err = screen(3); err != nil || len(p.Rows) != 8 || p.Rows[0].Security.Code != "S03" || p.Rows[0].Factors == nil {
			t.Fatalf("%v: resumed with %+v, %v", refusal, p, err)
		}
	}
}

// One broken listing is noted and passed; a page of nothing else is an outage.
func TestScreenPassesOneBrokenListing(t *testing.T) {
	r, screen := screening(t, 12)
	r.errs["S03"] = marketdata.ErrUpstream
	p, err := screen(0)
	if err != nil || len(p.Rows) != 8 || p.Rows[3].Note == "" || p.Rows[4].Factors == nil {
		t.Fatalf("%+v, %v", p, err)
	}
	r, screen = screening(t, 12)
	for i := range 12 {
		r.errs[fmt.Sprintf("S%02d", i)] = marketdata.ErrUpstream
	}
	if _, err = screen(0); !errors.Is(err, ErrUpstream) || r.reads != 8 {
		t.Fatalf("%v after %d reads", err, r.reads)
	}
}
