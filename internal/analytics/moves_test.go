package analytics

import (
	"slices"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

// moveRow is one settled row; code is a code, or an ISIN when it is that long.
func moveRow(kind domain.TransactionType, date, code, qty, net, rate string) domain.Transaction {
	at, err := time.Parse(time.RFC3339, date+"T09:00:00+09:00")
	if err != nil {
		panic(err)
	}
	t := domain.Transaction{Type: kind, Market: domain.MarketKR, Currency: domain.KRW, Date: date, Settled: true, At: &at}
	if code != "" {
		t.AssetClass = "STOCK"
	}
	if t.Code = code; len(code) == 12 {
		t.Code, t.ISIN = "", code
	}
	if qty != "" {
		t.Quantity = ptr(d(qty))
	}
	if net != "" {
		t.Net = ptr(d(net))
	}
	if rate != "" {
		t.Market, t.Currency = domain.MarketUS, domain.USD
		if rate != "?" {
			t.Rate = ptr(d(rate))
		}
	}
	return t
}

func held(m domain.Market, code, qty, won string) HoldingMetric {
	return HoldingMetric{Market: m, Code: code, Quantity: d(qty), EvaluationKRW: d(won)}
}

// everyMove is one account with every kind of move.
func everyMove() (booked, valued []domain.Transaction, account Analytics, end time.Time) {
	const in, out, buy, sell = domain.TxSecurityIn, domain.TxSecurityOut, domain.TxBuy, domain.TxSell
	rows := []domain.Transaction{
		moveRow(domain.TxDeposit, "2025-01-02", "", "", "10000000", ""),
		moveRow(domain.TxExchangeOut, "2025-01-03", "", "", "2000000", ""),
		moveRow(domain.TxExchangeIn, "2025-01-03", "", "", "2000", "1000"),
		moveRow(buy, "2025-01-06", "SPLT", "10", "1001", "1000"), // 1 of it is commission
		moveRow(buy, "2025-01-10", "KR7000000001", "10", "100000", ""),
		moveRow(out, "2025-02-03", "SPLT", "10", "", "?"), // a split, and cash for the fraction
		moveRow(in, "2025-02-03", "SPLT", "30", "", "?"),
		moveRow(domain.TxDeposit, "2025-02-05", "SPLT", "", "3", "1000"),
		moveRow(buy, "2025-03-03", "000001", "100", "1000100", ""), // 100 of it is commission
		moveRow(out, "2025-03-10", "000001", "100", "", ""),        // lent and given back
		moveRow(in, "2025-03-20", "000001", "100", "", ""),
		moveRow(in, "2025-04-01", "KRA000000001", "20", "", ""), // rights, the cash for them, the new shares
		moveRow(domain.TxWithdrawal, "2025-04-20", "000001", "", "180000", ""),
		moveRow(out, "2025-04-21", "KRA000000001", "20", "", ""),
		moveRow(in, "2025-05-10", "000001", "20", "", ""),
		moveRow(sell, "2025-05-30", "KR7000000001", "10", "150000", ""), // no code any more
		moveRow(out, "2025-06-02", "000001", "50", "", ""),              // lent, a part of it back, 30 still out
		moveRow(in, "2025-06-10", "000001", "20", "", ""),
		moveRow(in, "2025-07-01", "GIFT", "2", "", "?"), // from elsewhere
		moveRow(domain.TxDividend, "2025-07-03", "SPLT", "", "8.5", "1100"),
		moveRow(out, "2025-08-01", "SPLT", "5", "", "?"), // to elsewhere
		moveRow(domain.TxWithdrawal, "2025-09-01", "000001", "", "7700", ""),
	}
	rows[3].Commission, rows[6].Commission, rows[8].Commission = d("1"), d("0.5"), d("100")
	rows[19].Tax, rows[21].Tax = d("1.5"), d("7700")
	slices.Reverse(rows)
	// Cash 6,862,200 won and 1,010.5 dollars at 1,200 a dollar.
	account = Analytics{TotalKRW: d("10738800"), Holdings: []HoldingMetric{held(domain.MarketUS, "SPLT", "25", "1200000"), held(domain.MarketKR, "000001", "120", "1320000"), held(domain.MarketUS, "GIFT", "2", "144000")}}
	closes := map[string]string{"0000012025-05-10": "10000", "GIFT2025-07-01": "50", "SPLT2025-08-01": "30"}
	end = time.Date(2025, 12, 24, 0, 0, 0, 0, time.UTC)
	booked, valued = BookMoves(rows, account.Holdings, end, func(t domain.Transaction) *decimal.Decimal {
		v, ok := closes[t.Code+t.Date]
		if !ok {
			return nil
		}
		return ptr(d(v))
	})
	return booked, valued, account, end
}

// What the record and the closes say must explain the whole of today's total, to the won.
func TestMovesAddUp(t *testing.T) {
	booked, valued, account, end := everyMove()
	l := ComputeLedger(booked, end)
	eq(t, "paid in", l.Total.PaidInKRW, "10110000") // the gift: 2 at 50 dollars of 1,100
	eq(t, "withdrawn", l.Total.WithdrawnKRW, "165000")
	eq(t, "costs", l.Total.CostsKRW, "10450") // 1000 + 100 + 1650 + 7700: neither the new shares nor the fee on the split
	if l.UnpricedMoves+l.Unconverted != 0 || len(valued) != 2 || len(Flows(booked, end, time.UTC)) != 3 {
		t.Errorf("gaps: %+v, valued %v", l, valued)
	}
	s, unconverted, unknown := SplitRest(booked, time.Time{}, end, account.TotalKRW)
	s.Attribute(booked, time.Time{}, end, d("1200"), OpeningMarks(account))
	if unconverted+unknown+s.Unmatched != 0 || !s.RestKRW.IsZero() {
		t.Errorf("unexplained: %+v, %d, %d", s, unconverted, unknown)
	}
}

func TestMovesThatStayUnknown(t *testing.T) {
	const in, out, buy = domain.TxSecurityIn, domain.TxSecurityOut, domain.TxBuy
	kr := func(kind domain.TransactionType, date, qty string) domain.Transaction {
		net := ""
		if kind == buy {
			net = "1"
		}
		return moveRow(kind, date, "000001", qty, net, "")
	}
	first := kr(buy, "2025-01-02", "70")
	gift := moveRow(in, "2025-03-03", "GIFT", "1", "", "?")
	gift.Commission = d("0.5")
	late := func(kind domain.TransactionType, qty string) domain.Transaction { // not settled yet
		x := kr(kind, "2025-12-24", qty)
		x.Settled, x.At, x.Net = false, nil, ptr(d("1"))
		return x
	}
	settled := kr(buy, "2025-12-26", "30") // booked after the holdings were read
	pay := moveRow(domain.TxWithdrawal, "2025-03-01", "000001", "", "90", "")
	for name, c := range map[string]struct {
		rows            []domain.Transaction // oldest first
		held            string
		unknown, valued int
		net             string
	}{
		"lent now":                       {[]domain.Transaction{first, kr(out, "2025-02-03", "30")}, "70", 0, 0, "0"},
		"a part back as more is lent":    {[]domain.Transaction{first, kr(out, "2025-02-03", "30"), kr(out, "2025-03-03", "10"), kr(in, "2025-03-03", "20")}, "70", 0, 0, "0"},
		"back as all the rest is lent":   {[]domain.Transaction{first, kr(out, "2025-02-03", "30"), kr(out, "2025-03-03", "40"), kr(in, "2025-03-03", "30")}, "70", 0, 0, "0"},
		"sent away":                      {[]domain.Transaction{first, kr(out, "2025-02-03", "30")}, "40", 0, 1, "-300"},
		"lent, as many bought later":     {[]domain.Transaction{first, kr(out, "2025-02-03", "30"), late(buy, "30")}, "70", 0, 0, "0"},
		"lent, a trade shows, one not":   {[]domain.Transaction{first, kr(out, "2025-02-03", "30"), late(domain.TxSell, "20"), late(buy, "5")}, "50", 0, 0, "0"},
		"lent, bought later and settled": {[]domain.Transaction{first, kr(out, "2025-02-03", "30"), settled}, "70", 0, 0, "0"},
		"sent away, sold later":          {[]domain.Transaction{first, kr(out, "2025-02-03", "30"), late(domain.TxSell, "7")}, "40", 0, 1, "-300"},
		"neither, by what is held":       {[]domain.Transaction{first, kr(out, "2025-02-03", "30")}, "55", 1, 0, "0"},
		"given back, then a merger":      {[]domain.Transaction{first, kr(out, "2025-02-03", "1"), kr(in, "2025-03-03", "1"), kr(out, "2025-03-03", "70"), kr(in, "2025-03-03", "7")}, "7", 0, 0, "0"},
		"a split listed the wrong way":   {[]domain.Transaction{first, kr(in, "2025-03-03", "210"), kr(out, "2025-03-03", "70")}, "210", 0, 0, "0"},
		"a split over two days":          {[]domain.Transaction{first, kr(out, "2025-03-03", "70"), kr(in, "2025-03-04", "210")}, "210", 1, 0, "0"},
		"a merger over two days":         {[]domain.Transaction{first, kr(out, "2025-03-03", "70"), kr(in, "2025-03-04", "7")}, "7", 1, 0, "0"},
		"a fee is not a payment":         {[]domain.Transaction{first, moveRow(domain.TxWithdrawal, "2025-03-01", "000001", "", "49", ""), kr(in, "2025-03-03", "10")}, "80", 0, 1, "100"},
		"a gift after the new shares":    {[]domain.Transaction{first, pay, kr(in, "2025-03-20", "10"), kr(in, "2025-03-25", "8")}, "88", 0, 1, "80"},
		"a gift before the new shares":   {[]domain.Transaction{first, pay, kr(in, "2025-03-10", "2"), kr(in, "2025-03-20", "10")}, "82", 0, 1, "20"},
		"no price":                       {[]domain.Transaction{first, kr(in, "2025-12-30", "10")}, "80", 1, 0, "0"},
		"dollars, but no rate near by":   {[]domain.Transaction{moveRow(domain.TxDividend, "2025-01-02", "GIFT", "", "1", "1000"), gift}, "0", 1, 0, "0"},
		"rights that are still not used": {[]domain.Transaction{first, moveRow(in, "2025-03-03", "KRA000000001", "5", "", "")}, "70", 1, 0, "0"},
	} {
		slices.Reverse(c.rows)
		booked, valued := BookMoves(c.rows, []HoldingMetric{held(domain.MarketKR, "000001", c.held, "0")}, time.Date(2025, 12, 25, 0, 0, 0, 0, time.UTC), func(t domain.Transaction) *decimal.Decimal {
			if t.Code == "" || t.Date > "2025-12-01" {
				return nil
			}
			return ptr(d("10"))
		})
		l := ComputeLedger(booked, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		if l.UnpricedMoves != c.unknown || len(valued) != c.valued || l.Total.NetPaidInKRW.String() != c.net || l.Unconverted != 0 {
			t.Errorf("%s: %d unknown, %d valued, %s put in, %d without a rate", name, l.UnpricedMoves, len(valued), l.Total.NetPaidInKRW, l.Unconverted)
		}
	}
}

// Between two snapshots a split shows as restated: its price move is counted
// there, so only the cash for the fraction is left to explain.
func TestSplitBetweenSnapshots(t *testing.T) {
	rows := []domain.Transaction{
		moveRow(domain.TxDeposit, "2025-03-05", "000001", "", "500", ""),
		moveRow(domain.TxSecurityIn, "2025-03-03", "000001", "30", "", ""),
		moveRow(domain.TxSecurityOut, "2025-03-03", "000001", "10", "", ""),
		moveRow(domain.TxBuy, "2025-01-02", "000001", "10", "1000", ""),
	}
	from, to := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 4, 1, 0, 0, 0, 0, time.UTC)
	booked, _ := BookMoves(rows, []HoldingMetric{held(domain.MarketKR, "000001", "30", "0")}, to, func(domain.Transaction) *decimal.Decimal { return nil })
	s, _, unknown := SplitRest(booked, from, to, d("500"))
	s.Attribute(booked, from, to, d("1200"), []HoldingChange{{Market: domain.MarketKR, Code: "000001", Status: "restated", FromQuantity: d("10"), ToQuantity: d("30")}})
	if unknown+s.Unmatched != 0 || !s.RestKRW.IsZero() || s.TradePriceKRW.String() != "500" {
		t.Errorf("%+v, %d unknown", s, unknown)
	}
}
