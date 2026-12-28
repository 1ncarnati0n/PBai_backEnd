package marketdata

import (
	"context"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

type MinuteReader interface {
	Minutes(context.Context, domain.Market, string) ([]domain.Minute, error)
}

type Feed interface {
	MinuteReader
	Trades(context.Context, domain.Market, string, func(domain.Trade) error) error
}

func CheckMinutes(bars []domain.Minute) error {
	if len(bars) == 0 || len(bars) > 200 {
		return ErrUpstream
	}
	for i, b := range bars {
		if b.At.IsZero() || b.At.Second() != 0 || b.At.Nanosecond() != 0 || i > 0 && !b.At.After(bars[i-1].At) || !b.Low.IsPositive() || b.Volume.IsNegative() || b.Low.GreaterThan(b.Open) || b.Low.GreaterThan(b.Close) || b.High.LessThan(b.Open) || b.High.LessThan(b.Close) {
			return ErrUpstream
		}
	}
	return nil
}
