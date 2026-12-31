package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata/mock"
	"github.com/1ncarnati0n/PBai_backEnd/internal/storage/sqlite"
)

// trading is the mock account after trades in one share at its last price, paid in won.
type trading struct {
	marketdata.AccountReader
	code string
	qty  int64 // bought, or sold when negative
}

func (p *trading) Read(ctx context.Context, ref string) (domain.Snapshot, error) {
	s, err := p.AccountReader.Read(ctx, ref)
	var left []domain.Holding
	paid := decimal.Zero
	for _, h := range s.Holdings {
		if h.Code == p.code {
			paid = h.LastPrice.Mul(*won(p.qty))
			h.Quantity, h.Evaluation, h.Purchase = h.Quantity.Add(*won(p.qty)), h.Evaluation.Add(paid), h.Purchase.Add(paid)
		}
		if h.Quantity.IsPositive() {
			left = append(left, h)
		}
	}
	s.Holdings = left
	for i, x := range s.Items {
		if x.Kind == domain.ItemCashKRW {
			v := x.Value.Sub(paid)
			s.Items[i].Value = &v
		}
	}
	return s, err
}

func TestHiddenHoldingsLeaveEveryFigure(t *testing.T) {
	s, _, id := returnsAt(t, mock.New(), nil)
	port := s.ledger.portfolio
	before := must(t)(port.Latest(ctx, id))
	if before.Hidden.Holdings == nil || !before.Hidden.WholeKRW.Equal(before.TotalKRW) {
		t.Errorf("nothing hidden: %+v", before.Hidden)
	}
	hide := map[string]domain.Market{"005930": domain.MarketKR, "nvda": domain.MarketUS, "VOO": domain.MarketUS}
	for code, m := range hide {
		if err := port.Hide(ctx, id, m, code); err != nil {
			t.Fatal(err)
		}
	}

	v := must(t)(port.Latest(ctx, id))
	// 3,307,500 won, and 2,511 + 5,425 dollars at 1,400.
	if v.TotalKRW.String() != "24465200" || v.Hidden.TotalKRW.String() != "14417900" || !v.Hidden.WholeKRW.Equal(before.TotalKRW) ||
		len(v.Holdings) != 5 || len(v.Hidden.Holdings) != 3 || !v.TotalCashKRW.Equal(*before.TotalCashKRW) {
		t.Fatalf("%+v", v)
	}
	sum := *v.TotalCashPct
	for _, h := range v.Holdings {
		sum = sum.Add(h.PortfolioWeightPct)
	}
	if sum.Sub(*won(100)).Abs().GreaterThan(decimal.RequireFromString("0.05")) {
		t.Errorf("weights add up to %s", sum)
	}
	for _, g := range v.Underlyings.Groups {
		if g.ID == "US:NVDA" {
			t.Error("a hidden share still counts as concentration")
		}
	}
	if h := mustHistory(t, port, id); !h.Points[0].TotalKRW.Equal(v.TotalKRW) {
		t.Errorf("history: %+v", h.Points[0])
	}

	// They earned 289,341 + 640,885.76 + 1,140,837.50 of the 4,209,440, dividends and costs included.
	r, err := s.Since(ctx, id, "")
	if err != nil || r.Decision.State != Allowed || r.GainKRW.String() != "2138375.74" || r.Breakdown.Unmatched != 0 || !r.Breakdown.RestKRW.IsZero() || !r.Breakdown.DividendsKRW.IsZero() {
		t.Errorf("returns: %+v, %+v, %v", r, r.Breakdown, err)
	}
	l, err := s.ledger.Read(ctx, id)
	if err != nil || l.Gain.GainKRW.String() != "4209440" || len(l.Notices) != 1 || !strings.Contains(l.Notices[0], "숨긴 종목 3개") {
		t.Errorf("the record must stay whole: %+v, %q, %v", l.Gain, l.Notices, err)
	}

	for code, m := range hide {
		if err := port.Unhide(ctx, id, m, code); err != nil {
			t.Fatal(err)
		}
	}
	if after := must(t)(port.Latest(ctx, id)); mustJSON(t, after) != mustJSON(t, before) {
		t.Error("counting them again must bring back every figure")
	}
}

// Bought on the day of the second record and not settled: the cash is gone, and nothing was lost.
func TestTradingAHiddenShareIsNoFall(t *testing.T) {
	const qty, cost = 10, 735_000
	s, _, id := returnsAt(t, mock.New(), func(rows []domain.Transaction) []domain.Transaction {
		x := move(domain.TxBuy, "2026-12-28", qty)
		x.Settled, x.At, x.Net = false, nil, won(cost)
		return append([]domain.Transaction{x}, rows...)
	})
	port := s.ledger.portfolio
	first := must(t)(port.Latest(ctx, id))
	next := func() time.Time { return time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC) }
	port.now, s.ledger.now = next, next
	port.provider = &trading{port.provider, "005930", qty}
	second := must(t)(port.Capture(ctx, id))
	if err := port.Hide(ctx, id, domain.MarketKR, "005930"); err != nil {
		t.Fatal(err)
	}

	k, err := NewRisk(s.ledger).Get(ctx, id)
	if err != nil || k.Risk == nil || !k.Risk.MaxDrawdownPct.IsZero() {
		t.Errorf("risk: %+v, %+v, %v", k, k.Risk, err)
	}
	c, err := s.Rest(ctx, second.SnapshotID, first.SnapshotID)
	if err != nil || c.Decision.State != Allowed || !c.Split.NetPaidInKRW.Equal(*won(-cost)) || !c.Split.RestKRW.IsZero() {
		t.Errorf("change: %+v, %+v, %v", c, c.Split, err)
	}
	v, err := s.Since(ctx, id, "")
	if err != nil || v.Decision.State != Allowed || v.Pending.Count != 0 || v.GainKRW.String() != "3920099" { // 4,209,440 less the 289,341 of the share
		t.Errorf("returns: %+v, %v", v, err)
	}
	if l, err := s.ledger.Read(ctx, id); err != nil || l.Gain.Decision.State != Estimated {
		t.Errorf("the whole account still has an open trade: %+v, %v", l.Gain, err)
	}
}

