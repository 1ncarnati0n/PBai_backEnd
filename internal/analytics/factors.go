package analytics

import (
	"math"

	"github.com/shopspring/decimal"
)

// Factors use the same 61 finished closes across the selected securities.
type Factors struct {
	Momentum20 decimal.Decimal  `json:"momentum20"`
	Momentum60 decimal.Decimal  `json:"momentum60"`
	Volatility decimal.Decimal  `json:"volatility"`
	Drawdown   decimal.Decimal  `json:"drawdown"`
	Weight     *decimal.Decimal `json:"weight,omitempty" doc:"Minimum variance share in percent, only for one currency"`
}

func Screen(lines [][]Close, sameCurrency bool) []Factors {
	result := make([]Factors, len(lines))
	returns := make([][]float64, len(lines))
	for i, line := range lines {
		if len(line) != 61 {
			return nil
		}
		r := make([]float64, 60)
		mean := 0.0
		for j := range r {
			if !line[j].Price.IsPositive() || !line[j+1].Price.IsPositive() {
				return nil
			}
			r[j] = line[j+1].Price.InexactFloat64()/line[j].Price.InexactFloat64() - 1
			mean += r[j] / 60
		}
		for j := range r {
			r[j] -= mean
		}
		returns[i] = r
		perf := PerformanceOf(line)
		result[i] = Factors{Momentum20: ChangePct(line[40].Price, line[60].Price), Momentum60: perf.ReturnPct, Volatility: *perf.VolatilityPct, Drawdown: perf.MaxDrawdownPct}
	}
	if sameCurrency && len(lines) > 1 {
		for i, w := range minimumVariance(returns) {
			v := decimal.NewFromFloat(w * 100).Round(6)
			result[i].Weight = &v
		}
	}
	return result
}

// Pairwise coordinate descent on the long-only simplex. Move from the
// largest marginal risk held to the smallest, stopping at a zero weight.
func minimumVariance(centered [][]float64) []float64 {
	n := len(centered)
	dot := func(a, b []float64) float64 {
		v := 0.0
		for i := range a {
			v += a[i] * b[i]
		}
		return v
	}
	cov := make([][]float64, n)
	w := make([]float64, n)
	for i, a := range centered {
		cov[i] = make([]float64, n)
		w[i] = 1 / float64(n)
		for j, b := range centered {
			cov[i][j] = dot(a, b)
		}
		if cov[i][i] < 1e-14 {
			return nil
		}
	}
	for range 2048 {
		low, high := math.Inf(1), math.Inf(-1)
		to, from := 0, 0
		for i, row := range cov {
			g := dot(row, w)
			if g < low {
				low, to = g, i
			}
			if w[i] > 0 && g > high {
				high, from = g, i
			}
		}
		if high-low <= 1e-11 {
			return w
		}
		diff := cov[from][from] + cov[to][to] - 2*cov[from][to]
		if diff <= 0 {
			return nil
		}
		shift := math.Min(w[from], (high-low)/diff)
		w[from] -= shift
		w[to] += shift
	}
	return nil // never report unconverged weights
}
