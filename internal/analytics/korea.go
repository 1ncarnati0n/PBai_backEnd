package analytics

import "github.com/1ncarnati0n/PBai_backEnd/internal/domain"

// WithKorea keeps only shared closes. No trade can occur on a holiday
// of either market. Levels already include returns on the omitted days.
func (m Market) WithKorea(bars []domain.Bar) Market {
	out := Market{Assets: map[domain.BacktestAsset]AssetHistory{}}
	prices := map[string]float64{}
	for _, b := range bars {
		prices[b.Date] = b.Close.InexactFloat64()
	}
	var kr AssetHistory
	var indices []int
	for i, d := range m.Dates {
		if prices[d] <= 0 || i >= len(m.FX) || m.FX[i] <= 0 {
			continue
		}
		indices = append(indices, i)
		out.Dates = append(out.Dates, d)
		out.FX = append(out.FX, m.FX[i])
		kr.Level = append(kr.Level, prices[d])
	}
	out.Assets[domain.KRAsset] = kr
	for a, h := range m.Assets {
		var trimmed AssetHistory
		prev := 0
		for k, i := range indices {
			if i < h.First {
				trimmed.First++
			}
			trimmed.Level = append(trimmed.Level, h.Level[i])
			if h.Income != nil {
				income := 0.0
				if k > 0 {
					for _, v := range h.Income[prev+1 : i+1] {
						income += v
					}
				}
				trimmed.Income = append(trimmed.Income, income)
			}
			prev = i
		}
		out.Assets[a] = trimmed
	}
	return out
}
