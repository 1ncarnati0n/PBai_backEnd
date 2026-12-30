package analytics

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestDefensiveExemptionOnlyForVerifiedBills(t *testing.T) {
	for _, tc := range []struct {
		code, factor string
		exempt       bool
	}{
		{"BIL", "1", true}, {"SGOV", "1", true}, {"IEF", "1", false}, {"TLT", "1", false}, {"BIL", "2", false}, {"BIL", "", false},
	} {
		h := domain.Holding{Market: domain.MarketUS, Code: tc.code, Currency: domain.USD, Quantity: d("1"), Evaluation: d("10")}
		if tc.factor != "" {
			h.Leverage = ptr(d(tc.factor))
		}
		snap := sample()
		snap.Holdings = []domain.Holding{h}
		a := Compute(snap, nil)
		if a.Holdings[0].Defensive != tc.exempt || a.Holdings[0].AssetClass != domain.USBondETF || !a.Holdings[0].FxExposure.USDExposed() {
			t.Errorf("classification %+v: %+v", tc, a.Holdings[0])
		}
		if GroupByUnderlying(a, nil).Groups[0].Defensive != tc.exempt {
			t.Errorf("group %+v", tc)
		}
	}
	lines := []DriftLine{{ID: "us_tbill", TargetPct: d("50"), Defensive: true}, {ID: "sp500", TargetPct: d("50")}}
	c := SplitContribution(lines, decimal.Zero, d("1000"), false, ptr(d("0")))
	if len(c.Buys) != 1 || c.Buys[0].ID != "us_tbill" {
		t.Fatal(c)
	}
	eq(t, "retained", c.HeldBackKRW, "500")
}
func TestRebalanceReconcilesAndHonorsConstraints(t *testing.T) {
	h := func(code, qty string) HoldingMetric {
		return HoldingMetric{Code: code, Market: domain.MarketKR, Quantity: d(qty), LastPrice: d("10"), EvaluationKRW: d(qty).Mul(d("10")), Leverage: ptr(d("1"))}
	}
	a := Analytics{TotalKRW: d("1000"), TotalCashKRW: ptr(d("100")), Holdings: []HoldingMetric{h("A", "80"), h("B", "10")}}
	targets := domain.Targets{Lines: []domain.TargetLine{{ID: "KR:A", Pct: d("30")}, {ID: "KR:B", Pct: d("60")}, {ID: "cash", Pct: d("10")}}}
	costs := domain.TradingCosts{FeePct: d("1"), SellTaxPct: d("2")}
	p := SimulateRebalance(a, GroupByUnderlying(a, nil), targets, costs, nil, domain.Principles{}, RebalanceInput{})
	if len(p.Trades) != 2 || p.Trades[0].Side != "sell" || p.Trades[1].Side != "buy" {
		t.Fatal(p)
	}
	eq(t, "sell", p.Trades[0].Quantity, "50")
	eq(t, "buy after costs", p.Trades[1].Quantity, "48")
	eq(t, "fees", p.FeesKRW, "9.8")
	eq(t, "tax", p.TaxKRW, "10")
	eq(t, "cash", p.CashAfterKRW, "100.2")
	eq(t, "assets", p.TotalAfterKRW, "980.2")
	eq(t, "original", *a.TotalCashKRW, "100")
	rules := domain.Principles{MonthlyEssentialKRW: ptr(d("0")), NearTermGoalsKRW: ptr(d("500"))}
	cap := ComputeRiskCap(rules, a.TotalKRW, d("900"))
	p = SimulateRebalance(a, GroupByUnderlying(a, nil), targets, costs, &cap, rules, RebalanceInput{})
	if p.CapAfter.Over || len(p.Trades) != 2 || p.CashAfterKRW.LessThan(d("500")) {
		t.Fatal(p)
	}
	eq(t, "unchanged cap", cap.RiskyKRW, "900")
	p = SimulateRebalance(a, GroupByUnderlying(a, nil), targets, costs, &cap, rules, RebalanceInput{Deposit: d("600"), OnlyDeposit: true})
	if len(p.Trades) != 1 || p.Trades[0].Side != "buy" || p.CapAfter.Over {
		t.Fatal(p)
	}
	eq(t, "added cash", p.CashBeforeKRW, "700")
	eq(t, "cap after deposit and fees", p.CapAfter.AssetsKRW, "1598.1")
	eq(t, "original cash", *a.TotalCashKRW, "100")
	for _, factor := range []*decimal.Decimal{nil, ptr(d("-1")), ptr(d("2"))} {
		a.Holdings[1].Leverage = factor
		p = SimulateRebalance(a, GroupByUnderlying(a, nil), targets, costs, nil, domain.Principles{}, RebalanceInput{})
		if len(p.Trades) != 1 || p.Lines[1].Note == "" {
			t.Fatal(p)
		}
	}
}
func TestAttributionMatchesSettlementAndSeparatesPending(t *testing.T) {
	at := day0.Add(time.Hour)
	row := func(kind domain.TransactionType, net, rate string) domain.Transaction {
		return domain.Transaction{Type: kind, Market: domain.MarketUS, Currency: domain.USD, Net: ptr(d(net)), Rate: ptr(d(rate)), At: &at, Settled: true}
	}
	buy := row(domain.TxBuy, "101", "1300")
	buy.Code, buy.Quantity, buy.Commission = "ABC", ptr(d("2")), d("1")
	div := row(domain.TxDividend, "9", "1350")
	div.Tax = d("1")
	pending := row(domain.TxSell, "30", "0")
	pending.Settled, pending.At, pending.Rate = false, nil, nil
	rows := []domain.Transaction{row(domain.TxDeposit, "200", "1300"), buy, div, pending}
	// Cash 108 USD, two shares worth 120 USD; total 319200, paid 260000.
	split, n, u := SplitRest(rows, day0, at, d("319200"))
	if n+u != 0 {
		t.Fatal(n, u)
	}
	marks := []HoldingChange{{Market: domain.MarketUS, Code: "ABC", ToQuantity: d("2"), TradeKRW: d("168000")}}
	split.Attribute(rows, day0, at, d("1400"), marks)
	eq(t, "net dividend", split.DividendsKRW, "12150")
	eq(t, "trade costs only", split.CostsKRW, "1300")
	eq(t, "price", split.TradePriceKRW, "28000")
	eq(t, "security FX", split.TradeFxKRW, "10000")
	eq(t, "cash FX", split.CashFxKRW, "10350")
	eq(t, "unexplained", split.RestKRW, "0")
	eq(t, "unsettled", Pending(rows).NetUSD, "30")
	marks[0].ToQuantity = d("3")
	bad, _, _ := SplitRest(rows, day0, at, d("319200"))
	bad.Attribute(rows, day0, at, d("1400"), marks)
	if bad.Unmatched != 1 || !bad.TradePriceKRW.IsZero() || bad.RestKRW.IsZero() {
		t.Fatal(bad)
	}
}

