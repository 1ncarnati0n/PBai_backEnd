package app

import (
	"context"
	"errors"
	"strings"

	"github.com/1ncarnati0n/PBai_backEnd/internal/analytics"
)

// screenPage is how many listings one request reads.
const screenPage = 8

type ScreenRow struct {
	Security SecurityMatch      `json:"security"`
	Date     string             `json:"date"`
	Factors  *analytics.Factors `json:"factors,omitempty"`
	Note     string             `json:"note"`
}

type ScreenPage struct {
	Rows  []ScreenRow `json:"rows"`
	Total int         `json:"total"`
}

// Screen reads a small page on demand, sharing finished closes with the watchlist.
// When the provider refuses, the page ends before that listing, so the next offset
// tries it again; a page that would be empty returns the refusal instead.
func (s *Securities) Screen(ctx context.Context, charts *Charts, market, kind, query string, offset int) (ScreenPage, error) {
	page := ScreenPage{Rows: []ScreenRow{}}
	all, err := s.entries(ctx)
	if err != nil {
		return page, err
	}
	q := fold(query)
	stopped, failed := false, 0
	for _, e := range all {
		if market != "" && string(e.Market) != market || kind != "" && e.Kind != kind || !strings.Contains(e.Code, q) && !strings.Contains(e.name, q) {
			continue
		}
		page.Total++
		if page.Total <= offset || len(page.Rows) >= screenPage || stopped {
			continue
		}
		row := ScreenRow{Security: SecurityMatch{Market: e.Market, Code: e.Code, Name: e.Name, Exchange: e.Exchange, Kind: e.Kind}}
		v, err := charts.Recent(ctx, e.Market, e.Code)
		if ctx.Err() != nil {
			return page, ctx.Err()
		}
		if refused(err) {
			if len(page.Rows) == 0 {
				return page, err
			}
			stopped = true
			continue
		}
		if err != nil {
			row.Note = "종가 조회 실패"
			if errors.Is(err, ErrUpstream) {
				// One listing can be broken for good; a whole page of them is an outage.
				if failed++; failed == screenPage {
					return page, err
				}
			}
		} else if len(v.Closes) < 61 {
			row.Note = "종가 61개 미만"
		} else {
			line := make([]analytics.Close, 61)
			for i, x := range v.Closes[len(v.Closes)-61:] {
				line[i].Price = x
			}
			if f := analytics.Screen([][]analytics.Close{line}, false); len(f) > 0 {
				row.Factors = &f[0]
				row.Date = v.To
			} else {
				row.Note = "종가 확인 필요"
			}
		}
		page.Rows = append(page.Rows, row)
	}
	return page, nil
}

// refused tells failures that every other listing would meet too.
func refused(err error) bool {
	var limited *RateLimitError
	return errors.As(err, &limited) || errors.Is(err, ErrUpstreamCredentials) || errors.Is(err, ErrUpstreamForbidden) || errors.Is(err, ErrUnavailable)
}
