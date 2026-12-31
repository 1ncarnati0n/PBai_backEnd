package marketdata

import (
	"context"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

// MinutePage is how many one-minute candles a provider sends at once, and MaxMinutes how many are kept.
// shortcut: 30 pages are about two weeks of regular Korean hours; store them if longer ones are wanted.
const (
	MinutePage = 200
	MaxMinutes = 30 * MinutePage
)

type MinuteReader interface {
	// Minutes reads the newest pages, oldest candle first. A provider without older ones sends fewer.
	Minutes(ctx context.Context, m domain.Market, code string, pages int) ([]domain.Minute, error)
}

type Feed interface {
	MinuteReader
	Trades(context.Context, domain.Market, string, func(domain.Trade) error) error
}

func CheckMinutes(bars []domain.Minute) error {
	if len(bars) == 0 || len(bars) > MaxMinutes {
		return ErrUpstream
	}
	for i, b := range bars {
		if b.At.IsZero() || b.At.Second() != 0 || b.At.Nanosecond() != 0 || i > 0 && !b.At.After(bars[i-1].At) || !b.Low.IsPositive() || b.Volume.IsNegative() || b.Low.GreaterThan(b.Open) || b.Low.GreaterThan(b.Close) || b.High.LessThan(b.Open) || b.High.LessThan(b.Close) {
			return ErrUpstream
		}
	}
	return nil
}
