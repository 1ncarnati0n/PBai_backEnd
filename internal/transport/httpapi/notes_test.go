package httpapi

import (
	"fmt"
	"testing"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

func TestNotes(t *testing.T) {
	base := newServer(t).URL + "/api/v1"
	p := call[app.PortfolioView](t, "GET", base+"/portfolio", "", 200)
	c := call[app.ChartView](t, "POST", base+"/charts/US/AAPL/bar-sets", "", 201)
	path := base + "/accounts/" + p.AccountID + "/notes"
	body := func(code, date string) string {
		return fmt.Sprintf(`{"snapshotId":%q,"barSetId":%q,"market":"US","code":%q,"reason":"확인 보류","condition":"","reviewDate":%q}`, p.SnapshotID, c.BarSetID, code, date)
	}
	post := func(path, body string, status int) { call[any](t, "POST", path, body, status) }
	payload := body("AAPL", "2027-02-01")
	post(base+"/accounts/other/notes", payload, 404)
	post(path, body("NVDA", "2027-02-01"), 422)
	post(path, body("AAPL", "2027-02-30"), 422)
	post(path, body("AAPL", ""), 422)
	post(path, payload, 204)
	type view struct{ Notes []domain.InvestmentNote }
	list := func() domain.InvestmentNote { return call[view](t, "GET", path, "", 200).Notes[0] }
	n := list()
	if n.BarSetID != c.BarSetID || n.SnapshotID != p.SnapshotID || n.Reviewed != nil || n.Code != "AAPL" {
		t.Fatal(n)
	}
	if len(call[view](t, "GET", base+"/accounts/other/notes", "", 200).Notes) != 0 {
		t.Fatal("cross account")
	}
	action := "/" + n.ID + "/review"
	post(base+"/accounts/other/notes"+action, "", 404)
	post(path+action, "", 204)
	r := list()
	post(path+action, "", 204)
	if r.Reviewed == nil || !r.Reviewed.Equal(*list().Reviewed) || r.Reason != n.Reason {
		t.Fatal(r)
	}
}
