package toss

import (
	"testing"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestTradeEnvelope(t *testing.T) {
	msg := []byte(`{"type":"message","topic":"trade:us:AAPL","data":{"timestamp":"2026-11-20T09:00:05Z","currency":"USD","price":"227.45"}}`)
	if tr, err := parseTrade(msg, "trade:us:AAPL", domain.USD); err != nil || tr == nil || tr.Price.String() != "227.45" {
		t.Fatal(tr, err)
	}
	if _, err := parseTrade(msg, "trade:us:NVDA", domain.USD); err == nil {
		t.Fatal("wrong symbol")
	}
	if _, err := parseTrade(msg, "trade:us:AAPL", domain.KRW); err == nil {
		t.Fatal("wrong currency")
	}
}

func TestRawAndMinutes(t *testing.T) {
	f, p := start(t)
	const path = "/api/v1/candles?adjusted=false&count=200&interval="
	f.replies[path+"1d&symbol=005930"] = pageJSON("null", candleJSON("2026-02-11T00:00:00+09:00", "101", "KRW"))
	s, err := p.RawBars(t.Context(), domain.MarketKR, "005930", 1)
	if err != nil || s.Adjusted || len(s.Bars) != 1 {
		t.Fatal(s, err)
	}
	f.replies[path+"1m&symbol=005930"] = pageJSON("2026-02-11T09:01:00+09:00", candleJSON("2026-02-11T09:02:00+09:00", "100", "KRW")+","+candleJSON("2026-02-11T09:01:00+09:00", "101", "KRW"))
	bars, err := p.Minutes(t.Context(), domain.MarketKR, "005930", 1)
	// Stamped 09:01, when it ended.
	if err != nil || len(bars) != 2 || bars[0].At.Minute() != 0 || bars[1].Close.String() != "100" {
		t.Fatal(bars, err)
	}
	f.replies["/api/v1/candles?adjusted=false&before=2026-02-11T09%3A01%3A00%2B09%3A00&count=200&interval=1m&symbol=005930"] = pageJSON("null", candleJSON("2026-02-11T09:00:00+09:00", "99", "KRW"))
	if bars, err = p.Minutes(t.Context(), domain.MarketKR, "005930", 5); err != nil || len(bars) != 3 || bars[0].Close.String() != "99" {
		t.Fatal(bars, err)
	}
}
