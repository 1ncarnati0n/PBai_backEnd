package kis

import (
	"strings"
	"testing"
)

func TestKoreanTime(t *testing.T) {
	raw := `{"rt_cd":"0","output2":[{"stck_bsop_date":"20261123","stck_cntg_hour":"091200","stck_prpr":"30","stck_oprc":"29","stck_hgpr":"31","stck_lwpr":"28","cntg_vol":"124"}]}`
	b, err := decode(strings.NewReader(raw))
	if err != nil || len(b) != 1 || b[0].At.Hour() != 0 || b[0].At.Minute() != 12 {
		t.Fatal(b, err)
	}
	if _, err = decode(strings.NewReader(strings.Replace(raw, "31", "27", 1))); err == nil {
		t.Fatal("impossible price")
	}
}
