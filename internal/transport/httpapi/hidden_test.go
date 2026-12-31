package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
)

func TestHideAndCountAgain(t *testing.T) {
	srv := newServer(t)
	auth := "Bearer " + token
	read := func() (v app.PortfolioView) {
		t.Helper()
		if err := json.NewDecoder(do(t, "GET", srv.URL+"/api/v1/portfolio", auth, "").Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := read()
	hidden := srv.URL + "/api/v1/accounts/" + v.AccountID + "/hidden/"
	for _, c := range []struct {
		method, share string
		status, left  int
	}{
		{"PUT", "US/nvda", 204, 1},
		{"PUT", "US/NVDA", 204, 1}, // twice is once
		{"PUT", "US/TSLA", 422, 1},
		{"DELETE", "KR/005930", 404, 1},
		{"DELETE", "US/NVDA", 204, 0},
	} {
		if res := do(t, c.method, hidden+c.share, auth, ""); res.StatusCode != c.status {
			t.Errorf("%s %s = %d, want %d", c.method, c.share, res.StatusCode, c.status)
		}
		if n := len(read().Hidden.Holdings); n != c.left {
			t.Errorf("after %s %s: %d hidden, want %d", c.method, c.share, n, c.left)
		}
	}
}