func TestAHiddenShareThatWasSoldCanComeBack(t *testing.T) {
	s, _, id := newService(t, mock.New())
	must(t)(s.Capture(ctx, id))
	if err := s.Hide(ctx, id, domain.MarketUS, "NVDA"); err != nil {
		t.Fatal(err)
	}
	s.provider = &trading{s.provider, "NVDA", -18}
	v := must(t)(s.Capture(ctx, id))
	if h := v.Hidden.Holdings; len(h) != 1 || h[0].Name != "NVIDIA Corporation" || !h[0].Quantity.IsZero() || h[0].AssetClass != domain.USEquity || !v.Hidden.TotalKRW.IsZero() {
		t.Fatalf("%+v", h)
	}
	if err := s.Unhide(ctx, id, domain.MarketUS, "nvda"); err != nil {
		t.Fatal(err)
	}
	for want, err := range map[string]error{
		"sold":            s.Hide(ctx, id, domain.MarketUS, "NVDA"),
		"never held":      s.Hide(ctx, id, domain.MarketUS, "TSLA"),
		"not hidden":      s.Unhide(ctx, id, domain.MarketUS, "NVDA"),
		"unknown account": s.Hide(ctx, "nobody", domain.MarketKR, "005930"),
	} {
		kind := ErrInvalid
		if strings.HasPrefix(want, "not") || strings.HasPrefix(want, "unknown") {
			kind = ErrNotFound
		}
		if !errors.Is(err, kind) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// A hidden share on the watchlist is held: proposing to buy it would be wrong.
// The cap is worked out without it, and says so for as long as it is held.
func TestTheCapSaysAHoldingIsHidden(t *testing.T) {
	s, p := newPrinciples(t, mock.New()), answered()
	accounts, err := s.portfolio.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.Assess(ctx, p)
	if err := s.portfolio.Hide(ctx, accounts[0].ID, domain.MarketKR, "005930"); err != nil {
		t.Fatal(err)
	}
	after, err := s.Assess(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if after.Decision.State != Estimated || !strings.Contains(after.Decision.Reason, "숨긴 종목") {
		t.Errorf("%+v", after.Decision)
	}
	for name, d := range map[string]decimal.Decimal{
		"assets": before.RiskCap.AssetsKRW.Sub(after.RiskCap.AssetsKRW), "risky": before.RiskCap.RiskyKRW.Sub(after.RiskCap.RiskyKRW),
	} {
		if !d.Equal(*won(3_307_500)) {
			t.Errorf("%s fell by %s", name, d)
		}
	}
}

func TestAHiddenShareIsNoCandidate(t *testing.T) {
	s, id := newTargets(t, mock.New())
	must(t)(s.portfolio.Capture(ctx, id))
	for _, w := range []domain.WatchItem{{Market: domain.MarketKR, Code: "005930", Name: "삼성전자"}, {Market: domain.MarketUS, Code: "TSLA", Name: "Tesla"}} {
		if err := s.store.(*sqlite.Store).AddWatch(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.portfolio.Hide(ctx, id, domain.MarketKR, "005930"); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get(ctx, id)
	if err != nil || len(v.Candidates) != 1 || v.Candidates[0].Code != "TSLA" {
		t.Errorf("%+v, %v", v.Candidates, err)
	}
}

// Shares of a hidden holding that were lent or came from elsewhere change
// nothing for the rest, and the whole record still explains them.
func TestMovedSharesOfAHiddenHolding(t *testing.T) {
	for _, kind := range []domain.TransactionType{domain.TxSecurityOut, domain.TxSecurityIn} {
		s, _, id := returnsAt(t, mock.New(), func(rows []domain.Transaction) []domain.Transaction {
			return append([]domain.Transaction{move(kind, "2026-12-01", 5)}, rows...)
		})
		port := s.ledger.portfolio
		whole, err := s.ledger.Read(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := port.Hide(ctx, id, domain.MarketKR, "005930"); err != nil {
			t.Fatal(err)
		}
		must(t)(port.Capture(ctx, id)) // the record is read again
		if v, err := s.Since(ctx, id, ""); err != nil || v.Decision.State != Allowed || v.GainKRW.String() != "3920099" || v.Breakdown.Unmatched != 0 {
			t.Errorf("%s: %+v, %v", kind, v, err)
		}
		if l, err := s.ledger.Read(ctx, id); err != nil || l.Gain.Decision != whole.Gain.Decision || !l.Gain.GainKRW.Equal(*whole.Gain.GainKRW) {
			t.Errorf("%s: the whole record: %+v, want %+v, %v", kind, l.Gain, whole.Gain, err)
		}
	}
}
