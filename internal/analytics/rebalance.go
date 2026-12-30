package analytics

import (
	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/classify"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

type RebalanceTrade struct {
	ID        string          `json:"id"`
	Market    domain.Market   `json:"market" enum:"KR,US"`
	Code      string          `json:"code"`
	Name      string          `json:"name"`
	Side      string          `json:"side" enum:"buy,sell"`
	Quantity  decimal.Decimal `json:"quantity"`
	PriceKRW  decimal.Decimal `json:"priceKrw"`
	AmountKRW decimal.Decimal `json:"amountKrw"`
	FeeKRW    decimal.Decimal `json:"feeKrw"`
	TaxKRW    decimal.Decimal `json:"taxKrw"`
}

type RebalanceLine struct {
	ID        string          `json:"id"`
	Label     string          `json:"label"`
	TargetPct decimal.Decimal `json:"targetPct"`
	BeforePct decimal.Decimal `json:"beforePct"`
	AfterPct  decimal.Decimal `json:"afterPct"`
	AfterKRW  decimal.Decimal `json:"afterKrw"`
	Note      string          `json:"note"`
}

type RebalancePlan struct {
	Trades         []RebalanceTrade `json:"trades"`
	Lines          []RebalanceLine  `json:"lines"`
	CashBeforeKRW  decimal.Decimal  `json:"cashBeforeKrw"`
	CashAfterKRW   decimal.Decimal  `json:"cashAfterKrw"`
	TotalBeforeKRW decimal.Decimal  `json:"totalBeforeKrw"`
	TotalAfterKRW  decimal.Decimal  `json:"totalAfterKrw"`
	FeesKRW        decimal.Decimal  `json:"feesKrw"`
	TaxKRW         decimal.Decimal  `json:"taxKrw"`
	CapAfter       *RiskCap         `json:"capAfter,omitempty" doc:"Recomputed after fees when the risk cap is known"`
}

type RebalanceInput struct {
	Deposit     decimal.Decimal
	OnlyDeposit bool
	Target      string
	Candidate   HoldingMetric
}

// SimulateRebalance pools cash at the snapshot FX rate. Sell excess first,
// then fund deficits in target order. An optional candidate can only be bought.
// Units use marked value per share so a full sale removes exactly that value.
func SimulateRebalance(a Analytics, groups Underlyings, targets domain.Targets, costs domain.TradingCosts, cap *RiskCap, principles domain.Principles, input RebalanceInput) RebalancePlan {
	cash := a.TotalCashKRW.Add(input.Deposit)
	a.TotalKRW = a.TotalKRW.Add(input.Deposit)
	if cap != nil && input.Deposit.IsPositive() {
		updated := ComputeRiskCap(principles, cap.AssetsKRW.Add(input.Deposit), cap.RiskyKRW)
		cap = &updated
	}
	p := RebalancePlan{
		Trades: []RebalanceTrade{}, CashBeforeKRW: cash, CashAfterKRW: cash,
		TotalBeforeKRW: a.TotalKRW, TotalAfterKRW: a.TotalKRW, CapAfter: cap,
	}
	lines := ComputeDrift(targets, groups, cash, a.TotalKRW)
	reserve := decimal.Zero
	cashIndex := -1
	for i, l := range lines {
		p.Lines = append(p.Lines, RebalanceLine{ID: l.ID, Label: l.Label, TargetPct: l.TargetPct, BeforePct: l.CurrentPct, AfterKRW: l.ValueKRW})
		if l.ID == domain.TargetCash {
			cashIndex = i
			reserve = a.TotalKRW.Mul(l.TargetPct).Shift(-2)
		}
	}
	if cashIndex < 0 {
		cashIndex = len(p.Lines)
		p.Lines = append(p.Lines, RebalanceLine{ID: domain.TargetCash})
	}
	membership := map[classify.Key]string{}
	for _, g := range groups.Groups {
		for _, m := range g.Members {
			membership[classify.KeyOf(m.Market, m.Code)] = g.ID
		}
	}
	holdings := map[string][]HoldingMetric{}
	for _, h := range a.Holdings {
		id := membership[classify.KeyOf(h.Market, h.Code)]
		holdings[id] = append(holdings[id], h)
	}
	one := decimal.NewFromInt(1)
	for _, side := range []string{"sell", "buy"} {
		if side == "sell" && input.OnlyDeposit {
			continue
		}
		if side == "buy" {
			if input.OnlyDeposit {
				reserve = decimal.Max(reserve, *a.TotalCashKRW)
			}
			if input.Target != "" {
				holdings[input.Target] = []HoldingMetric{input.Candidate}
			}
		}
		for i, l := range lines {
			if l.ID == domain.TargetCash {
				continue
			}
			line := &p.Lines[i]
			gap := p.TotalBeforeKRW.Mul(l.TargetPct).Shift(-2).Sub(l.ValueKRW)
			sell := side == "sell"
			if gap.IsZero() || gap.IsNegative() != sell {
				continue
			}
			need := gap.Abs()
			if len(holdings[l.ID]) == 0 {
				line.Note = "보유 종목과 가격이 없어 계산하지 않았습니다"
				continue
			}
			for _, h := range holdings[l.ID] {
				if !need.IsPositive() {
					break
				}
				if !h.Quantity.IsPositive() || !h.EvaluationKRW.IsPositive() || !h.LastPrice.IsPositive() {
					line.Note = "수량 또는 가격 확인 필요"
					continue
				}
				if !sell && (h.Leverage == nil || !h.Leverage.Equal(one)) {
					line.Note = "배수 미확인·레버리지·인버스 매수 제외"
					continue
				}
				units, _ := need.Mul(h.Quantity).QuoRem(h.EvaluationKRW, 0)
				if sell {
					units = decimal.Min(units, h.Quantity.Floor())
				}
				if !units.IsPositive() {
					continue
				}
				tr, next, limited := p.fitTrade(l.ID, side, h, units, reserve, costs, principles)
				if limited {
					line.Note = "목표 현금·비용 또는 위험자산 상한으로 매수 제한"
				}
				if !tr.AmountKRW.IsPositive() {
					continue
				}
				p.CapAfter = next
				p.Trades = append(p.Trades, tr)
				p.FeesKRW = p.FeesKRW.Add(tr.FeeKRW)
				p.TaxKRW = p.TaxKRW.Add(tr.TaxKRW)
				charge := tr.FeeKRW.Add(tr.TaxKRW)
				p.TotalAfterKRW = p.TotalAfterKRW.Sub(charge)
				delta := tr.AmountKRW
				if sell {
					delta = delta.Neg()
				}
				p.CashAfterKRW = p.CashAfterKRW.Sub(delta).Sub(charge)
				line.AfterKRW = line.AfterKRW.Add(delta)
				need = need.Sub(tr.AmountKRW)
			}
			if need.IsPositive() && line.Note == "" {
				line.Note = "1주 미만 차이 또는 소수점 보유분 유지"
			}
		}
	}
	p.Lines[cashIndex].AfterKRW = p.CashAfterKRW
	for i, l := range p.Lines {
		p.Lines[i].AfterPct = pct(l.AfterKRW, p.TotalAfterKRW)
	}
	return p
}

// fitTrade finds the largest affordable whole-share quantity, recomputing
// the portfolio-wide cap on the reduced asset base after each cost.
func (p *RebalancePlan) fitTrade(id, side string, h HoldingMetric, units, reserve decimal.Decimal, costs domain.TradingCosts, principles domain.Principles) (RebalanceTrade, *RiskCap, bool) {
	sell := side == "sell"
	one := decimal.NewFromInt(1)
	// Check costs and cap against the same candidate quantity. No mutation
	// of the input snapshot, the saved targets or the original cap.
	quote := func(q decimal.Decimal) (RebalanceTrade, *RiskCap, bool) {
		amount := round2(q.Mul(h.EvaluationKRW).Div(h.Quantity))
		tr := RebalanceTrade{
			ID: id, Market: h.Market, Code: h.Code, Name: h.Name, Side: side, Quantity: q,
			PriceKRW: round2(h.EvaluationKRW.Div(h.Quantity)), AmountKRW: amount,
			FeeKRW: round2(amount.Mul(costs.FeePct).Shift(-2)),
		}
		delta := amount
		if sell {
			tr.TaxKRW = round2(amount.Mul(costs.SellTaxPct).Shift(-2))
			delta = delta.Neg()
		}
		charge := tr.FeeKRW.Add(tr.TaxKRW)
		if !sell && p.CashAfterKRW.Sub(delta).Sub(charge).LessThan(reserve) {
			return tr, nil, false
		}
		if p.CapAfter == nil {
			return tr, nil, true
		}
		risky := p.CapAfter.RiskyKRW
		if !h.Defensive {
			risky = risky.Add(delta)
		}
		next := ComputeRiskCap(principles, p.CapAfter.AssetsKRW.Sub(charge), risky)
		return tr, &next, sell || !next.Over
	}
	tr, next, ok := quote(units)
	if !ok {
		low, high := decimal.Zero, units
		for high.Sub(low).GreaterThan(one) {
			mid := low.Add(high).Div(decimal.NewFromInt(2)).Floor()
			if _, _, fits := quote(mid); fits {
				low = mid
			} else {
				high = mid
			}
		}
		if low.IsZero() {
			return RebalanceTrade{}, nil, true
		}
		tr, next, _ = quote(low)
	}

	return tr, next, !ok
}
