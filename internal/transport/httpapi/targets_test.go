package httpapi

import (
	"testing"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
)

func TestTargetsOverHTTP(t *testing.T) {
	srv := newServer(t)
	acc := call[app.PortfolioView](t, "GET", srv.URL+"/api/v1/portfolio", "", 200).AccountID
	url := srv.URL + "/api/v1/accounts/" + acc + "/targets"
	if v := call[app.TargetsView](t, "GET", url, "", 200); v.Version != 0 || v.Lines == nil {
		t.Errorf("before a save: %+v", v)
	}
	body := `{"baseVersion":0,"confirmed":false,"targets":{"bandPct":"5","lines":[{"id":"sp500","pct":"60"},{"id":"cash","pct":"40"}]}}`
	if v := call[app.TargetsView](t, "PUT", url, body, 200); v.Version != 1 || len(v.Lines) < 3 {
		t.Errorf("saved: %+v", v)
	}
	call[struct{}](t, "PUT", url, body, 409)
	if v := call[app.ContributionView](t, "GET", url+"/contribution?amountKrw=1000000", "", 200); v.Source != "deposit" || v.Contribution == nil || len(v.Contribution.Buys) != 1 {
		t.Errorf("contribution: %+v", v)
	}
	call[struct{}](t, "GET", url+"/contribution?amountKrw=-5", "", 422)
	call[struct{}](t, "GET", url+"/contribution", "", 422)
	call[struct{}](t, "GET", srv.URL+"/api/v1/accounts/none/targets", "", 404)
}

func TestRebalanceOverHTTP(t *testing.T) {
	srv := newServer(t)
	p := call[app.PortfolioView](t, "GET", srv.URL+"/api/v1/portfolio", "", 200)
	u := srv.URL + "/api/v1/accounts/" + p.AccountID + "/targets"
	call[app.TargetsView](t, "PUT", u, `{"baseVersion":0,"confirmed":false,"targets":{"bandPct":"5","lines":[{"id":"sp500","pct":"60"},{"id":"cash","pct":"40"}]}}`, 200)
	body := `{"snapshotId":"` + p.SnapshotID + `","version":1,"costs":{"feePct":"0.1","sellTaxPct":"0.2"}}`
	v := call[app.RebalanceView](t, "POST", u+"/preview", body, 200)
	if v.Plan == nil || len(v.Plan.Trades) == 0 || !v.Plan.TaxKRW.IsPositive() || v.Plan.CashAfterKRW.IsNegative() {
		t.Fatal(v)
	}
	call[any](t, "POST", u+"/preview", `{"snapshotId":"stale","version":1,"costs":{"feePct":"0","sellTaxPct":"0"}}`, 409)
	call[any](t, "POST", u+"/preview", `{"snapshotId":"stale","version":1,"costs":{"feePct":"-1","sellTaxPct":"0"}}`, 422)
	call[any](t, "PUT", srv.URL+"/api/v1/watchlist/US/SPY", "", 200)
	scenario := `{"snapshotId":"` + p.SnapshotID + `","version":1,"costs":{"feePct":"0.1","sellTaxPct":"0.2"},"scenario":{"depositKrw":"20000000","candidate":"US:SPY","onlyDeposit":true}}`
	v = call[app.RebalanceView](t, "POST", u+"/preview", scenario, 200)
	if v.Plan == nil || len(v.Plan.Trades) != 1 || v.Plan.Trades[0].Code != "SPY" || v.Plan.Trades[0].Side != "buy" || v.Plan.CashAfterKRW.LessThan(*p.TotalCashKRW) {
		t.Fatal(v.Plan)
	}
	call[any](t, "DELETE", srv.URL+"/api/v1/watchlist/US/SPY", "", 200)
	call[any](t, "POST", u+"/preview", scenario, 422)
	if got := call[app.TargetsView](t, "GET", u, "", 200); got.Version != 1 {
		t.Fatal(got)
	}
}
