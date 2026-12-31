package kis

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestPrivateCacheAndMinuteRequest(t *testing.T) {
	dir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/oauth2/tokenP":
			if req.Method != "POST" {
				t.Error("method")
			}
			w.Write([]byte(`{"access_token":"example","access_token_token_expired":"2099-12-25 18:00:00"}`))
		case "/uapi/domestic-stock/v1/quotations/inquire-time-itemchartprice":
			if req.Method != "GET" || req.Header.Get("Authorization") != "Bearer example" || req.Header.Get("tr_id") != "FHKST03010200" || req.URL.Query().Get("FID_INPUT_ISCD") != "005930" {
				t.Error("minute quote")
			}
			w.Write([]byte(`{"rt_cd":"0","output2":[{"stck_bsop_date":"20261123","stck_cntg_hour":"091200","stck_prpr":"30","stck_oprc":"29","stck_hgpr":"31","stck_lwpr":"28","cntg_vol":"124"}]}`))
		default:
			t.Error("unknown path")
		}
	}))
	defer server.Close()
	r := New("test", "secret", dir)
	r.base = server.URL
	if _, err := r.Minutes(t.Context(), domain.MarketKR, "005930", 1); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Stat(r.cache); err != nil || f.Mode().Perm() != 0600 {
		t.Fatal("private cache required")
	}
	cached := New("test", "secret", dir)
	cached.base = "invalid"
	if token, err := cached.access(t.Context()); err != nil || token != "example" {
		t.Fatal("token not reused")
	}
}
