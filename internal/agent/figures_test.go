package agent

import (
	"strings"
	"testing"
)

func show(answer []Segment) string {
	var b strings.Builder
	for _, s := range answer {
		switch s.Kind {
		case "text":
			b.WriteString(s.Text)
		case "removed":
			b.WriteString("<빠짐>")
		case "withheld":
			b.WriteString("<보류>")
		default:
			b.WriteString("<" + s.Kind + " " + s.Text + ">")
		}
	}
	return b.String()
}

func TestCheckRemovesFiguresWithoutEvidence(t *testing.T) {
	f := newFacts()
	f.add(Fact{Label: "현금 비중", Value: "12.5%"})
	f.add(Fact{Label: "총자산", Value: "1,234,567원", Amount: true})
	f.allow("20% 떨어지면 KODEX 200선물2배는?")
	for in, want := range map[string]string{
		"현금은 [[F1]]이고 총자산은 [[F2]]입니다.":     "현금은 <fact 12.5%>이고 총자산은 <fact 1,234,567원>입니다.",
		"[[F1]]% · [[ F2 ]]원":              "<fact 12.5%> · <fact 1,234,567원>",
		"총자산은 1,234,567원입니다":               "총자산은 <빠짐>입니다",
		"약 123만 4,567원, 1억 2천만 원, ₩5000":   "약 <빠짐>, <빠짐>, <빠짐>",
		"$1,200 또는 300달러, 50 USD":          "<빠짐> 또는 <빠짐>, <빠짐>",
		"삼천만 원쯤, 약 십만원, 수백만 원, 몇만 원":       "<빠짐>쯤, 약 <빠짐>, 수<빠짐>, 몇<빠짐>",
		"１２３만원과 12345":                     "<빠짐>과 <빠짐>",
		"13%와 −5 퍼센트, 2.5배, 3%p, 십 퍼센트":    "<빠짐>와 <빠짐>, <빠짐>, <빠짐>, <빠짐>",
		"20% 떨어지면, 20 퍼센트":                 "20% 떨어지면, 20 퍼센트",
		"[[예:10%]] 떨어진다면 [[F9]] [[x]]":     "<example 10%> 떨어진다면 <빠짐> <빠짐>",
		"하지만 원칙은 두고, 만일 원하면 이 일이 원래대로":     "하지만 원칙은 두고, 만일 원하면 이 일이 원래대로",
		"2 백테스트, 3 조건, 2 엔비디아, 4 배당":       "2 백테스트, 3 조건, 2 엔비디아, 4 배당",
		"98,765 백테스트":                      "<빠짐>테스트",
		"만 원 단위, 1,000원 단위, 100만원 단위로":     "만 원 단위, 1,000원 단위, 100만원 단위로",
		"3,900만 원 단위, 삼천만 원 단위, 만 원짜리":     "<빠짐> 단위, <빠짐> 단위, <빠짐>짜리",
		"2026-12-24에 3개월, S&P 500, 12월 5일": "2026-12-24에 3개월, S&P 500, 12월 5일",
	} {
		got, removed := f.check(in)
		if show(got) != want || (len(removed) > 0) != strings.Contains(want, "<빠짐>") {
			t.Errorf("%s\n got %s\nwant %s", in, show(got), want)
		}
	}
}

func TestCleanHidesAmountsAndIdentity(t *testing.T) {
	f := newFacts()
	got := f.clean("홍길동입니다. 계좌 123-45-678901, 010-1234-5678, a.b@c.kr. 2026-12-01에 3,000만 원 넣고 1500000 더 넣으면 20%가 되나요? [[F1]] 하지만 원칙은?", "홍길동")
	want := "(이름)입니다. 계좌 (가린 정보), (가린 정보), (가린 정보) 2026-12-01에 [[F1]] 넣고 [[F2]] 더 넣으면 20%가 되나요? [F1] 하지만 원칙은?"
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	if x, _ := f.get("F1"); x.Value != "3,000만 원" || !x.Amount {
		t.Errorf("%+v", x)
	}
	if a, removed := f.check("[[F1]]은 20%입니다"); len(removed) != 0 || show(a) != "<fact 3,000만 원>은 20%입니다" {
		t.Errorf("%s %v", show(a), removed)
	}
}

