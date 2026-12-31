package mock

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

func (p *Provider) clock() time.Time {
	if p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

func (p *Provider) price(ctx context.Context, m domain.Market, code string) (decimal.Decimal, error) {
	all, err := p.listings(ctx)
	if err != nil {
		return decimal.Zero, err
	}
	for _, s := range all {
		if s.Market == m && s.Code == code {
			return s.last, nil
		}
	}
	return decimal.Zero, marketdata.ErrUnknownSymbol
}

func synthetic(base decimal.Decimal, m domain.Market, t time.Time) decimal.Decimal {
	decimals := int32(2)
	if m == domain.MarketKR {
		decimals = 0
	}
	// Interpolate fixed random anchors so overlapping windows and the
	// trade stream agree, even if they were requested at different times.
	seed := uint64(base.Shift(2).IntPart())
	tick := uint64(t.Unix() / 5)
	noise := func(span uint64) float64 {
		i := tick / span
		f := float64(tick%span) / float64(span)
		a := rand.NewPCG(seed, i).Uint64() % 2001
		b := rand.NewPCG(seed, i+1).Uint64() % 2001
		return ((1-f)*float64(a) + f*float64(b) - 1000) / 1000
	}
	delta := .008*noise(490) + .004*noise(121) + .0013*noise(37) + .00065*noise(7) + .0003*noise(1)
	return base.Mul(decimal.NewFromFloat(1 + delta)).Round(decimals)
}

func (p *Provider) Minutes(ctx context.Context, m domain.Market, code string, pages int) ([]domain.Minute, error) {
	base, err := p.price(ctx, m, code)
	if err != nil {
		return nil, err
	}
	now := p.clock()
	var out []domain.Minute
	for i := pages*marketdata.MinutePage - 1; i >= 0; i-- {
		t := now.Truncate(time.Minute).Add(-time.Duration(i) * time.Minute)
		end := t.Add(59 * time.Second)
		if i == 0 {
			end = now
		}
		o, c := synthetic(base, m, t), synthetic(base, m, end)
		high, low := o, o
		for at := t.Add(5 * time.Second); !at.After(end); at = at.Add(5 * time.Second) {
			price := synthetic(base, m, at)
			high, low = decimal.Max(high, price), decimal.Min(low, price)
		}
		vol := rand.NewPCG(uint64(t.Unix()), uint64(base.IntPart())).Uint64()%91 + 12
		out = append(out, domain.Minute{At: t, Open: o, Close: c, High: high, Low: low, Volume: decimal.NewFromInt(int64(end.Second()+1) * int64(vol))})
	}
	return out, nil
}

func (p *Provider) Trades(ctx context.Context, m domain.Market, code string, send func(domain.Trade) error) error {
	base, err := p.price(ctx, m, code)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		now := p.clock()
		if err := send(domain.Trade{At: now, Price: synthetic(base, m, now)}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
