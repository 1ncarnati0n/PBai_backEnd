package app

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata/mock"
	"github.com/1ncarnati0n/PBai_backEnd/internal/storage/sqlite"
)

// returnsAt has one snapshot of the mock account taken at noon on 2026-12-24 in Korea.
func returnsAt(t *testing.T, m *mock.Provider, change func([]domain.Transaction) []domain.Transaction) (*Returns, *Charts, string) {
	t.Helper()
	now := func() time.Time { return time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC) }
	m.Now = now
	port, _, id := newService(t, m)
	port.now = now
	must(t)(port.Capture(ctx, id))
	store := port.store.(*sqlite.Store)
	l := NewLedger(&recorded{Provider: m, change: change}, port, NewSecurities(m, m, store))
	l.now = now
	charts := NewCharts(m, store, "mock")
	charts.now = now
	return NewReturns(l, store), charts, id
}

func TestReturnsSince(t *testing.T) {
	s, charts, id := returnsAt(t, mock.New(), nil)
	v, err := s.Since(ctx, id, "069500")
	if err != nil || v.Decision.State != Allowed || v.Since != "2025-03-04" || v.Days != 660 || v.GainKRW.String() != "4209440" {
		t.Fatalf("%+v, %v", v, err)
	}
	// Solved apart from this code: 20,000,000 for 660 days, 15,000,000 for 324, less 326,340 for 142.
	if v.Breakdown == nil || v.Breakdown.DividendsKRW.String() != "74617.5" || v.Breakdown.Unmatched != 0 || !v.Breakdown.RestKRW.IsZero() {
		t.Fatalf("reconciliation: %+v", v.Breakdown)
	}
	if v.Return.PeriodPct.String() != "15.58" {
		t.Errorf("period = %s", v.Return.PeriodPct)
	}
	if v.Benchmark.State != "needs_bars" {
		t.Errorf("before the bars: %+v", v.Benchmark)
	}
	if _, err := charts.Capture(ctx, domain.MarketKR, "069500", ChartOptions{}); err != nil {
		t.Fatal(err)
	}
	v, err = s.Since(ctx, id, "069500")
	b := v.Benchmark
	if err != nil || b.State != "compared" || b.Return == nil || !b.ValueKRW.Add(*b.AheadKRW).Equal(*v.TotalKRW) || b.Through != "2026-12-24" {
		t.Errorf("compared: %+v, %v", b, err)
	}
	// Bars from the day before do not match today's total.
	charts.now = func() time.Time { return time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC) }
	if _, err := charts.Capture(ctx, domain.MarketKR, "360750", ChartOptions{}); err != nil {
		t.Fatal(err)
	}
	if v, err = s.Since(ctx, id, "360750"); err != nil || v.Benchmark.State != "needs_bars" || !strings.Contains(v.Benchmark.Reason, "오래됐") {
		t.Errorf("old bars: %+v, %v", v.Benchmark, err)
	}
	charts.now = s.ledger.now
	// Listed after the first deposit.
	if _, err := charts.Capture(ctx, domain.MarketKR, mock.ShortCode, ChartOptions{}); err != nil {
		t.Fatal(err)
	}
	if v, err = s.Since(ctx, id, mock.ShortCode); err != nil || v.Benchmark.State != "withheld" || !strings.Contains(v.Benchmark.Reason, "첫 입금일") {
		t.Errorf("short: %+v, %v", v.Benchmark, err)
	}
	if v, err = s.Since(ctx, id, ""); err != nil || v.Benchmark != nil {
		t.Errorf("none asked for: %+v, %v", v.Benchmark, err)
	}
}

func TestReturnsAreWithheld(t *testing.T) {
	for want, c := range map[string]struct {
		breaks func(*mock.Provider)
		change func([]domain.Transaction) []domain.Transaction
	}{
		"달러 매수 가능 금액": {func(p *mock.Provider) { p.CashFails = map[domain.Currency]bool{domain.USD: true} }, nil},
		"들어오거나 나간 주식": {nil, func(rows []domain.Transaction) []domain.Transaction {
			x := rows[len(rows)-1]
			x.Type, x.Net = domain.TxSecurityIn, nil
			return append(rows, x)
		}},
		"입금 내역이 없습니다": {nil, func([]domain.Transaction) []domain.Transaction { return nil }},
	} {
		m := mock.New()
		if c.breaks != nil {
			c.breaks(m)
		}
		s, _, id := returnsAt(t, m, c.change)
		v, err := s.Since(ctx, id, "069500")
		if err != nil || v.Decision.State != Withheld || !strings.Contains(v.Decision.Reason, want) || v.Return != nil || v.Benchmark != nil || v.GainKRW != nil {
			t.Errorf("%s: %+v, %v", want, v, err)
		}
	}
}

