package app

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

// Brokers supporting multi-symbol subscriptions share one upstream per market.
// Other feeds share one stream per instrument. Consumers never block each other.
type batchFeed interface {
	TradesBatch(context.Context, domain.Market, []string, func(string, domain.Trade) error) error
}
type tradeStreams struct {
	sync.Mutex
	groups map[string]*tradeGroup
}
type tradeGroup struct {
	listeners map[string]map[chan domain.Trade]bool
	cancel    context.CancelFunc
}

func (s *Intraday) Trades(ctx context.Context, m domain.Market, code string, send func(domain.Trade) error) error {
	if !validSymbol(m, code) {
		return ErrInvalid
	}
	if s == nil || s.Feed == nil {
		return ErrUnavailable
	}
	batch, multi := s.Feed.(batchFeed)
	key := string(m)
	if !multi {
		key += ":" + code
	}
	h := &s.streams
	ch := make(chan domain.Trade, 1)
	h.Lock()
	if h.groups == nil {
		h.groups = map[string]*tradeGroup{}
	}
	g := h.groups[key]
	if g == nil {
		g = &tradeGroup{listeners: map[string]map[chan domain.Trade]bool{}}
		h.groups[key] = g
	}
	// Called with the lock held only when the set of symbols changes.
	restart := func() {
		if g.cancel != nil {
			g.cancel()
		}
		if len(g.listeners) == 0 {
			delete(h.groups, key)
			return
		}
		upstream, cancel := context.WithCancel(context.Background())
		g.cancel = cancel
		codes := slices.Sorted(maps.Keys(g.listeners))
		go func() {
			defer cancel()
			publish := func(symbol string, t domain.Trade) error {
				h.Lock()
				defer h.Unlock()
				if upstream.Err() != nil {
					return upstream.Err()
				}
				if t.At.IsZero() || !t.Price.IsPositive() {
					return nil
				}
				for c := range g.listeners[symbol] {
					// Keep only the newest quote for a slow browser. Never derive bars from ticks.
					select {
					case c <- t:
					default:
						select {
						case <-c:
						default:
						}
						c <- t
					}
				}
				return nil
			}
			if multi {
				// Coalesce panels restored together before dialing.
				select {
				case <-time.After(100 * time.Millisecond):
				case <-upstream.Done():
					return
				}
				_ = batch.TradesBatch(upstream, m, codes, publish)
			} else {
				_ = s.Feed.Trades(upstream, m, code, func(t domain.Trade) error { return publish(code, t) })
			}
			h.Lock()
			defer h.Unlock()
			if upstream.Err() != nil {
				return
			}
			// Closing each browser socket triggers its existing bounded reconnect.
			delete(h.groups, key)
			for _, subs := range g.listeners {
				for c := range subs {
					close(c)
				}
			}
		}()
	}
	if g.listeners[code] == nil {
		g.listeners[code] = map[chan domain.Trade]bool{ch: true}
		restart()
	} else {
		g.listeners[code][ch] = true
	}
	h.Unlock()
	defer func() {
		h.Lock()
		defer h.Unlock()
		if h.groups[key] != g {
			return
		}
		delete(g.listeners[code], ch)
		if len(g.listeners[code]) == 0 {
			delete(g.listeners, code)
			restart()
		}
	}()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case t, ok := <-ch:
			if !ok {
				return marketdata.ErrUpstream
			}
			if t.At.Before(last) {
				continue
			}
			last = t.At
			if err := send(t); err != nil {
				return err
			}
		}
	}
}
