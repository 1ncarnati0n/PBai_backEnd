package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestGroupMinutes(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	bar := func(when string, o, h, l, c, v int64) Minute {
		d := decimal.NewFromInt
		return Minute{At: at(when), Open: d(o), High: d(h), Low: d(l), Close: d(c), Volume: d(v)}
	}
	zone, _ := MarketKR.Zone()
	bars := []Minute{
		bar("2026-12-30T00:02:00Z", 1, 1, 1, 1, 1), // 09:02 in Seoul, inside a candle
		bar("2026-12-30T00:03:00Z", 10, 12, 9, 11, 5),
		bar("2026-12-30T00:05:00Z", 11, 15, 8, 14, 2), // nothing traded at 09:04
		bar("2026-12-30T00:06:00Z", 14, 14, 13, 13, 1),
	}
	got := GroupMinutes(bars, 3, zone)
	if len(got) != 2 || !got[0].At.Equal(at("2026-12-30T00:03:00Z")) || !got[1].At.Equal(at("2026-12-30T00:06:00Z")) {
		t.Fatalf("%+v", got)
	}
	if b := got[0]; b.Open.String() != "10" || b.High.String() != "15" || b.Low.String() != "8" || b.Close.String() != "14" || b.Volume.String() != "7" {
		t.Errorf("joined = %+v", b)
	}
	// By the clock of the market: 09:02 in Seoul belongs to the four hours from 08:00.
	if got = GroupMinutes(bars, 240, zone); len(got) != 1 || !got[0].At.Equal(at("2026-12-29T23:00:00Z")) || got[0].Volume.String() != "9" {
		t.Errorf("%+v", got)
	}
	if bars[1].High.String() != "12" || len(GroupMinutes(bars, 1, zone)) != 4 {
		t.Error("the candles given were changed")
	}
}