func TestSaleAndReversal(t *testing.T) {
	at := day0.Add(time.Hour)
	sell := domain.Transaction{Type: domain.TxSell, Market: domain.MarketUS, Code: "ABC", Currency: domain.USD, Quantity: ptr(d("1")), Commission: d("2"), Rate: ptr(d("1350")), Net: ptr(d("118")), At: &at, Settled: true}
	// One share at $100 at the start, sold for $120 less $2. Closing FX 1400.
	marks := []HoldingChange{{Market: domain.MarketUS, Code: "ABC", FromQuantity: d("1"), TradeKRW: d("-140000")}}
	rows := []domain.Transaction{sell}
	s, _, _ := SplitRest(rows, day0, at, d("25200"))
	s.Attribute(rows, day0, at, d("1400"), marks)
	eq(t, "sale price", s.TradePriceKRW, "28000")
	eq(t, "sale currency", s.TradeFxKRW, "-6000")
	eq(t, "cash currency", s.CashFxKRW, "5900")
	eq(t, "fee", s.CostsKRW, "2700")
	eq(t, "remaining", s.RestKRW, "0")
	sell.Cancelled = true
	rows = append(rows, sell)
	s, _, _ = SplitRest(rows, day0, at, decimal.Zero)
	s.Attribute(rows, day0, at, d("1400"), nil)
	if s.Unmatched != 0 || !s.RestKRW.IsZero() || !s.TradePriceKRW.IsZero() || !s.CostsKRW.IsZero() {
		t.Fatal(s)
	}
}
