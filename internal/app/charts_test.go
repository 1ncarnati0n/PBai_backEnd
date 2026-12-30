package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

// scripted serves whatever series the test sets.
type scripted struct {
	bars  []domain.Bar
	err   error
	reads int
	wait  time.Duration
}

func (s *scripted) DailyBars(context.Context, domain.Market, string) (domain.BarSet, error) {
	s.reads++
	time.Sleep(s.wait)
	return domain.BarSet{Provider: "mock", Adjusted: true, Bars: s.bars}, s.err
}

func (s *scripted) HistoryBars(ctx context.Context, m domain.Market, code string, depth int) (domain.BarSet, error) {
	return s.DailyBars(ctx, m, code)
}

func (s *scripted) RecentBars(ctx context.Context, m domain.Market, code string) (domain.BarSet, error) {
	return s.DailyBars(ctx, m, code)
}

// flat is n daily bars at price from 2026-01-01.
func flat(n int, price int64) []domain.Bar {
	p := decimal.NewFromInt(price)
	out := make([]domain.Bar, n)
	for i := range out {
		out[i] = domain.Bar{Date: time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), Open: p, High: p, Low: p, Close: p, Volume: p}
	}
	return out
}

func mustChart(t *testing.T) func(ChartView, error) ChartView {
	t.Helper()
	return func(v ChartView, err error) ChartView {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// After a split the provider rewrites the past. The chart must hold only the
// new prices, and the old download must still read as it was.
func TestSplitDoesNotMixDownloads(t *testing.T) {
	r := &scripted{bars: flat(20, 100)}
	c := NewCharts(r, newStore(t), "mock")
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	first := mustChart(t)(c.Capture(ctx, domain.MarketKR, "0101n0", ChartOptions{}))
	r.bars, now = flat(21, 50), now.Add(time.Hour)
	second := mustChart(t)(c.Capture(ctx, domain.MarketKR, "0101N0", ChartOptions{}))

	latest := mustChart(t)(c.Latest(ctx, domain.MarketKR, "0101n0", ChartOptions{}))
	if !reflect.DeepEqual(latest, second) || latest.Code != "0101N0" || len(latest.Bars) != 21 {
		t.Errorf("latest = %+v", latest)
	}
	for _, b := range latest.Bars {
		if b.Close.String() != "50" {
			t.Fatalf("%s kept the pre-split close %s", b.Date, b.Close)
		}
	}
	if old := mustChart(t)(c.BarSet(ctx, first.BarSetID, ChartOptions{})); !reflect.DeepEqual(old, first) {
		t.Errorf("first set changed: %+v", old)
	}
}

func TestUnfinishedBarStaysOutOfIndicators(t *testing.T) {
	bars := flat(21, 100)
	bars[20].Close, bars[20].High = decimal.NewFromInt(900), decimal.NewFromInt(900)
	c := NewCharts(&scripted{bars: bars}, newStore(t), "mock")
	c.now = func() time.Time { return time.Date(2026, 1, 21, 10, 59, 0, 0, time.UTC) } // 19:59 in Seoul
	v := mustChart(t)(c.Capture(ctx, domain.MarketKR, "005930", ChartOptions{}))
	sma := v.SMA[0]
	if sma.Window != 20 || len(sma.Values) != 21 || sma.Values[18] != nil || sma.Values[19] == nil || sma.Values[19].String() != "100" || sma.Values[20] != nil {
		t.Errorf("SMA = %+v", sma)
	}
	if f, l := v.Bars[0], v.Bars[20]; f.Change != nil || f.ChangeRatePct != nil || l.Change.String() != "800" || l.ChangeRatePct.String() != "800" {
		t.Errorf("changes = %v %v, %v %v", f.Change, f.ChangeRatePct, l.Change, l.ChangeRatePct)
	}
	if !v.Bars[19].Finished || v.Bars[20].Finished {
		t.Error("only the last bar is unfinished")
	}

	c.now = func() time.Time { return time.Date(2026, 1, 21, 11, 0, 0, 0, time.UTC) }
	v = mustChart(t)(c.Capture(ctx, domain.MarketKR, "005930", ChartOptions{}))
	if got := v.SMA[0].Values[20]; !v.Bars[20].Finished || got == nil || got.String() != "140" { // (19*100+900)/20
		t.Errorf("finished SMA = %v", got)
	}
}

func TestChartFailures(t *testing.T) {
	store := newStore(t)
	c := NewCharts(&scripted{err: marketdata.ErrUnknownSymbol}, store, "mock")
	if _, err := c.Capture(ctx, domain.MarketKR, "999999", ChartOptions{}); !errors.Is(err, ErrUnknownSymbol) {
		t.Errorf("unknown symbol: %v", err)
	}
	if _, err := c.Latest(ctx, domain.MarketKR, "999999", ChartOptions{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a failed download was stored: %v", err)
	}
	if _, err := NewCharts(nil, store, "mock").Capture(ctx, domain.MarketKR, "005930", ChartOptions{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no provider: %v", err)
	}
}

func TestOverlappingDownloadsAreShared(t *testing.T) {
	store := newStore(t)
	synctest.Test(t, func(t *testing.T) {
		r := &scripted{bars: flat(3, 100), wait: time.Second}
		c := NewCharts(r, store, "mock")
		ids := make(chan string, 2)
		for range 2 {
			go func() {
				v, err := c.Capture(ctx, domain.MarketKR, "005930", ChartOptions{})
				if err != nil {
					t.Error(err)
				}
				ids <- v.BarSetID
			}()
		}
		if a, b := <-ids, <-ids; a != b || r.reads != 1 {
			t.Errorf("%d reads, sets %s and %s", r.reads, a, b)
		}
	})
}

func TestIndicatorsSkipTheUnfinishedBarAndReachAhead(t *testing.T) {
	bars := flat(60, 100) // 2026-01-01 to 2026-03-01
	c := NewCharts(&scripted{bars: bars}, newStore(t), "mock")
	c.now = func() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC) } // 09:00 in Seoul
	v := mustChart(t)(c.Capture(ctx, domain.MarketKR, "005930", ChartOptions{Indicators: []string{"bb", "ichimoku:9:26:52"}}))
	bb := v.Indicators[0]
	if bb.Key != "bb:20:2" || len(bb.Lines) != 3 {
		t.Fatalf("bb = %+v", bb)
	}
	for _, l := range bb.Lines {
		if len(l.Values) != 60 || l.Values[18] != nil || l.Values[19] == nil || l.Values[19].String() != "100" || l.Values[59] != nil {
			t.Errorf("bb %s = %v", l.ID, l.Values)
		}
	}
	if got := v.Indicators[1].Lines; got[2].Offset != 25 || got[4].Offset != -25 {
		t.Errorf("ichimoku offsets = %d, %d", got[2].Offset, got[4].Offset)
	}
	if len(v.FutureDates) != 25 || v.FutureDates[0] != "2026-03-02" || v.FutureDates[5] != "2026-03-09" {
		t.Errorf("future = %v", v.FutureDates)
	}
	for _, bad := range []string{"nope", "bb:1", "bb:20:2:3", "sma:2.5", "sma:NaN", "macd:26:12"} {
		if _, err := c.Latest(ctx, domain.MarketKR, "005930", ChartOptions{Indicators: []string{bad}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestHeikinAshiAfterGrouping(t *testing.T) {
	n := decimal.NewFromInt
	bars := []domain.Bar{
		{Date: "2026-01-05", Open: n(10), High: n(18), Low: n(8), Close: n(12)},
		{Date: "2026-01-06", Open: n(20), High: n(24), Low: n(20), Close: n(22)},
		{Date: "2026-01-07", Open: n(8), High: n(10), Low: n(6), Close: n(8)},
	}
	c := NewCharts(&scripted{bars: bars}, newStore(t), "mock")
	c.now = func() time.Time { return time.Date(2026, 1, 7, 1, 0, 0, 0, time.UTC) }
	v := mustChart(t)(c.Capture(ctx, domain.MarketKR, "005930", ChartOptions{}))
	want := [][4]string{{"11", "18", "8", "12"}, {"11.5", "24", "11.5", "21.5"}, {"16.5", "16.5", "6", "8"}}
	for i, b := range v.Bars {
		h := b.HeikinAshi
		if got := [4]string{h.Open.String(), h.High.String(), h.Low.String(), h.Close.String()}; got != want[i] {
			t.Fatalf("bar %d: %v, want %v", i, got, want[i])
		}
	}
	if b := v.Bars[2]; b.Finished || !b.Change.Equal(n(-14)) || !b.High.Equal(n(10)) {
		t.Fatal(b)
	}
	weekly := mustChart(t)(c.BarSet(ctx, v.BarSetID, ChartOptions{Interval: domain.Week}))
	if b := weekly.Bars[0]; !b.HeikinAshi.Open.Equal(n(9)) || !b.HeikinAshi.Close.Equal(n(12)) {
		t.Fatal(b)
	}
}

func TestChartPagePreservesIndicators(t *testing.T) {
	bars := flat(260, 100)
	for i := range bars {
		bars[i].Close = decimal.NewFromInt(int64(i + 101))
		bars[i].High = bars[i].Close
	}
	c := NewCharts(&scripted{bars: bars}, newStore(t), "mock")
	c.now = func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	options := ChartOptions{Indicators: []string{"sma:20", "ichimoku:9:26:52"}}
	full := mustChart(t)(c.Capture(ctx, domain.MarketKR, "005930", options))
	options.Limit, options.Skip = 30, 50
	page := mustChart(t)(c.BarSet(ctx, full.BarSetID, options))
	if page.TotalBars != 260 || len(page.FutureDates) != 0 || !reflect.DeepEqual(page.Bars, full.Bars[180:210]) ||
		!reflect.DeepEqual(page.SMA[2].Values, full.SMA[2].Values[180:210]) {
		t.Fatal("page lost its original bars or warm-up")
	}
	for i, study := range page.Indicators {
		for j, line := range study.Lines {
			if !reflect.DeepEqual(line.Values, full.Indicators[i].Lines[j].Values[180:210]) {
				t.Fatal(study.Key, line.ID)
			}
		}
	}
	options.Interval = domain.Week
	options.Limit, options.Skip = 3, 0
	week := mustChart(t)(c.BarSet(ctx, full.BarSetID, options))
	if len(week.Bars) != 3 || week.TotalBars >= 260 || week.Bars[2].Through != bars[259].Date {
		t.Fatal("paging must follow aggregation")
	}
}
