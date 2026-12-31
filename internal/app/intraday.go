package app

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

type Intraday struct {
	streams tradeStreams
	Feed    marketdata.Feed
	KIS     marketdata.MinuteReader
	Source  string
	reads   singleflight.Group
	mu      sync.Mutex
	kept    map[string][]domain.Minute // of the feed, so that a refresh reads only the newest page
}

type MinuteView struct {
	Market   domain.Market   `json:"market" enum:"KR,US"`
	Code     string          `json:"code"`
	Provider string          `json:"provider" enum:"mock,toss,kis"`
	Unit     int             `json:"unit" doc:"Minutes in a candle"`
	Bars     []domain.Minute `json:"bars"`
	AsOf     time.Time       `json:"asOf"`
}

var symbolPattern = regexp.MustCompile(`^[A-Z0-9.-]{1,16}$`)

func validSymbol(m domain.Market, code string) bool {
	return (m == domain.MarketUS || m == domain.MarketKR) && symbolPattern.MatchString(code)
}

func (s *Intraday) Minutes(ctx context.Context, m domain.Market, code string, unit int) (MinuteView, error) {
	code = strings.ToUpper(code)
	if !validSymbol(m, code) || !slices.Contains(domain.MinuteUnits, unit) {
		return MinuteView{}, ErrInvalid
	}
	if s == nil || s.Feed == nil {
		return MinuteView{}, ErrUnavailable
	}
	ch := s.reads.DoChan(fmt.Sprintf("%s:%s:%d", m, code, unit), func() (any, error) {
		read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer cancel()
		v := MinuteView{Market: m, Code: code, Unit: unit, Provider: "toss", AsOf: time.Now().UTC()}
		if s.Source == "mock" {
			v.Provider = "mock"
		}
		zone, err := m.Zone()
		if err != nil {
			return nil, err
		}
		v.Bars, err = s.minutes(read, m, code, min(unit, marketdata.MaxMinutes/marketdata.MinutePage))
		if err != nil && m == domain.MarketKR && s.KIS != nil && s.Source == "live" {
			v.Bars, err = s.KIS.Minutes(read, m, code, 1)
			v.Provider = "kis"
		}
		if err != nil {
			return nil, err
		}
		if err := marketdata.CheckMinutes(v.Bars); err != nil {
			return nil, err
		}
		v.Bars = domain.GroupMinutes(v.Bars, unit, zone)
		return v, nil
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

// minutes gives the newest pages of one-minute candles. Those read before are not asked for again,
// unless more has happened since than the newest page tells.
func (s *Intraday) minutes(ctx context.Context, m domain.Market, code string, pages int) ([]domain.Minute, error) {
	const symbols = 8 // the charts of a moment, about a megabyte each
	key, most := string(m)+":"+code, pages*marketdata.MinutePage
	s.mu.Lock()
	old := s.kept[key]
	s.mu.Unlock()

	read := pages
	if len(old) >= most {
		read = 1
	}
	bars, err := s.Feed.Minutes(ctx, m, code, read)
	if err == nil && read < pages && len(bars) > 0 {
		// The last one kept may have been unfinished, so the page has to hold it again.
		if at := slices.IndexFunc(old, func(b domain.Minute) bool { return !b.At.Before(bars[0].At) }); at >= 0 {
			bars = slices.Concat(old[:at], bars)
		} else {
			bars, err = s.Feed.Minutes(ctx, m, code, pages)
		}
	}
	if err != nil {
		return nil, err
	}
	if len(bars) >= len(old) || read > 1 {
		s.mu.Lock()
		if _, ok := s.kept[key]; s.kept == nil || !ok && len(s.kept) >= symbols {
			s.kept = map[string][]domain.Minute{}
		}
		s.kept[key] = bars[max(0, len(bars)-marketdata.MaxMinutes):]
		s.mu.Unlock()
	}
	return bars[max(0, len(bars)-most):], nil
}
