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

func TestDomesticCosts(t *testing.T) {
	m := Market{Dates: []string{"2025-01-01", "2026-01-01"}, Assets: map[domain.BacktestAsset]AssetHistory{domain.KRAsset: {Level: []float64{1, 1}}}}
	r := Rules{Weights: map[domain.BacktestAsset]float64{domain.KRAsset: 1}}
	c := Costs{KoreaYield: .04, KoreaIncomeTax: .25, KoreaSellTax: .01, Fees: map[domain.BacktestAsset]float64{domain.KRAsset: .002}}
	gross := m.Simulate(r, c.Untaxed(), false, 0, 1)
	net := m.Simulate(r, c, false, 0, 1)
	if gross.End <= 1.037 || gross.End >= 1.039 || net.End <= 1.017 || net.End >= 1.019 {
		t.Fatal(gross.End, net.End)
	}
	paper, err := NewPaper(r, m.Dates, map[domain.BacktestAsset][]float64{domain.KRAsset: {1, 1}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if mark := paper.ValuesWithCosts(c)[1]; math.Abs(mark*.99-net.End) > 1e-10 {
		t.Fatal("paper marks must not charge a liquidation tax", mark, net.End)
	}
}
