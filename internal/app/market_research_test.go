package app

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata/mock"
)

func TestDomesticPlanAndPairs(t *testing.T) {
	store := newStore(t)
	feed := mock.New()
	feed.Now = func() time.Time { return time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC) }
	charts := NewCharts(feed, store, "mock")
	charts.now = feed.Now
	b := NewBacktests(store, feed)
	got(b.Refresh(ctx))
	s := defaults(t, b)
	s.Weights = []domain.BacktestWeight{}
	s.Plan = &domain.BacktestPlan{KoreaCode: "005930", KoreaPct: decimal.NewFromInt(100), MonthlyKRW: decimal.NewFromInt(100000), ExpensePct: decimal.New(1, -1)}
	if _, err := b.Run(ctx, s); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing history: %v", err)
	}
	for range 2 {
		view := got(charts.Capture(ctx, domain.MarketKR, "005930", ChartOptions{}))
		raw := got(store.BarSet(ctx, view.RawBarSetID))
		set := got(store.BarSet(ctx, view.BarSetID))
		if raw.Adjusted || len(raw.Bars) != 1000 || !set.Adjusted || set.RawID != raw.ID || len(set.Bars) != len(raw.Bars) {
			t.Fatal("raw pair missing")
		}
	}
	result := got(b.Run(ctx, s))
	saved := got(b.Get(ctx, result.ID))
	run := saved.Runs[0]
	if run.StressPct == nil || run.Cash == nil || !run.Cash.Paid.GreaterThan(s.StartKRW) || !run.Cash.End.Sub(run.Cash.Paid).Equal(run.Cash.Profit) || saved.Sources[len(saved.Sources)-1].Key != "kr_asset" {
		t.Fatalf("missing result: %+v", run.Cash)
	}
	s.Plan.KoreaPct = decimal.NewFromInt(40)
	s.Weights = []domain.BacktestWeight{{Asset: domain.USStock, Pct: decimal.NewFromInt(60)}}
	got(b.Run(ctx, s))
	s.Currency = domain.USD
	if _, err := normalise(s); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted USD deposits")
	}
	s.Currency = domain.KRW
	s.Plan.ExchangePct = decimal.NewFromInt(6)
	if _, err := normalise(s); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted excessive fee")
	}
	got(charts.Capture(ctx, domain.MarketUS, "AAPL", ChartOptions{}))
	mixed := got(charts.Compare(ctx, []string{"KR:005930", "US:AAPL"}, "", ""))
	if x := mixed.Items[0].Factors; x == nil || x.Weight != nil {
		t.Fatalf("mixed %v", x)
	}
	got(charts.Capture(ctx, domain.MarketUS, "NVDA", ChartOptions{}))
	same := got(charts.Compare(ctx, []string{"US:NVDA", "US:AAPL"}, "", ""))
	if x := same.Items[0].Factors; x == nil || x.Weight == nil {
		t.Fatalf("same %v", x)
	}
}

func TestCandidateDecisionHistory(t *testing.T) {
	s, _, store := newResearch(t)
	if err := store.AddAgentRun(ctx, domain.AgentRun{ID: "r", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, "r", nil, "", []domain.CandidateBody{{Model: "fixture", Invented: true, Problems: []string{"bad citation"}}}); err != nil {
		t.Fatal(err)
	}
	c := got(s.Get(ctx)).Candidates[0]
	if _, err := s.Review(ctx, c.ID, "study", "discarded"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.Review(ctx, c.ID, "hold", " "); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	got(s.Review(ctx, c.ID, "hold", "원문 확인"))
	v := got(s.Review(ctx, c.ID, "discard", "근거 없음"))
	if len(v.Candidates[0].Reviews) != 2 || v.Candidates[0].Reviews[0].Verdict != "discard" || len(v.Evaluations) != 1 || v.Evaluations[0].Passed != 0 || v.Evaluations[0].Reviewed != 1 {
		t.Fatal(v)
	}
}
