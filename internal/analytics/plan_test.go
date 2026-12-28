package analytics

import (
	"math"
	"testing"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestCashIsNotReturn(t *testing.T) {
	m := Market{Dates: []string{"2025-01-31", "2025-02-03", "2025-02-04", "2025-03-03"}, FX: []float64{1000, 1000, 1000, 1000}, Assets: map[domain.BacktestAsset]AssetHistory{
		domain.USStock: {Level: []float64{1, 2, 2, 2}},
		domain.KRAsset: {Level: []float64{1, 1, 1, 1}},
	}}
	us := Rules{Weights: map[domain.BacktestAsset]float64{domain.USStock: 1}}
	r := m.Simulate(us, Costs{Monthly: 1}, true, 0, 3)
	if r.Balance != 4 || r.Contributed != 3 || r.End != 2 || r.Values[3] != 2 {
		t.Fatalf("%+v", r)
	}
	fee := m.Simulate(us, Costs{Exchange: 0.01}, true, 0, 3)
	if math.Abs(fee.End-2*0.99*0.99) > 1e-10 {
		t.Fatal(fee)
	}
	m.FX[3] = 2000
	kr := Rules{Weights: map[domain.BacktestAsset]float64{domain.KRAsset: 1}}
	r = m.Simulate(kr, Costs{Monthly: 1, Exchange: 0.05, DividendYield: 0.09, IncomeTax: 0.2}, true, 0, 3)
	if r.End != 1 || r.Balance != 3 {
		t.Fatalf("domestic taxed or converted: %+v", r)
	}
	r = m.Simulate(kr, Costs{Expense: 0.01}.Untaxed(), true, 0, 3)
	if math.Abs(r.End-math.Pow(.99, 31/365.25)) > 1e-10 {
		t.Fatal(r)
	}
}

func TestLongOnlyMinimumVariance(t *testing.T) {
	w := minimumVariance([][]float64{{1, -1, 0, 0}, {0, 0, 2, -2}})
	if len(w) != 2 || math.Abs(w[0]-.8) > 1e-9 || math.Abs(w[1]-.2) > 1e-9 {
		t.Fatal(w)
	}
	if minimumVariance([][]float64{{0, 0}, {1, -1}}) != nil {
		t.Fatal("flat series")
	}
	w = minimumVariance([][]float64{{1, -1}, {2, -2}})
	if len(w) != 2 || w[0] != 1 || w[1] != 0 {
		t.Fatal(w)
	}
}
