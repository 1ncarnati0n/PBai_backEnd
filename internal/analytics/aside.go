package analytics

import (
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/classify"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

// Aside is what one snapshot showed of the holdings left out of an account's figures.
type Aside struct {
	At       time.Time
	FxUSDKRW decimal.Decimal
	Holdings []HoldingMetric // quantity 0 for one not held then
}

// settlesWithin is the most time from a trade to its booking: two business days
// with the longest holidays between them.
const settlesWithin = 14 * 24 * time.Hour

// SetAside writes the record as if the holdings left out were kept elsewhere:
// what they cost is money taken out, and what they paid is money put in. rows
// come from BookMoves, seen is oldest first.
//
// A trade moves the account's cash at once, but the record only has the day it
// settled. So it counts from the first snapshot that shows its quantity.
func SetAside(rows []domain.Transaction, seen ...Aside) []domain.Transaction {
	aside := map[classify.Key]bool{}
	for _, s := range seen {
		for _, h := range s.Holdings {
			aside[classify.KeyOf(h.Market, h.Code)] = true
		}
	}
	if len(aside) == 0 {
		return rows
	}
	first := shownFirst(rows, aside, seen)
	out := make([]domain.Transaction, 0, len(rows))
	for i, t := range rows {
		if t.AssetClass != "STOCK" || !aside[securityKey(t)] {
			out = append(out, t)
			continue
		}
		s, early := first[i]
		if early {
			t.At, t.Date, t.Settled = &s.At, s.At.In(settlementZone).Format(time.DateOnly), true
			if t.Currency == domain.USD && t.Rate == nil {
				t.Rate = &s.FxUSDKRW
			}
		}
		switch t.Type {
		case domain.TxSecurityIn, domain.TxSecurityOut:
			continue // no money moved
		case domain.TxBuy, domain.TxWithdrawal, domain.TxFee:
			t.Type = domain.TxWithdrawal
		case domain.TxSell, domain.TxDeposit, domain.TxDividend, domain.TxInterest:
			t.Type = domain.TxDeposit
		}
		// A trade no snapshot shows yet stays pending, and an unknown kind unknown.
		if !t.Settled || t.Type == domain.TxOther {
			out = append(out, rows[i])
			continue
		}
		t.Code, t.ISIN, t.AssetClass, t.Quantity, t.Price = "", "", "", nil, nil
		t.Commission, t.Tax = decimal.Zero, decimal.Zero // in the net already
		out = append(out, t)
	}
	return out
}

// shownFirst finds the trades that a snapshot showed before the record did, by
// row, with the first such snapshot: the fewest next trades that lead from what
// was booked by then to the quantity held.
func shownFirst(rows []domain.Transaction, aside map[classify.Key]bool, seen []Aside) map[int]Aside {
	trades := map[classify.Key][]int{}
	for _, i := range oldestFirst(rows) {
		if t := rows[i]; t.AssetClass == "STOCK" && t.Quantity != nil && (t.Type == domain.TxBuy || t.Type == domain.TxSell) && aside[securityKey(t)] {
			trades[securityKey(t)] = append(trades[securityKey(t)], i)
		}
	}
	first := map[int]Aside{}
	for k, list := range trades {
		after := func(have decimal.Decimal, n int) decimal.Decimal {
			q := signed(rows[list[n]], *rows[list[n]].Quantity)
			if rows[list[n]].Type == domain.TxSell {
				q = q.Neg()
			}
			return have.Add(q)
		}
		made, have := 0, decimal.Zero // trades made so far, and the quantity they leave
		for _, s := range seen {
			held := decimal.Zero
			for _, h := range s.Holdings {
				if classify.KeyOf(h.Market, h.Code) == k {
					held = held.Add(h.Quantity)
				}
			}
			for made < len(list) && rows[list[made]].At != nil && !rows[list[made]].At.After(s.At) {
				made, have = made+1, after(have, made)
			}
			for n, x := made, have; ; n, x = n+1, after(x, n) {
				if x.Equal(held) {
					for _, i := range list[made:n] {
						first[i] = s
					}
					made, have = n, x
					break
				}
				if n == len(list) || rows[list[n]].At != nil && rows[list[n]].At.Sub(s.At) > settlesWithin {
					break
				}
			}
		}
	}
	return first
}
