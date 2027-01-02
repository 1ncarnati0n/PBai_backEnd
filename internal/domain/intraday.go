package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// At is the instant the candle begins. Never pass intraday prices into the daily indicators.
type Minute struct {
	At     time.Time       `json:"at"`
	Open   decimal.Decimal `json:"open"`
	High   decimal.Decimal `json:"high"`
	Low    decimal.Decimal `json:"low"`
	Close  decimal.Decimal `json:"close"`
	Volume decimal.Decimal `json:"volume"`
}

type Trade struct {
	At    time.Time       `json:"at"`
	Price decimal.Decimal `json:"price"`
}

// MinuteUnits are the lengths of an intraday candle in minutes.
var MinuteUnits = []int{1, 3, 5, 10, 15, 30, 60, 120, 240}

// GroupMinutes joins one-minute candles, oldest first, into longer ones. They begin on the clock of the
// market, counted from midnight, so a later read cuts them at the same places. The first one is left out
// when the candles begin inside it.
func GroupMinutes(bars []Minute, unit int, zone *time.Location) []Minute {
	if unit <= 1 {
		return bars
	}
	var out []Minute
	for _, b := range bars {
		h, m, _ := b.At.In(zone).Clock()
		b.At = b.At.Add(-time.Duration((h*60+m)%unit) * time.Minute)
		if len(out) == 0 || !out[len(out)-1].At.Equal(b.At) {
			out = append(out, b)
			continue
		}
		last := &out[len(out)-1]
		last.High, last.Low = decimal.Max(last.High, b.High), decimal.Min(last.Low, b.Low)
		last.Close, last.Volume = b.Close, last.Volume.Add(b.Volume)
	}
	if len(out) > 1 && !out[0].At.Equal(bars[0].At) {
		out = out[1:]
	}
	return out
}
