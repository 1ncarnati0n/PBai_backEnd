package app

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

type batchStub struct {
	marketdata.Feed
	starts chan []string
}

func (b *batchStub) TradesBatch(ctx context.Context, m domain.Market, codes []string, publish func(string, domain.Trade) error) error {
	b.starts <- codes
	for _, code := range codes {
		price := decimal.NewFromInt(10)
		if code == "NVDA" {
			price = decimal.NewFromInt(20)
		}
		if err := publish(code, domain.Trade{At: time.Now(), Price: price}); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestShareAndResubscribe(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
	defer stop()
	feed := &batchStub{starts: make(chan []string, 5)}
	s := &Intraday{Feed: feed}
	subscribe := func(code string) (chan int64, context.CancelFunc) {
		sub, cancel := context.WithCancel(ctx)
		ticks := make(chan int64, 5)
		go func() {
			_ = s.Trades(sub, domain.MarketUS, code, func(t domain.Trade) error { ticks <- t.Price.IntPart(); return nil })
		}()
		return ticks, cancel
	}
	want := func(ch chan int64, v int64) {
		t.Helper()
		select {
		case got := <-ch:
			if got != v {
				t.Fatal(got, v)
			}
		case <-ctx.Done():
			t.Fatal("missing tick")
		}
	}
	a, _ := subscribe("AAPL")
	want(a, 10)
	b, _ := subscribe("AAPL")
	n, closeN := subscribe("NVDA")
	want(n, 20)
	want(a, 10)
	want(b, 10)
	closeN()
	want(a, 10)
	want(b, 10)
	for _, size := range []int{1, 2, 1} {
		if codes := <-feed.starts; len(codes) != size {
			t.Fatal(codes)
		}
	}
}

func TestMissingCaptureDays(t *testing.T) {
	today := time.Date(2026, 12, 28, 16, 0, 0, 0, time.UTC)
	var s = DailyCaptureStatus{Enabled: true}
	s.WithHistory([]CaptureRun{{At: today.AddDate(0, 0, -2), State: "failed"}, {At: today.AddDate(0, 0, -4)}}, today)
	if s.Last.State != "failed" || len(s.Missing) != 2 || s.Missing[0] != "2026-12-28" || s.Missing[1] != "2026-12-26" {
		t.Fatal(s)
	}
}
