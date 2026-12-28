package app

import (
	"context"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

type Intraday struct {
	Feed   marketdata.Feed
	KIS    marketdata.MinuteReader
	Source string
	reads  singleflight.Group
}

type MinuteView struct {
	Market   domain.Market   `json:"market" enum:"KR,US"`
	Code     string          `json:"code"`
	Provider string          `json:"provider" enum:"mock,toss,kis"`
	Bars     []domain.Minute `json:"bars"`
	AsOf     time.Time       `json:"asOf"`
}

var symbolPattern = regexp.MustCompile(`^[A-Z0-9.-]{1,16}$`)

func validSymbol(m domain.Market, code string) bool {
	return (m == domain.MarketUS || m == domain.MarketKR) && symbolPattern.MatchString(code)
}

func (s *Intraday) Minutes(ctx context.Context, m domain.Market, code string) (MinuteView, error) {
	code = strings.ToUpper(code)
	if !validSymbol(m, code) {
		return MinuteView{}, ErrInvalid
	}
	if s == nil || s.Feed == nil {
		return MinuteView{}, ErrUnavailable
	}
	ch := s.reads.DoChan(string(m)+":"+code, func() (any, error) {
		read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
		defer cancel()
		v := MinuteView{Market: m, Code: code, Provider: "toss", AsOf: time.Now().UTC()}
		if s.Source == "mock" {
			v.Provider = "mock"
		}
		var err error
		v.Bars, err = s.Feed.Minutes(read, m, code)
		if err != nil && m == domain.MarketKR && s.KIS != nil && s.Source == "live" {
			v.Bars, err = s.KIS.Minutes(read, m, code)
			v.Provider = "kis"
		}
		if err != nil {
			return nil, err
		}
		return v, marketdata.CheckMinutes(v.Bars)
	})
	select {
	case <-ctx.Done():
		return MinuteView{}, ctx.Err()
	case r := <-ch:
		if r.Err != nil {
			return MinuteView{}, r.Err
		}
		return r.Val.(MinuteView), nil
	}
}

func (s *Intraday) Trades(ctx context.Context, m domain.Market, code string, send func(domain.Trade) error) error {
	if !validSymbol(m, code) {
		return ErrInvalid
	}
	if s == nil || s.Feed == nil {
		return ErrUnavailable
	}
	var last time.Time
	return s.Feed.Trades(ctx, m, code, func(t domain.Trade) error {
		if t.At.Before(last) || !t.Price.IsPositive() {
			return nil
		}
		last = t.At
		return send(t)
	})
}