func TestRestOfAChange(t *testing.T) {
	m := mock.New()
	noon := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	s, _, id := returnsAt(t, m, func(rows []domain.Transaction) []domain.Transaction {
		x, at := rows[len(rows)-1], noon.Add(time.Hour)
		x.Net, x.At, x.Date = won(1_000_000), &at, "2026-12-24"
		return append(rows, x)
	})
	port := s.ledger.portfolio
	first, err := port.Latest(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.Rest(ctx, first.SnapshotID, ""); err != nil || v.Decision.State != Withheld {
		t.Errorf("one snapshot: %+v, %v", v, err)
	}
	m.CashAmount = map[domain.Currency]decimal.Decimal{domain.KRW: *won(4_500_000)}
	port.now = func() time.Time { return noon.Add(2 * time.Hour) }
	second := must(t)(port.Capture(ctx, id))
	v, err := s.Rest(ctx, second.SnapshotID, first.SnapshotID)
	if err != nil || v.Decision.State != Allowed || !v.Split.NetPaidInKRW.Equal(*won(1_000_000)) || !v.Split.RestKRW.IsZero() {
		t.Errorf("a deposit between: %+v, %v", v, err)
	}
}

func TestReturnsPendingAndMissingBooking(t *testing.T) {
	for _, settled := range []bool{true, false} {
		s, _, id := returnsAt(t, mock.New(), func(rows []domain.Transaction) []domain.Transaction {
			return append(rows, domain.Transaction{Market: domain.MarketKR, Type: domain.TxBuy, Date: "2026-12-24", Settled: settled, Currency: domain.KRW, Net: won(800)})
		})
		v, err := s.Since(ctx, id, "")
		if err != nil {
			t.Fatal(err)
		}
		if settled {
			if v.Decision.State != Withheld || v.Return != nil {
				t.Fatal(v)
			}
		} else if v.Decision.State != Estimated || v.Pending.Count != 1 || v.Pending.NetKRW.String() != "-800" || v.GainKRW.String() != "4209440" {
			t.Fatal(v)
		}
	}
}

// move is shares of a holding of the mock account that went in or out on a day.
func move(kind domain.TransactionType, day string, qty int64) domain.Transaction {
	at, _ := time.Parse(time.RFC3339, day+"T09:00:00+09:00")
	return domain.Transaction{Type: kind, Market: domain.MarketKR, Currency: domain.KRW, Code: "005930", AssetClass: "STOCK", Quantity: won(qty), Date: day, Settled: true, At: &at}
}

// The mock holds 45 of 005930, all bought.
func TestReturnsWithMovedShares(t *testing.T) {
	m := mock.New()
	add := func(x domain.Transaction) func([]domain.Transaction) []domain.Transaction {
		return func(rows []domain.Transaction) []domain.Transaction { return append([]domain.Transaction{x}, rows...) }
	}
	s, _, id := returnsAt(t, m, add(move(domain.TxSecurityOut, "2026-12-01", 5)))
	v, err := s.Since(ctx, id, "")
	if err != nil || v.Decision.State != Allowed || v.GainKRW.String() != "4209440" || v.Return.PeriodPct.String() != "15.58" || v.Breakdown.Unmatched != 0 {
		t.Errorf("lent: %+v, %v", v, err)
	}

	s, _, id = returnsAt(t, m, add(move(domain.TxSecurityIn, "2026-12-01", 5)))
	price, err := m.CloseOn(ctx, domain.MarketKR, "005930", "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	v, err = s.Since(ctx, id, "")
	if err != nil || v.Decision.State != Estimated || !strings.Contains(v.Decision.Reason, "1건은 그날 종가") || !v.GainKRW.Equal(won(4_209_440).Sub(price.Mul(*won(5)))) || v.Return == nil {
		t.Errorf("from elsewhere: %+v, %v", v, err)
	}
	l, err := s.ledger.Read(ctx, id)
	if e := l.Entries[0]; err != nil || e.Type != domain.TxSecurityIn || e.Net != nil {
		t.Errorf("the list must stay as the provider gives it: %+v, %v", e, err)
	}
	// A past close is asked for once, however often the record is read.
	must(t)(s.ledger.portfolio.Capture(ctx, id))
	if _, err := s.Since(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if r := s.ledger.provider.(*recorded); r.reads != 2 || r.closes != 1 {
		t.Errorf("%d reads, %d closes", r.reads, r.closes)
	}

	// Lent, and as many booked after the snapshot, which does not show them yet.
	s, _, id = returnsAt(t, m, func(rows []domain.Transaction) []domain.Transaction {
		bought, at := move(domain.TxBuy, "2026-12-24", 5), time.Date(2026, 12, 24, 3, 30, 0, 0, time.UTC)
		bought.At, bought.Net = &at, won(1)
		return append([]domain.Transaction{bought, move(domain.TxSecurityOut, "2026-12-01", 5)}, rows...)
	})
	if v, err = s.Since(ctx, id, ""); err != nil || v.Decision.State != Allowed || v.GainKRW.String() != "4209440" || v.Breakdown.Unmatched != 0 {
		t.Errorf("bought after the snapshot: %+v, %v", v, err)
	}

	s, _, id = returnsAt(t, m, add(move(domain.TxSecurityIn, "2026-12-01", 5)))
	s.ledger.provider.(*recorded).noClose = true
	if v, err = s.Since(ctx, id, ""); err != nil || v.Decision.State != Withheld || !strings.Contains(v.Decision.Reason, "들어오거나 나간 주식") {
		t.Errorf("no price: %+v, %v", v, err)
	}
}

// Only the move between the two snapshots counts for the change and for the risk.
func TestMovedSharesBetweenSnapshots(t *testing.T) {
	noon := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	s, _, id := returnsAt(t, mock.New(), func(rows []domain.Transaction) []domain.Transaction {
		x, at := move(domain.TxSecurityIn, "2026-12-24", 5), noon.Add(time.Hour)
		x.At = &at
		return append([]domain.Transaction{x, move(domain.TxSecurityIn, "2026-12-01", 5)}, rows...)
	})
	port := s.ledger.portfolio
	first, err := port.Latest(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	port.now = func() time.Time { return noon.Add(24 * time.Hour) }
	second := must(t)(port.Capture(ctx, id))
	v, err := s.Rest(ctx, second.SnapshotID, first.SnapshotID)
	if err != nil || v.Decision.State != Estimated || !strings.Contains(v.Decision.Reason, "1건은 그날 종가") || !v.Split.NetPaidInKRW.IsPositive() {
		t.Errorf("change: %+v, %v", v, err)
	}
	r, err := NewRisk(s.ledger).Get(ctx, id)
	if err != nil || r.Decision.State != Estimated || !strings.Contains(r.Decision.Reason, "1건은 그날 종가") || r.Risk == nil {
		t.Errorf("risk: %+v, %v", r, err)
	}
}

// A chart's window can end after the first deposit; twice that reaches it.
func TestBenchmarkAsksForLongerBars(t *testing.T) {
	s, charts, id := returnsAt(t, mock.New(), func(rows []domain.Transaction) []domain.Transaction {
		x := rows[len(rows)-1]
		at := time.Date(2021, 6, 1, 0, 0, 0, 0, time.UTC)
		x.Net, x.At, x.Date = won(1000), &at, "2021-06-01"
		return append(rows, x)
	})
	for i, want := range []string{"needs_bars", "compared"} {
		depth := i + 1
		charts.now = func() time.Time { return s.ledger.now().Add(time.Duration(depth) * time.Minute) }
		if _, err := charts.Capture(ctx, domain.MarketKR, "069500", ChartOptions{Depth: depth}); err != nil {
			t.Fatal(err)
		}
		if v, err := s.Since(ctx, id, "069500"); err != nil || v.Benchmark.State != want {
			t.Errorf("depth %d: %+v, %v", depth, v.Benchmark, err)
		}
	}
}

// Put in, mostly taken out and put in again before a fall: one rate fits, but
// at that rate the money taken out would not have been there.
func TestUnevenReturnSaysSo(t *testing.T) {
	s, _, id := returnsAt(t, mock.New(), func([]domain.Transaction) (rows []domain.Transaction) {
		for _, x := range []struct {
			kind domain.TransactionType
			day  string
			won  int64
		}{{domain.TxDeposit, "2024-01-04", 100_000_000}, {domain.TxWithdrawal, "2023-01-04", 90_000_000}, {domain.TxDeposit, "2021-01-04", 100_000_000}} {
			at, _ := time.Parse(time.DateOnly, x.day)
			rows = append(rows, domain.Transaction{Type: x.kind, Market: domain.MarketKR, Currency: domain.KRW, Net: won(x.won), Date: x.day, Settled: true, At: &at})
		}
		return rows
	})
	v, err := s.Since(ctx, id, "")
	if err != nil || v.Return == nil || v.Decision.State != Estimated || !strings.Contains(v.Decision.Reason, "뺀 돈이 모자랐을") {
		t.Errorf("%+v, %v", v, err)
	}
}
