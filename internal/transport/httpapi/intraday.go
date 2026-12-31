package httpapi

import (
	"context"
	"crypto/subtle"
	"net/http"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/danielgtaylor/huma/v2"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

type MinuteInput struct {
	SymbolInput
	Unit int `query:"unit" enum:"1,3,5,10,15,30,60,120,240" default:"1" doc:"Minutes in a candle"`
}

type MinuteOutput struct{ Body app.MinuteView }

func registerMinutes(api huma.API, d Deps) {
	huma.Register(api, huma.Operation{OperationID: "getMinutes", Method: "GET", Path: "/api/v1/minutes/{market}/{code}", Summary: "Recent unadjusted intraday candles, oldest first", Tags: []string{"charts"}}, func(ctx context.Context, in *MinuteInput) (*MinuteOutput, error) {
		v, err := d.Intraday.Minutes(ctx, domain.Market(in.Market), in.Code, in.Unit)
		if err != nil {
			return nil, problem(ctx, err)
		}
		return &MinuteOutput{Body: v}, nil
	})
}

// Browsers cannot send an Authorization header on an upgrade. Authenticate
// only this exact route with the first frame. Never put a token in the URL.
func withTrades(rest http.Handler, feed *app.Intraday, token string, origins []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/stream/trades" || r.Method != "GET" {
			rest.ServeHTTP(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if r.URL.RawQuery != "" || origin == "" || !slices.Contains(origins, origin) || token == "" {
			writeProblem(w, 403, "forbidden")
			return
		}
		// Origin was matched including the scheme and port above.
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(4096)
		var sub struct {
			Token, Code string
			Market      domain.Market
		}
		auth, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		err = wsjson.Read(auth, c, &sub)
		cancel()
		if err != nil || sub.Token == "" || subtle.ConstantTimeCompare([]byte(sub.Token), []byte(token)) != 1 {
			c.Close(websocket.StatusPolicyViolation, "authentication failed")
			return
		}
		ctx := c.CloseRead(r.Context())
		stream, stop := context.WithCancel(ctx)
		defer stop()
		go func() {
			ticker := time.NewTicker(25 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stream.Done():
					return
				case <-ticker.C:
					p, end := context.WithTimeout(stream, 5*time.Second)
					err := c.Ping(p)
					end()
					if err != nil {
						stop()
						return
					}
				}
			}
		}()
		if err := feed.Trades(stream, sub.Market, sub.Code, func(tr domain.Trade) error {
			write, done := context.WithTimeout(stream, 4*time.Second)
			defer done()
			return wsjson.Write(write, c, tr)
		}); err != nil && stream.Err() == nil {
			c.Close(websocket.StatusGoingAway, "stream unavailable")
		}
	})
}
