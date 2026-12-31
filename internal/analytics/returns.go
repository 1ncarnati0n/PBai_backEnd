package analytics

import (
	"math"
	"slices"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

// Flow is money put into the account (+) or taken out (-) on a Korean day.
type Flow struct {
	Day time.Time
	KRW decimal.Decimal
	At  time.Time // when it was booked; the start of Day when that is not known
}

// Flows lists the settled deposits and withdrawals booked up to asOf, oldest
// first, dollars at each row's own rate. Rows without one are left out; the
// caller has withheld by then.
func Flows(rows []domain.Transaction, asOf time.Time, zone *time.Location) []Flow {
	var out []Flow
	for _, t := range rows {
		if !t.Settled || t.At != nil && t.At.After(asOf) || t.AssetClass != "" || t.Net == nil {
			continue
		}
		if t.Type != domain.TxDeposit && t.Type != domain.TxWithdrawal {
			continue
		}
		v := signed(t, *t.Net)
		if t.Currency == domain.USD {
			if t.Rate == nil || !t.Rate.IsPositive() {
				continue
			}
			v = v.Mul(*t.Rate)
		}
		if t.Type == domain.TxWithdrawal {
			v = v.Neg()
		}
		at := t.At
		if at == nil {
			day, err := time.ParseInLocation(time.DateOnly, t.Date, zone)
			if err != nil || day.After(asOf) {
				continue
			}
			at = &day
		}
		if day, err := time.Parse(time.DateOnly, at.In(zone).Format(time.DateOnly)); err == nil {
			out = append(out, Flow{Day: day, KRW: v, At: *at})
		}
	}
	slices.SortStableFunc(out, func(a, b Flow) int { return a.At.Compare(b.At) })
	// What came and went at one moment was never in the account.
	var net []Flow
	for _, f := range out {
		if n := len(net); n > 0 && net[n-1].At.Equal(f.At) {
			net[n-1].KRW = net[n-1].KRW.Add(f.KRW)
		} else {
			net = append(net, f)
		}
	}
	return slices.DeleteFunc(net, func(f Flow) bool { return f.KRW.IsZero() })
}

// MoneyReturn is the money-weighted return: the one rate at which the flows
// would have grown to the value they have now.
type MoneyReturn struct {
	PeriodPct decimal.Decimal  `json:"periodPct" doc:"Money-weighted return over the whole period, not per year"`
	YearlyPct *decimal.Decimal `json:"yearlyPct" nullable:"true" doc:"The same per year; null under 365 days, where a yearly figure would be a guess"`
	// Overdrawn: at this one steady rate the account could not have paid out
	// every withdrawal, so the real return was far from steady.
	Overdrawn bool `json:"-"`
}

// ComputeMoneyReturn needs flows oldest first. False when there is no single
// answer: nothing was put in, no time has passed, or several rates fit.
func ComputeMoneyReturn(flows []Flow, value decimal.Decimal, end time.Time) (MoneyReturn, bool) {
	if len(flows) == 0 || !flows[0].KRW.IsPositive() || value.IsNegative() {
		return MoneyReturn{}, false
	}
	days := end.Sub(flows[0].Day).Hours() / 24
	if days < 1 {
		return MoneyReturn{}, false
	}
	left := make([]float64, len(flows)) // share of the period each flow was in for
	amount := make([]float64, len(flows))
	for i, f := range flows {
		left[i] = math.Max(0, end.Sub(f.Day).Hours()/24/days)
		amount[i] = f.KRW.InexactFloat64()
	}
	target := value.InexactFloat64()
	// g is what one won put in on the first day has become.
	grown := func(g float64) float64 {
		sum := -target
		for i := range amount {
			sum += amount[i] * math.Pow(g, left[i])
		}
		return sum
	}
	lo, hi := 1e-9, 1e6
	if grown(lo) >= 0 || grown(hi) <= 0 {
		return MoneyReturn{}, false
	}
	// Money put in and taken out by turns can fit several rates. Walk the whole
	// range and count; rates closer than a step apart would look like one.
	const steps = 1000
	step, answers := math.Pow(hi/lo, 1.0/steps), 0
	for from, below := lo, true; answers < 2 && from < 1e6; from *= step {
		if next := grown(from*step) < 0; next != below {
			below, lo, hi = next, from, from*step
			answers++
		}
	}
	if answers != 1 {
		return MoneyReturn{}, false
	}
	for range 200 {
		mid := math.Sqrt(lo * hi)
		if grown(mid) < 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	g := math.Sqrt(lo * hi)
	percent := func(f float64) decimal.Decimal { return decimal.NewFromFloat((f - 1) * 100).Round(2) }
	r := MoneyReturn{PeriodPct: percent(g)}
	balance := 0.0
	for i := range amount {
		if i > 0 {
			balance *= math.Pow(g, left[i-1]-left[i])
		}
		balance += amount[i]
		r.Overdrawn = r.Overdrawn || balance < -1 // a won of rounding
	}
	if days >= 365 {
		r.YearlyPct = ptr(percent(math.Pow(g, 365/days)))
	}
	return r, true
}

// Replay puts the same flows into one security on the same days and says what
// that would be worth at the last close up to end. A flow on a day without
// trading buys at the next close. False when a withdrawal needs more than it
// would have held. closes are oldest first and must start by the first flow.
func Replay(flows []Flow, closes []Close, end string) (decimal.Decimal, bool) {
	last := sort.Search(len(closes), func(i int) bool { return closes[i].Date > end }) - 1
	if last < 0 {
		return decimal.Zero, false
	}
	units := decimal.Zero
	for _, f := range flows {
		day := f.Day.Format(time.DateOnly)
		i := min(last, sort.Search(len(closes), func(i int) bool { return closes[i].Date >= day }))
		units = units.Add(f.KRW.Div(closes[i].Price))
		if units.IsNegative() {
			return decimal.Zero, false
		}
	}
	return round2(units.Mul(closes[last].Price)), true
}

// RestSplit takes apart what a change left over after price and currency.
// Attribute can split rest further, preserving the sum.
type RestSplit struct {
	NetPaidInKRW  decimal.Decimal `json:"netPaidInKrw" doc:"Deposits less withdrawals, shares from and to elsewhere at that day's close"`
	DividendsKRW  decimal.Decimal `json:"dividendsKrw" doc:"After tax"`
	InterestKRW   decimal.Decimal `json:"interestKrw" doc:"After tax"`
	CostsKRW      decimal.Decimal `json:"costsKrw" doc:"Commissions, fees and taxes on trades"`
	TradePriceKRW decimal.Decimal `json:"tradePriceKrw" doc:"Price effect of matched trades at the closing FX rate"`
	TradeFxKRW    decimal.Decimal `json:"tradeFxKrw" doc:"FX change on gross trade flows since settlement"`
	CashFxKRW     decimal.Decimal `json:"cashFxKrw" doc:"FX change on dollar cash flows since settlement"`
	ExchangeKRW   decimal.Decimal `json:"exchangeKrw" doc:"Difference between the two legs of currency exchanges at booked rates"`
	Unmatched     int             `json:"unmatched" doc:"Securities whose quantities do not reconcile"`
	RestKRW       decimal.Decimal `json:"restKrw" doc:"Unexplained amount, including rounding and incomplete records"`
}

// SplitRest uses the rows booked after from and up to to. The second result
// counts dollar rows without a rate, the third rows of an unknown kind and
// securities moved in or out that BookMoves could not explain.
func SplitRest(rows []domain.Transaction, from, to time.Time, other decimal.Decimal) (s RestSplit, unconverted, unknown int) {
	for _, t := range rows {
		if !t.Settled || t.At == nil || !t.At.After(from) || t.At.After(to) {
			continue
		}
		if t.Type == domain.TxOther || t.Type == domain.TxSecurityIn || t.Type == domain.TxSecurityOut {
			unknown++
			continue
		}
		rate := decimal.NewFromInt(1)
		if t.Currency == domain.USD {
			if t.Rate == nil || !t.Rate.IsPositive() {
				unconverted++
				continue
			}
			rate = *t.Rate
		}
		net, costs := signed(t, known(t.Net)).Mul(rate), signed(t, t.Commission.Add(t.Tax)).Mul(rate)
		switch t.Type {
		case domain.TxDeposit, domain.TxWithdrawal:
			switch {
			case t.AssetClass == "STOCK": // Attribute takes the rest of it to the share
				s.CostsKRW = s.CostsKRW.Add(costs)
			case t.AssetClass != "":
			case t.Type == domain.TxDeposit:
				s.NetPaidInKRW = s.NetPaidInKRW.Add(net)
			default:
				s.NetPaidInKRW = s.NetPaidInKRW.Sub(net)
			}
		case domain.TxDividend:
			s.DividendsKRW = s.DividendsKRW.Add(net)
		case domain.TxInterest:
			s.InterestKRW = s.InterestKRW.Add(net)
		case domain.TxBuy, domain.TxSell:
			s.CostsKRW = s.CostsKRW.Add(costs)
		case domain.TxFee:
			s.CostsKRW = s.CostsKRW.Add(net)
		}
	}
	s.NetPaidInKRW, s.DividendsKRW, s.InterestKRW, s.CostsKRW = round2(s.NetPaidInKRW), round2(s.DividendsKRW), round2(s.InterestKRW), round2(s.CostsKRW)
	s.RestKRW = other.Sub(s.NetPaidInKRW).Sub(s.DividendsKRW).Sub(s.InterestKRW).Add(s.CostsKRW)
	return s, unconverted, unknown
}
