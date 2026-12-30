package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestMinuteAndStreamAuth(t *testing.T) {
	srv := newServer(t)
	v := call[app.MinuteView](t, "GET", srv.URL+"/api/v1/minutes/US/AAPL", "", 200)
	if len(v.Bars) != 120 || v.Provider != "mock" {
		t.Fatal(len(v.Bars))
	}
	url := "ws" + srv.URL[4:] + "/api/v1/stream/trades"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, o := range []string{"", "https://elsewhere.example", origin} {
		opts := &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {o}}}
		if o != origin {
			_, res, err := websocket.Dial(ctx, url, opts)
			if err == nil || res == nil || res.StatusCode != 403 {
				t.Fatal("unsafe origin")
			}
			continue
		}
		for _, key := range []string{"bad", token} {
			conn, _, err := websocket.Dial(ctx, url, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if err = wsjson.Write(ctx, conn, map[string]string{"token": key, "market": "US", "code": "AAPL"}); err != nil {
				t.Fatal(err)
			}
			var tr domain.Trade
			err = wsjson.Read(ctx, conn, &tr)
			if key != token {
				if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
					t.Fatal(err)
				}
			} else if err != nil || !tr.Price.IsPositive() {
				t.Fatal(err)
			}
		}
	}
}
