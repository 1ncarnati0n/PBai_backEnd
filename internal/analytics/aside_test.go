package analytics

import (
	"slices"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

// Whatever is left out, the rest of the record explains the rest of the total, to the won.
func TestAsideAddsUp(t *testing.T) {
	booked, _, account, end := everyMove()
	for _, codes := range [][]string{{"SPLT"}, {"000001"}, {"GIFT"}, {"SPLT", "GIFT"}, {"SPLT", "000001", "GIFT"}} {
		kept, out, total := Analytics{}, Aside{At: end, FxUSDKRW: d("1200")}, account.TotalKRW
		for _, h := range account.Holdings {
			if slices.Contains(codes, h.Code) {
				out.Holdings, total = append(out.Holdings, h), total.Sub(h.EvaluationKRW)
			} else {
				kept.Holdings = append(kept.Holdings, h)
			}
		}
		rows := SetAside(booked, out)
		s, unconverted, unknown := SplitRest(rows, time.Time{}, end, total)
		s.Attribute(rows, time.Time{}, end, d("1200"), OpeningMarks(kept))
		if unconverted+unknown+s.Unmatched != 0 || !s.RestKRW.IsZero() {
			t.Errorf("%v: %+v, %d, %d", codes, s, unconverted, unknown)
		}
		if slices.Contains(codes, "SPLT") && !s.DividendsKRW.IsZero() {
			t.Errorf("%v: its dividend is still counted: %s", codes, s.DividendsKRW)
		}
		// Every cost in this record was paid on one of the three.
		if l := ComputeLedger(rows, end); len(codes) == len(account.Holdings) && !l.Total.CostsKRW.IsZero() {
			t.Errorf("costs of nothing: %s", l.Total.CostsKRW)
		}
	}
	if rows := SetAside(booked); len(rows) != len(booked) {
		t.Error("nothing is left out, yet the record changed")
	}
}

// The account's cash moves on the day of a trade, two days before the record
// has it. Without the snapshots that would look like a fall.
func TestAsideTradeCountsWhenItShows(t *testing.T) {
	const buy, sell = domain.TxBuy, domain.TxSell
	seen := func(qty ...string) (out []Aside) {
		for i, q := range qty {
			out = append(out, Aside{At: day0.AddDate(0, 0, i), FxUSDKRW: d("1200"), Holdings: []HoldingMetric{held(domain.MarketKR, "000001", q, "0")}})
		}
		return out
	}
	open := func(kind domain.TransactionType, qty, net string) domain.Transaction { // not settled yet
		x := moveRow(kind, "2025-01-09", "000001", qty, net, "")
		x.Settled, x.At = false, nil
		return x
	}
	first := moveRow(buy, "2024-12-02", "000001", "10", "1000", "")
	for name, c := range map[string]struct {
		rows    []domain.Transaction // oldest first
		qty     []string             // of the share left out, a day apart from 2025-01-01
		kept    []string             // the total without it
		max     string
		pending int
	}{
		"bought, settled later": {[]domain.Transaction{first, moveRow(buy, "2025-01-04", "000001", "5", "500", "")},
			[]string{"10", "15", "15", "15", "15"}, []string{"5000", "4500", "4500", "4500", "4500"}, "0", 0},
		"sold, not settled yet": {[]domain.Transaction{first, open(sell, "10", "1200")},
			[]string{"10", "10", "0"}, []string{"5000", "5000", "6200"}, "0", 0},
		"two trades, one of them later": {[]domain.Transaction{first, moveRow(buy, "2025-01-04", "000001", "5", "500", ""), open(buy, "2", "200")},
			[]string{"10", "15", "15", "15", "17"}, []string{"5000", "4500", "4500", "4500", "4300"}, "0", 0},
		"a fall of the rest is still one": {[]domain.Transaction{first, moveRow(buy, "2025-01-04", "000001", "5", "500", "")},
			[]string{"10", "15", "15", "15"}, []string{"5000", "4500", "4050", "4500"}, "-10", 0},
		"traded after the last snapshot": {[]domain.Transaction{first, open(buy, "5", "500")},
			[]string{"10", "10"}, []string{"5000", "5000"}, "0", 1},
		"a quantity the record cannot explain": {[]domain.Transaction{first, moveRow(buy, "2025-01-03", "000001", "5", "500", "")},
			[]string{"10", "14", "14"}, []string{"5000", "4500", "4500"}, "-10", 0}, // counts when booked, as before
	} {
		slices.Reverse(c.rows)
		snaps := seen(c.qty...)
		rows := SetAside(c.rows, snaps...)
		r, ok := ComputeRisk(valued(c.kept...), Flows(rows, snaps[len(snaps)-1].At, time.UTC))
		if !ok || r.MaxDrawdownPct.String() != c.max || Pending(rows).Count != c.pending {
			t.Errorf("%s: %+v, %v, %d pending", name, r, ok, Pending(rows).Count)
		}
	}
}

// Shares that came from elsewhere never touched the account's cash, whether or not they have a price.
func TestAsideFromElsewhereIsNoFlow(t *testing.T) {
	gift := moveRow(domain.TxSecurityIn, "2025-07-01", "GIFT", "2", "", "?")
	if left := SetAside([]domain.Transaction{gift}, Aside{Holdings: []HoldingMetric{held(domain.MarketUS, "GIFT", "2", "0")}}); len(left) != 0 {
		t.Errorf("a move without a price stays: %+v", left)
	}
	booked, _, _, end := everyMove()
	flows := Flows(booked, end, time.UTC)
	rows := SetAside(booked, Aside{At: end, FxUSDKRW: d("1200"), Holdings: []HoldingMetric{held(domain.MarketUS, "GIFT", "2", "144000")}})
	if n := len(Flows(rows, end, time.UTC)); n != len(flows)-1 {
		t.Errorf("%d flows, %d with the gift", n, len(flows))
	}
}

// A dollar trade that has not settled has no rate of its own yet.
func TestAsideUsesTheSnapshotsRate(t *testing.T) {
	x := moveRow(domain.TxBuy, "2025-01-03", "SPLT", "1", "100", "?")
	x.Settled, x.At = false, nil
	rows := SetAside([]domain.Transaction{x}, Aside{At: day0, FxUSDKRW: d("1300"), Holdings: []HoldingMetric{held(domain.MarketUS, "SPLT", "1", "130000")}})
	if f := Flows(rows, day0, time.UTC); len(f) != 1 || !f[0].KRW.Equal(decimal.NewFromInt(-130000)) {
		t.Errorf("%+v", f)
	}
}
