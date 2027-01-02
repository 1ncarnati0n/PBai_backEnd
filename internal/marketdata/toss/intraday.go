package toss

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

func (p *Provider) Minutes(ctx context.Context, m domain.Market, code string, pages int) ([]domain.Minute, error) {
	q := url.Values{"symbol": {code}, "interval": {"1m"}, "count": {strconv.Itoa(marketdata.MinutePage)}, "adjusted": {"false"}}
	var out []domain.Minute // newest first, as Toss sends them
	for range pages {
		var page struct {
			Candles []candle `json:"candles"`
			Next    *string  `json:"nextBefore"`
		}
		if err := p.get(ctx, "/api/v1/candles?"+q.Encode(), "", &page); err != nil {
			return nil, err
		}
		for _, c := range page.Candles {
			if c.Currency != m.Currency() || c.Open == nil || c.High == nil || c.Low == nil || c.Close == nil || c.Volume == nil {
				return nil, marketdata.ErrUpstream
			}
			// Toss stamps a minute with its end.
			out = append(out, domain.Minute{At: c.Time.Add(-time.Minute).UTC(), Open: *c.Open, High: *c.High, Low: *c.Low, Close: *c.Close, Volume: *c.Volume})
		}
		if page.Next == nil || len(page.Candles) == 0 {
			break
		}
		q.Set("before", *page.Next)
	}
	slices.Reverse(out)
	// CheckMinutes also catches pages that overlap or do not move back.
	return out, marketdata.CheckMinutes(out)
}

// The broker's trade stream is lossy. Never reconstruct volume by summing its frames.
func (p *Provider) Trades(ctx context.Context, m domain.Market, code string, send func(domain.Trade) error) error {
	return p.TradesBatch(ctx, m, []string{code}, func(_ string, t domain.Trade) error { return send(t) })
}

func (p *Provider) TradesBatch(ctx context.Context, m domain.Market, codes []string, send func(string, domain.Trade) error) error {
	token, err := p.accessToken(ctx)
	if err != nil {
		return err
	}
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, res, err := websocket.Dial(dial, "wss://openapi-ws.tossinvest.com/ws/v1", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		if res != nil && res.StatusCode == 401 {
			p.drop(token)
		}
		return marketdata.ErrUpstream
	}
	defer conn.CloseNow()
	channel := "trade:" + strings.ToLower(string(m))
	if err := wsjson.Write(dial, conn, []any{map[string]string{"id": "chart"}, map[string]any{"type": channel, "codes": codes}}); err != nil {
		return err
	}
	stream, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		t := time.NewTicker(45 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stream.Done():
				return
			case <-t.C:
				c, done := context.WithTimeout(stream, 5*time.Second)
				err := conn.Write(c, websocket.MessageText, []byte("PING"))
				done()
				if err != nil {
					stop()
					return
				}
			}
		}
	}()
	for {
		read, end := context.WithTimeout(stream, 90*time.Second)
		_, raw, err := conn.Read(read)
		end()
		if err != nil {
			return err
		}
		var frame struct{ Topic string }
		if json.Unmarshal(raw, &frame) != nil {
			return marketdata.ErrUpstream
		}
		code := strings.TrimPrefix(frame.Topic, channel+":")
		tr, err := parseTrade(raw, channel+":"+code, m.Currency())
		if err != nil {
			if err == marketdata.ErrCredentials {
				p.drop(token)
			}
			return err
		}
		if tr != nil {
			if !slices.Contains(codes, code) {
				return marketdata.ErrUpstream
			}
			if err = send(code, *tr); err != nil {
				return err
			}
		}
	}
}

func parseTrade(raw []byte, topic string, currency domain.Currency) (*domain.Trade, error) {
	var msg struct {
		Type, Topic string
		Rejected    []json.RawMessage
		Error       struct{ Code string }
		Data        struct {
			Price     decimal.Decimal
			Timestamp time.Time
			Currency  domain.Currency
		}
	}
	if json.Unmarshal(raw, &msg) != nil {
		return nil, marketdata.ErrUpstream
	}
	switch msg.Type {
	case "subscriptions":
		if len(msg.Rejected) > 0 {
			return nil, marketdata.ErrUnknownSymbol
		}
	case "error":
		if msg.Error.Code == "auth-revoked" {
			return nil, marketdata.ErrCredentials
		}
		return nil, marketdata.ErrUpstream
	case "message":
		if msg.Topic != topic || msg.Data.Currency != currency || msg.Data.Timestamp.IsZero() || !msg.Data.Price.IsPositive() {
			return nil, marketdata.ErrUpstream
		}
		return &domain.Trade{At: msg.Data.Timestamp.UTC(), Price: msg.Data.Price}, nil
	}
	return nil, nil
}
