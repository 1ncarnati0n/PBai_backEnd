package analytics

import (
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/classify"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

// PendingTrades describes the current transaction feed, not the state at a
// historical snapshot. No booked timestamp or final FX rate exists yet.
type PendingTrades struct {
	Count  int             `json:"count"`
	NetKRW decimal.Decimal `json:"netKrw" doc:"Unsettled won receipts less payments"`
	NetUSD decimal.Decimal `json:"netUsd" doc:"Unsettled dollar receipts less payments, not converted"`
}

func Pending(rows []domain.Transaction) PendingTrades {
	var p PendingTrades
	for _, t := range rows {
		if t.Settled || (t.Type != domain.TxBuy && t.Type != domain.TxSell) {
			continue
		}
		p.Count++
		v := signed(t, known(t.Net))
		if t.Type == domain.TxBuy {
			v = v.Neg()
		}
		if t.Currency == domain.USD {
			p.NetUSD = p.NetUSD.Add(v)
		} else {
			p.NetKRW = p.NetKRW.Add(v)
		}
	}
	return p
}

// OpeningMarks starts a lifetime reconciliation from an empty account.
func OpeningMarks(a Analytics) []HoldingChange {
	out := make([]HoldingChange, 0, len(a.Holdings))
	for _, h := range a.Holdings {
		out = append(out, HoldingChange{Market: h.Market, Code: h.Code, ToQuantity: h.Quantity, TradeKRW: h.EvaluationKRW})
	}
	return out
}

// Attribute breaks down the remaining amount from SplitRest. At period end,
// the mark of the quantity change less its gross cost is price P/L. A dollar
// buy transfers FX exposure from cash to securities, not an outside flow.
// Only matched quantities are attributed; unmatched amounts remain visible.
func (s *RestSplit) Attribute(rows []domain.Transaction, from, to time.Time, endFX decimal.Decimal, marks []HoldingChange) {
	type positionFlow struct {
		qty, mark, gross, fx decimal.Decimal
		incomplete, restated bool
	}
	book := map[classify.Key]*positionFlow{}
	lookup := func(k classify.Key) *positionFlow {
		if book[k] == nil {
			book[k] = &positionFlow{}
		}
		return book[k]
	}
	for _, h := range marks {
		x := lookup(classify.KeyOf(h.Market, h.Code))
		if h.Status == "restated" { // a split: its price move is counted already
			x.restated = true
			continue
		}
		x.qty = x.qty.Add(h.ToQuantity.Sub(h.FromQuantity))
		x.mark = x.mark.Add(h.TradeKRW)
	}
	for _, t := range rows {
		if !t.Settled || t.At == nil || !t.At.After(from) || t.At.After(to) || t.Net == nil {
			continue
		}
		rate, close := decimal.NewFromInt(1), decimal.NewFromInt(1)
		if t.Currency == domain.USD {
			if t.Rate == nil || !t.Rate.IsPositive() {
				continue
			}
			rate, close = *t.Rate, endFX
		}
		cash := signed(t, *t.Net)
		switch t.Type {
		case domain.TxBuy, domain.TxWithdrawal, domain.TxExchangeOut, domain.TxFee:
			cash = cash.Neg()
		case domain.TxSell, domain.TxDeposit, domain.TxExchangeIn, domain.TxDividend, domain.TxInterest:
		default:
			continue
		}
		if t.AssetClass != "" && t.AssetClass != "STOCK" {
			continue
		}
		movement := close.Sub(rate)
		s.CashFxKRW = s.CashFxKRW.Add(cash.Mul(movement))
		switch t.Type {
		case domain.TxExchangeIn, domain.TxExchangeOut:
			s.ExchangeKRW = s.ExchangeKRW.Add(cash.Mul(rate))
		case domain.TxBuy, domain.TxSell, domain.TxDeposit, domain.TxWithdrawal:
			traded := t.Type == domain.TxBuy || t.Type == domain.TxSell
			if !traded && t.AssetClass == "" {
				continue // the user's own money
			}
			k := securityKey(t)
			x := lookup(k)
			if traded {
				if k.Code == "" || t.Quantity == nil || !t.Quantity.IsPositive() {
					x.incomplete = true
					continue
				}
				qty := signed(t, *t.Quantity)
				if t.Type == domain.TxSell {
					qty = qty.Neg()
				}
				x.qty = x.qty.Sub(qty)
			}
			// Cash paid for or received from a share without a trade, as for new
			// shares or the fraction left by a split, belongs to it all the same.
			// Net already includes trade costs. Strip them once, as SplitRest shows them separately.
			gross := cash.Add(signed(t, t.Commission.Add(t.Tax))).Neg()
			x.gross = x.gross.Add(gross.Mul(close))
			x.fx = x.fx.Add(gross.Mul(movement))
		}
	}
	for _, x := range book {
		if x.incomplete || !x.qty.IsZero() && !x.restated {
			s.Unmatched++
			continue
		}
		s.TradePriceKRW = s.TradePriceKRW.Add(x.mark.Sub(x.gross))
		s.TradeFxKRW = s.TradeFxKRW.Add(x.fx)
	}
	s.TradePriceKRW = round2(s.TradePriceKRW)
	s.TradeFxKRW = round2(s.TradeFxKRW)
	s.CashFxKRW = round2(s.CashFxKRW)
	s.ExchangeKRW = round2(s.ExchangeKRW)
	s.RestKRW = s.RestKRW.Sub(s.TradePriceKRW).Sub(s.TradeFxKRW).Sub(s.CashFxKRW).Sub(s.ExchangeKRW)
}
