package analytics

import (
	"cmp"
	"slices"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/classify"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

const (
	paidWithin = 90 // days from paying for new shares to their arrival, at most
	rateWithin = 31 // days to a dollar rate that still says what a dollar was worth
)

// securityKey is the code, or the ISIN of a share the provider has no code for.
func securityKey(t domain.Transaction) classify.Key {
	return classify.KeyOf(t.Market, cmp.Or(t.Code, t.ISIN))
}

// BookMoves writes shares moved in or out as trades and cash, which every sum
// understands. The provider gives a day and a quantity but no reason, so the
// rows around a move and what is held now decide:
//
//   - all out and another quantity in that day: a split or merger, no money moved
//   - out, then in again or still held: lent; they never left, so the rows go
//   - in, after the account paid for the same share: bought in a rights offering
//   - rights, which have no code, in and out again: they came with shares held
//     and were used, no money moved
//   - anything else came from or went elsewhere: money put in or taken out, at
//     that day's close
//
// A move that fits none, or has no price, stays as it is and counts as unknown.
// asOf is the time of the holdings, which can be older than the last rows.
// valued has the booking time of each move that rests on a close.
func BookMoves(rows []domain.Transaction, holdings []HoldingMetric, asOf time.Time, closeOn func(domain.Transaction) *decimal.Decimal) (booked []domain.Transaction, valued []time.Time) {
	type lot struct {
		row int
		qty decimal.Decimal
	}
	have := map[classify.Key]decimal.Decimal{}   // by the record, up to the row
	late := map[classify.Key][]decimal.Decimal{} // trades the holdings may not show yet
	open := map[classify.Key][]lot{}             // moved one way and not back yet
	spent := map[classify.Key]string{}           // payments up to this day are for shares that came in
	instead := map[int][]domain.Transaction{}    // what replaces a row; none when it goes

	// as is a move written as another kind of row. Its fee is left out: the
	// account's cash only adds up without it.
	as := func(i int, kind domain.TransactionType, qty, net decimal.Decimal) domain.Transaction {
		t := rows[i]
		t.Rate, _ = nearestRate(rows, t)
		t.Type, t.Quantity, t.Net, t.Commission, t.Tax = kind, &qty, &net, decimal.Zero, decimal.Zero
		if kind == domain.TxDeposit || kind == domain.TxWithdrawal {
			t.Code, t.ISIN, t.AssetClass, t.Quantity = "", "", "", nil
		}
		return t
	}
	free := func(i int, kind domain.TransactionType, qty decimal.Decimal) {
		instead[i] = []domain.Transaction{as(i, kind, qty, decimal.Zero)}
	}
	elsewhere := func(i int) {
		price := closeOn(rows[i])
		if _, days := nearestRate(rows, rows[i]); price == nil || rows[i].At == nil || days > rateWithin {
			return
		}
		trade, cash := domain.TxBuy, domain.TxDeposit
		if rows[i].Type == domain.TxSecurityOut {
			trade, cash = domain.TxSell, domain.TxWithdrawal
		}
		qty := *rows[i].Quantity
		worth := price.Mul(qty)
		instead[i] = []domain.Transaction{as(i, trade, qty, worth), as(i, cash, qty, worth)}
		valued = append(valued, *rows[i].At)
	}
	// The price of new shares is near what they trade for: less than half is a
	// fee, more than twice is for more shares than these.
	bought := func(t domain.Transaction) bool {
		paid := paidFor(rows, t, spent[securityKey(t)])
		if !paid.IsPositive() {
			return false
		}
		price, two := closeOn(t), decimal.NewFromInt(2)
		if price == nil {
			return false
		}
		worth := price.Mul(*t.Quantity)
		return paid.Mul(two).GreaterThanOrEqual(worth) && paid.LessThanOrEqual(worth.Mul(two))
	}

	for _, i := range oldestFirst(rows) {
		t := rows[i]
		if t.AssetClass != "STOCK" || t.Quantity == nil {
			continue
		}
		k, q := securityKey(t), signed(t, *t.Quantity)
		before, lots := have[k], open[k]
		in := t.Type == domain.TxSecurityIn
		if in || t.Type == domain.TxBuy {
			have[k] = before.Add(q)
		} else if t.Type == domain.TxSecurityOut || t.Type == domain.TxSell {
			have[k] = before.Sub(q)
		}
		if (t.Type == domain.TxBuy || t.Type == domain.TxSell) && (t.At == nil || t.At.After(asOf)) {
			late[k] = append(late[k], have[k].Sub(before))
		}
		if !in && t.Type != domain.TxSecurityOut || !t.Settled || t.Cancelled {
			continue
		}
		starts := !in // shares go out to be lent
		if t.Code == "" {
			starts = in // rights come in to be used
		}
		last := len(lots) - 1
		same := slices.IndexFunc(lots, func(l lot) bool { return l.qty.Equal(q) })
		switch {
		case starts:
			open[k] = append(lots, lot{i, q})
		case same >= 0:
			instead[i], instead[lots[same].row] = nil, nil
			open[k] = slices.Delete(lots, same, same+1)
		case last >= 0 && before.IsZero() && rows[lots[last].row].Date == t.Date:
			free(lots[last].row, domain.TxSell, lots[last].qty)
			free(i, domain.TxBuy, q)
			open[k] = lots[:last]
		case bought(t):
			free(i, domain.TxBuy, q) // the payment is its cost
			spent[k] = t.Date
		case last < 0:
			elsewhere(i)
		default: // a part of it back, the oldest first; with more than went, the row stays unknown
			for len(lots) > 0 && q.IsPositive() {
				back := decimal.Min(q, lots[0].qty)
				q, lots[0].qty = q.Sub(back), lots[0].qty.Sub(back)
				if lots[0].qty.IsZero() {
					instead[lots[0].row] = nil
					lots = lots[1:]
				}
			}
			if open[k] = lots; q.IsZero() {
				instead[i] = nil
			}
		}
	}

	held := map[classify.Key]decimal.Decimal{}
	for _, h := range holdings {
		k := classify.KeyOf(h.Market, h.Code)
		held[k] = held[k].Add(h.Quantity)
	}
	// more says whether that many are held beyond what the record leaves, with
	// all the late trades counted or without the last few.
	more := func(k classify.Key, want decimal.Decimal) bool {
		x := held[k].Sub(have[k])
		for _, q := range slices.Backward(late[k]) {
			if x.Equal(want) {
				return true
			}
			x = x.Add(q)
		}
		return x.Equal(want)
	}
	for k, lots := range open {
		out := decimal.Zero
		for _, l := range lots {
			out = out.Add(l.qty)
		}
		for _, l := range lots {
			if more(k, out) {
				instead[l.row] = nil
			} else if more(k, decimal.Zero) && l.qty.Equal(*rows[l.row].Quantity) {
				elsewhere(l.row)
			}
		}
	}
	for i, t := range rows {
		if x, ok := instead[i]; ok {
			booked = append(booked, x...)
		} else {
			booked = append(booked, t)
		}
	}
	return booked, valued
}

// oldestFirst lists row numbers by booking time, unsettled rows last. A split
// can book both ways at one time; the way out comes first.
func oldestFirst(rows []domain.Transaction) []int {
	order := make([]int, len(rows))
	for n := range order {
		order[n] = len(rows) - 1 - n // the provider lists the newest first
	}
	rank := func(i int) (time.Time, int) {
		at, way := time.Unix(1<<40, 0), 1
		if rows[i].At != nil {
			at = *rows[i].At
		}
		if rows[i].Type == domain.TxSecurityOut {
			way = 0
		}
		return at, way
	}
	slices.SortStableFunc(order, func(a, b int) int {
		x, xWay := rank(a)
		y, yWay := rank(b)
		return cmp.Or(x.Compare(y), xWay-yWay)
	})
	return order
}

// nearestRate is the dollar rate booked closest to the day of a dollar row, and
// how many days away. Won rows need none.
func nearestRate(rows []domain.Transaction, to domain.Transaction) (rate *decimal.Decimal, days int) {
	if to.Currency != domain.USD {
		return nil, 0
	}
	day, _ := time.Parse(time.DateOnly, to.Date)
	days = rateWithin + 1
	for _, t := range rows {
		if t.Rate == nil || !t.Rate.IsPositive() {
			continue
		}
		d, _ := time.Parse(time.DateOnly, t.Date)
		if n := int(d.Sub(day).Abs().Hours() / 24); rate == nil || n < days {
			rate, days = t.Rate, n
		}
	}
	return rate, days
}

// paidFor is the cash that left the account for a share in the weeks before it
// came in and after a day, less what was given back. A tax is not a payment.
func paidFor(rows []domain.Transaction, in domain.Transaction, after string) (paid decimal.Decimal) {
	day, _ := time.Parse(time.DateOnly, in.Date)
	from := day.AddDate(0, 0, -paidWithin).Format(time.DateOnly)
	for _, t := range rows {
		if !t.Settled || t.AssetClass != "STOCK" || t.Date < from || t.Date <= after || t.Date > in.Date || securityKey(t) != securityKey(in) {
			continue
		}
		switch t.Type {
		case domain.TxWithdrawal:
			paid = paid.Add(signed(t, known(t.Net).Sub(t.Commission).Sub(t.Tax)))
		case domain.TxDeposit:
			paid = paid.Sub(signed(t, known(t.Net)))
		}
	}
	return paid
}
