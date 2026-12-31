// Package kis reads KRX minute candles only. It never accepts account numbers.
package kis

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

func (r *Reader) Minutes(ctx context.Context, m domain.Market, code string, _ int) ([]domain.Minute, error) {
	if m != domain.MarketKR {
		return nil, marketdata.ErrUnknownSymbol
	}
	token, err := r.access(ctx)
	if err != nil {
		return nil, err
	}
	zone, _ := m.Zone()
	q := url.Values{"FID_COND_MRKT_DIV_CODE": {"J"}, "FID_INPUT_ISCD": {code}, "FID_INPUT_HOUR_1": {time.Now().In(zone).Format("150405")}, "FID_PW_DATA_INCU_YN": {"N"}, "FID_ETC_CLS_CODE": {""}}
	req, err := http.NewRequestWithContext(ctx, "GET", r.base+"/uapi/domestic-stock/v1/quotations/inquire-time-itemchartprice?"+q.Encode(), nil)
	if err != nil {
		return nil, marketdata.ErrUpstream
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("appkey", r.key)
	req.Header.Set("appsecret", r.secret)
	req.Header.Set("tr_id", "FHKST03010200")
	req.Header.Set("custtype", "P")
	res, err := r.client.Do(req)
	if err != nil {
		return nil, marketdata.ErrUpstream
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, marketdata.ErrUpstream
	}
	return decode(io.LimitReader(res.Body, 1<<20))
}

func decode(src io.Reader) ([]domain.Minute, error) {
	var data struct {
		Status  string `json:"rt_cd"`
		Output2 []map[string]string
	}
	if json.NewDecoder(src).Decode(&data) != nil || data.Status != "0" {
		return nil, marketdata.ErrUpstream
	}
	zone, _ := domain.MarketKR.Zone()
	var out []domain.Minute
	for _, r := range data.Output2 {
		at, err := time.ParseInLocation("20060102150405", r["stck_bsop_date"]+r["stck_cntg_hour"], zone)
		if err != nil {
			return nil, marketdata.ErrUpstream
		}
		b := domain.Minute{At: at.UTC()}
		for key, d := range map[string]*decimal.Decimal{"stck_prpr": &b.Close, "stck_oprc": &b.Open, "stck_hgpr": &b.High, "stck_lwpr": &b.Low, "cntg_vol": &b.Volume} {
			*d, err = decimal.NewFromString(r[key])
			if err != nil {
				return nil, marketdata.ErrUpstream
			}
		}
		out = append(out, b)
	}
	slices.Reverse(out)
	return out, marketdata.CheckMinutes(out)
}