// A unit to round to is no amount; hidden, it made the question unreadable.
func TestCleanKeepsRoundingUnits(t *testing.T) {
	if got := newFacts().clean("총자산을 만 원 단위로, 500만 원 단위로 말해 주세요", ""); got != "총자산을 만 원 단위로, [[F1]] 단위로 말해 주세요" {
		t.Error(got)
	}
}

func TestQuoteHidesAmounts(t *testing.T) {
	f := newFacts()
	if got := f.quote(Fact{Label: "알림", Source: "알림"}, "위험자산 72.5%가 상한 60%를 넘었습니다. 2,500,000원만큼 많습니다"); got != "위험자산 [[F1]](= 72.5%)가 상한 [[F2]](= 60%)를 넘었습니다. [[F3]]만큼 많습니다" {
		t.Error(got)
	}
}

// A citation that differs from the fact in period, unit or sign takes its whole sentence with it.
func TestCitationMustMatchTheFact(t *testing.T) {
	f := newFacts()
	f.add(Fact{Label: "기간 전체 수익률", Value: "12.5%", Period: "2024-03-02~2026-12-30 · 표본 1033일", tagged: true})
	f.add(Fact{Label: "총자산", Value: "1,234,567원", Amount: true, Period: "2026-12-30", tagged: true})
	f.add(Fact{Label: "차이", Value: "−3%p", Period: "2026-12-30", tagged: true})
	f.add(Fact{Label: "연 수익률", Value: "4%", Unit: "%·연율", tagged: true})
	f.add(Fact{Label: "질문에 쓴 금액", Value: "1500000", Amount: true})
	const whole, total, drift, yearly = "[[F1|2024-03-02~2026-12-30 · 표본 1033일|%]]", "[[F2|2026-12-30|원]]", "[[F3|2026-12-30|%p]]", "[[F4|기간 없음|%·연율]]"
	for i, want := range []string{whole, total, drift, yearly, "[[F5]]"} {
		if got := f.list[i].mark(); got != want {
			t.Errorf("mark %s, want %s", got, want)
		}
	}
	for in, want := range map[string]string{
		"수익률은 " + whole + "입니다. 총자산은 " + total + "입니다.":      "수익률은 <fact 12.5%>입니다. 총자산은 <fact 1,234,567원>입니다.",
		"[[ F1 |2024-03-02~2026-12-30·표본 1033일| % ]]% 올랐습니다": "<fact 12.5%> 올랐습니다",
		drift + "포인트 적고 " + yearly + "퍼센트입니다":                "<fact −3%p> 적고 <fact 4%>입니다",
		"배당 뒤 " + whole + "배당, " + total + "원금, A-" + whole:  "배당 뒤 <fact 12.5%>배당, <fact 1,234,567원>원금, A-<fact 12.5%>",
		"- " + total + "\n- " + drift:                        "- <fact 1,234,567원>\n- <fact −3%p>",
		"넣은 돈은 [[F5]]원입니다":                                   "넣은 돈은 <fact 1500000>원입니다",
		// Only the sentence that is wrong goes.
		"최근 수익률은 [[F1|최근 1년|%]]입니다. 총자산은 " + total + "입니다.": "<보류> 총자산은 <fact 1,234,567원>입니다.",
		"꼬리표가 없는 [[F1]]입니다":                                 "<보류>",
		"단위가 다른 [[F2|2026-12-30|달러]]":                       "<보류>",
		"연율이 아닌 [[F4|기간 없음|%]]":                             "<보류>",
		total + "달러입니다":                                     "<보류>",
		"$" + total:                                         "<보류>",
		whole + "%p 올랐습니다":                                  "<보류>",
		whole + "배입니다":                                      "<보류>",
		drift + "%":                                         "<보류>",
		"수익률은 −" + whole + "입니다":                            "<보류>",
		"차이는 +" + drift + "입니다":                             "<보류>",
	} {
		got, wrong := f.check(in)
		if show(got) != want || (len(wrong) > 0) != strings.Contains(want, "<보류>") {
			t.Errorf("%s\n got %s\nwant %s", in, show(got), want)
		}
	}
}
