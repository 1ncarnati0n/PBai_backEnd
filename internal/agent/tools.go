package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

var korea = time.FixedZone("KST", 9*60*60)

// Sources are the services the tools read. The tools only ever read.
type Sources struct {
	Portfolio  *app.Portfolio
	Targets    *app.Targets
	Returns    *app.Returns
	Risk       *app.Risk
	Principles *app.Principles
	Alerts     *app.Alerts
	// The agent proposes and never judges: it cannot register, run or approve
	// anything, because it is not given a way to.
	Strategies interface {
		List(ctx context.Context) (app.StrategiesView, error)
	}
	Backtests interface {
		List(ctx context.Context) (app.BacktestsView, error)
	}
	Charts interface {
		Compare(ctx context.Context, securities []string, from, to string) (app.CompareView, error)
	}
	Securities interface {
		NameOf(security string) string
	}
	Research *app.Research
	Learning *app.Learning
	Profiles *app.Profiles
}

// scope is what a run reads about. The request fixes it, never the model.
type scope struct {
	account string
	screen  ScreenInput
	day     time.Time
}

type tool struct {
	spec  ToolSpec
	label string // for the screen
	run   func(ctx context.Context, s Sources, on scope, args map[string]string, p *page) error
}

// page is what a tool shows the model: a line for each figure, with the ID to
// cite it by. Amounts have an ID and no value. Every way of adding to it keeps
// that, so no tool can let an amount out.
type page struct {
	b      strings.Builder
	f      *facts
	source string
	asOf   string
	period string // of the figures that follow
	basis  string // what they were computed from
}

func (p *page) at(t time.Time) {
	p.asOf = t.In(korea).Format(time.DateOnly)
	p.period = p.asOf
}

// account says the figures come from the account's record of t.
func (p *page) account(t time.Time) {
	p.at(t)
	p.basis = "계좌 기록 " + t.UTC().Format(time.RFC3339Nano) + " · 규칙 " + app.RulesVersion
}

// over says the figures cover from to to, measured on n samples.
func (p *page) over(from, to string, n int, unit string) {
	p.period = fmt.Sprintf("%s~%s · 표본 %d%s", from, to, n, unit)
}

func (p *page) from(label string) Fact {
	return Fact{Label: label, Source: p.source, AsOf: p.asOf, Period: p.period, Basis: p.basis, tagged: true}
}

func (p *page) fact(label, value string, amount bool) { p.put(label, value, "", amount) }

// put writes a figure; unit is read from the value when empty.
func (p *page) put(label, value, unit string, amount bool) {
	p.f.allow(label)
	x := p.from(label)
	x.Value, x.Unit, x.Amount = value, unit, amount
	mark := p.f.mark(p.f.add(x))
	if amount {
		value = "(금액, 인용으로만)"
	}
	fmt.Fprintf(&p.b, "%s | %s | %s\n", mark, label, value)
}

func (p *page) yearly(label string, d decimal.Decimal) {
	p.put(label, signed(d)+"%", "%·연율", false)
}

func (p *page) pct(label string, d decimal.Decimal)    { p.fact(label, signed(d)+"%", false) }
func (p *page) points(label string, d decimal.Decimal) { p.fact(label, signed(d)+"%p", false) }
func (p *page) count(label string, n int, unit string) {
	p.fact(label, fmt.Sprintf("%d%s", n, unit), false)
}
func (p *page) won(label string, d decimal.Decimal) { p.fact(label, won(d), true) }

func (p *page) pctIf(label string, d *decimal.Decimal) {
	if d == nil {
		p.say(label + ": 모름")
		return
	}
	p.pct(label, *d)
}

// say adds a sentence of the server's own; its figures become facts.
func (p *page) say(s string) {
	p.b.WriteString(p.f.quote(p.from(p.source+"의 설명"), s) + "\n")
}

// decided says why something is held back or estimated. False when there is nothing to show.
func (p *page) decided(d app.Decision) bool {
	switch d.State {
	case app.Withheld:
		p.say("보류: " + d.Reason)
		return false
	case app.Estimated:
		p.say("추정값: " + d.Reason)
	}
	return true
}

var classLabels = map[domain.AssetClass]string{
	domain.KRBondETF: "국내 상장 채권 ETF", domain.USBondETF: "미국 상장 채권 ETF", domain.KREquity: "국내 주식", domain.KRListedGlobalETF: "국내 상장 해외 ETF", domain.KRWCash: "원화 현금",
	domain.USEquity: "미국 주식", domain.USETF: "미국 ETF", domain.USDCash: "달러 현금",
}

var assetLabels = map[domain.BacktestAsset]string{
	domain.USStock: "미국 주식", domain.ExUSStock: "미국 밖 선진국 주식", domain.USBond: "미국 국채 10년", domain.USBill: "미국 단기 국채",
}

var stateLabels = map[string]string{
	"registered": "적어 둠", "failed": "조건에 못 미침", "tested": "백테스트 통과", "paper": "모의 운용 중",
	"active": "쓰는 중", "former": "전에 씀", "dropped": "버림",
}

const maxHoldings = 30

var tools = []tool{
	{
		label: "계좌 구성",
		spec:  ToolSpec{Name: "get_portfolio", Description: "지금 계좌의 구성: 자산군과 종목별 비중, 수익률, 달러 노출, 레버리지, 한 자산에 몰린 정도. 계좌에 무엇이 얼마나 있는지, 왜 오르내렸는지 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, on scope, _ map[string]string, p *page) error {
			v, err := s.Portfolio.Latest(ctx, on.account)
			if err != nil {
				return err
			}
			p.account(v.AsOf)
			for _, n := range v.Quality.Notices {
				p.say("주의: " + n)
			}
			if n := len(v.Hidden.Holdings); n > 0 {
				p.say(fmt.Sprintf("주의: 사용자가 숨긴 종목 %d개는 모든 숫자에서 뺐습니다", n))
			}
			p.won("총자산", v.TotalKRW)
			p.won("평가손익", v.ProfitLossKRW)
			p.pct("산 값에 견준 평가수익률", v.ProfitLossRatePct)
			if v.DailyProfitLossRatePct != nil {
				p.put("최근 거래일의 손익률", signed(*v.DailyProfitLossRatePct)+"%", "%·일간", false)
			} else {
				p.say("최근 거래일의 손익률: 모름")
			}
			p.pct("현금을 뺀 투자 비중", v.MarketExposure.InvestedPct)
			p.pctIf("현금 비중", v.TotalCashPct)
			p.pctIf("레버리지를 곱한 투자 노출", v.MarketExposure.GrossPct)
			p.pct("달러에 따라 움직이는 비중", v.CurrencyExposure.USDEffectivePct)
			for _, c := range slices.Concat(v.TrackA.AssetClasses, v.TrackB.AssetClasses) {
				p.pctIf("자산군 비중: "+classLabels[c.AssetClass], c.PortfolioWeightPct)
			}
			for i, h := range v.Holdings {
				if i == maxHoldings {
					p.say(fmt.Sprintf("비중이 작은 종목 %d개는 줄였습니다", len(v.Holdings)-i))
					break
				}
				name := h.Name + " (" + classLabels[h.AssetClass] + ")"
				p.pct(name+" 비중", h.PortfolioWeightPct)
				p.pct(name+" 평가수익률", h.ProfitLossRatePct)
				if h.Leverage != nil && !h.Leverage.Equal(decimal.NewFromInt(1)) {
					p.fact(name+" 하루 움직임의 배수", signed(*h.Leverage)+"배", false)
				}
			}
			if v.Concentration.State != "checked" {
				p.say("한 자산에 몰리는 한도: 정하지 않았거나 판단을 보류함")
			}
			for _, b := range v.Concentration.Breaches {
				p.pct("한도를 넘은 "+b.Label+"의 노출", b.GrossPct)
				p.pct("그 한도", b.LimitPct)
			}
			return nil
		},
	},
	{
		label: "목표 비중",
		spec:  ToolSpec{Name: "get_targets", Description: "사용자가 정한 목표 비중과 지금 비중의 차이, 허용 폭. 목표에서 얼마나 벗어났는지, 다음에 무엇을 채울지 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, on scope, _ map[string]string, p *page) error {
			v, err := s.Targets.Get(ctx, on.account)
			if err != nil {
				return err
			}
			p.account(v.AsOf)
			if v.Targets == nil {
				p.say("목표 비중을 아직 정하지 않았습니다")
				return nil
			}
			p.basis += fmt.Sprintf(" · 목표 %d판", v.Version)
			p.points("허용 폭", v.Targets.BandPct)
			if !p.decided(v.Decision) {
				return nil
			}
			for _, l := range v.Lines {
				name := l.Label
				if l.ID == domain.TargetCash {
					name = "현금"
				}
				if !l.Targeted {
					name += " (목표에 없음)"
				}
				p.pct(name+" 목표", l.TargetPct)
				p.pct(name+" 지금", l.CurrentPct)
				p.points(name+" 차이", l.DriftPct)
				p.say(name + ": " + map[string]string{"within": "허용 폭 안", "over": "허용 폭보다 많음", "under": "허용 폭보다 적음"}[string(l.State)])
			}
			if v.Cap.TargetRiskyPct != nil {
				x, err := s.Principles.Get(ctx)
				if err != nil {
					return err
				}
				p.basis += fmt.Sprintf(" · 투자 원칙 %d판", x.Version)
				p.pct("목표대로 채웠을 때 위험자산 비중", *v.Cap.TargetRiskyPct)
				p.pct("위험자산 상한", *v.Cap.CapPct)
			}
			if v.Cap.Over {
				p.say("이 목표대로 채우면 투자 원칙의 위험자산 상한을 넘습니다")
			}
			return nil
		},
	},
	{
		label: "넣은 돈의 성과",
		spec:  ToolSpec{Name: "get_returns", Description: "처음 돈을 넣은 날부터 지금까지 넣은 돈이 거둔 수익률(비용과 세금, 배당 포함). 지금까지 얼마나 벌었는지 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, on scope, _ map[string]string, p *page) error {
			v, err := s.Returns.Since(ctx, on.account, "")
			if err != nil {
				return err
			}
			p.account(v.AsOf)
			if !p.decided(v.Decision) {
				return nil
			}
			p.say("처음 돈을 넣은 날: " + v.Since)
			p.over(v.Since, p.asOf, v.Days, "일")
			p.count("지난 날", v.Days, "일")
			if v.NetPaidInKRW != nil && v.GainKRW != nil {
				p.won("넣은 돈에서 뺀 돈을 뺀 금액", *v.NetPaidInKRW)
				p.won("번 돈", *v.GainKRW)
			}
			if v.Return != nil {
				p.pct("기간 전체 수익률(넣은 때와 크기를 셈함)", v.Return.PeriodPct)
				if v.Return.YearlyPct != nil {
					p.yearly("1년으로 바꾼 수익률", *v.Return.YearlyPct)
				} else {
					p.say("1년이 안 되어 연 수익률은 내지 않습니다")
				}
			}
			return nil
		},
	},
	{
		label: "낙폭과 흔들림",
		spec:  ToolSpec{Name: "get_risk", Description: "기록에서 가장 높았던 때보다 지금 얼마나 떨어져 있는지, 가장 크게 떨어진 폭과 변동성. 위험이나 하락을 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, on scope, _ map[string]string, p *page) error {
			v, err := s.Risk.Get(ctx, on.account)
			if err != nil {
				return err
			}
			if v.AsOf != nil {
				p.account(*v.AsOf)
				p.over(v.Since, p.asOf, v.Records, "일")
			}
			p.count("기록한 날", v.Records, "일")
			if !p.decided(v.Decision) || v.Risk == nil {
				return nil
			}
			p.say("첫 기록: " + v.Since)
			p.pct("가장 높았던 때와 견준 지금", v.Risk.DrawdownPct)
			p.pct("기록에서 가장 크게 떨어진 폭", v.Risk.MaxDrawdownPct)
			if v.Risk.MaxPeakDate != "" {
				p.say("그 기간: " + v.Risk.MaxPeakDate + "부터 " + v.Risk.MaxTroughDate + "까지")
			}
			if v.Risk.VolatilityPct != nil {
				p.yearly("1년으로 바꾼 변동성", *v.Risk.VolatilityPct)
			} else {
				p.say("1년으로 바꾼 변동성: 모름")
			}
			return nil
		},
	},
	{
		label: "기록 비교",
		spec:  ToolSpec{Name: "get_change", Description: "지난 기록과 견준 총자산의 변화와 그 까닭: 가격, 환율, 나머지(입출금, 배당, 수수료, 세금), 크게 움직인 종목. 총자산이 왜 늘거나 줄었는지 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, on scope, _ map[string]string, p *page) error {
			now, err := s.Portfolio.Latest(ctx, on.account)
			if err != nil {
				return err
			}
			v, err := s.Portfolio.Change(ctx, now.SnapshotID, "")
			if err != nil {
				return err
			}
			p.account(now.AsOf)
			if v.Reason != "" {
				p.say("보류: " + v.Reason)
				return nil
			}
			c := v.Change
			if c == nil || !c.FromTotalKRW.IsPositive() {
				p.say("견줄 지난 기록이 없습니다")
				return nil
			}
			p.period = v.From.CapturedAt.In(korea).Format(time.DateOnly) + "~" + p.asOf
			part := func(d decimal.Decimal) decimal.Decimal {
				return d.Div(c.FromTotalKRW).Mul(decimal.NewFromInt(100))
			}
			p.say("몫은 지난 기록의 총자산에 견준 크기입니다. 입출금이 들어 있으므로 수익률이 아닙니다")
			p.won("총자산이 달라진 금액", c.TotalKRW)
			p.pct("총자산이 달라진 비율", part(c.TotalKRW))
			p.won("가격이 바꾼 금액", c.PriceKRW)
			p.points("가격이 바꾼 몫", part(c.PriceKRW))
			p.won("환율이 바꾼 금액", c.FxKRW)
			p.points("환율이 바꾼 몫", part(c.FxKRW))
			p.won("나머지(입출금, 배당, 수수료, 세금)가 바꾼 금액", c.OtherKRW)
			p.points("나머지가 바꾼 몫", part(c.OtherKRW))
			type moved struct {
				name string
				by   decimal.Decimal
			}
			var most []moved
			for _, h := range c.Holdings {
				if by := part(h.PriceKRW.Add(h.FxKRW)); !by.IsZero() { // a trade only moves money between it and the cash
					most = append(most, moved{h.Name, by})
				}
			}
			slices.SortStableFunc(most, func(a, b moved) int { return b.by.Abs().Cmp(a.by.Abs()) })
			for _, m := range most[:min(len(most), 5)] {
				p.points(m.name+"의 가격과 환율이 바꾼 몫", m.by)
			}
			return nil
		},
	},
	{
		label: "화면의 종목",
		spec:  ToolSpec{Name: "get_securities", Description: "사용자가 지금 차트나 비교 화면에 띄운 종목의 움직임: 가격 변화, 최대 낙폭, 변동성, 마지막 종가. 그 종목을 물을 때 부릅니다. 계좌에서 차지하는 비중은 get_portfolio에 있습니다."},
		run: func(ctx context.Context, s Sources, on scope, _ map[string]string, p *page) error {
			if len(on.screen.Securities) == 0 {
				p.say("차트나 비교 화면에 띄운 종목이 없습니다")
				return nil
			}
			starts := []string{on.screen.From}
			if on.screen.From == "" {
				starts = []string{on.day.AddDate(0, -3, 0).Format(time.DateOnly), on.day.AddDate(-1, 0, 0).Format(time.DateOnly)}
			}
			p.say("가격만 본 값입니다. 배당은 들어 있지 않고, 미국 종목은 달러로 셈했습니다")
			covered := ""
			for i, from := range starts {
				v, err := s.Charts.Compare(ctx, on.screen.Securities, from, on.screen.To)
				if errors.Is(err, app.ErrInvalid) {
					p.say("함께 거래한 날이 모자라 움직임을 낼 수 없습니다")
					return nil
				}
				if err != nil {
					return err
				}
				if len(v.Missing) > 0 {
					p.say("일봉을 받아 두지 않은 종목이 있어 움직임을 낼 수 없습니다")
					return nil
				}
				if v.From == covered { // listed too lately for the longer span to say more
					break
				}
				covered = v.From
				for j, x := range v.Items {
					name := s.Securities.NameOf(on.screen.Securities[j])
					p.at(x.AsOf)
					p.basis = "일봉 " + x.BarSetID
					if i == 0 {
						p.period = v.To
						p.fact(name+" 종가", price(x.EndClose, x.Currency), true)
					}
					p.over(v.From, v.To, x.Days, "일")
					p.pct(name+" 가격 변화", x.ReturnPct)
					p.pct(name+" 최대 낙폭", x.MaxDrawdownPct)
					if x.VolatilityPct != nil {
						p.yearly(name+" 변동성", *x.VolatilityPct)
					}
				}
			}
			return nil
		},
	},
	{
		label: "투자 원칙",
		spec:  ToolSpec{Name: "get_principles", Description: "사용자가 정한 투자 원칙: 위험자산 상한과 지금 위험자산 비중, 폭락 가정, 비상금, 적극적 투자의 최대 비중. 감당할 만한지, 원칙에 맞는지 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, _ scope, _ map[string]string, p *page) error {
			v, err := s.Principles.Get(ctx)
			if err != nil {
				return err
			}
			if v.Version == 0 {
				p.say("투자 원칙을 아직 정하지 않았습니다")
				return nil
			}
			p.at(*v.SavedAt)
			p.basis = fmt.Sprintf("투자 원칙 %d판 · 규칙 %s", v.Version, app.RulesVersion)
			x := v.Principles
			p.pct("폭락 때 위험자산이 떨어진다고 가정한 폭", x.CrashPct)
			p.count("비상금으로 두는 생활비", x.EmergencyMonths, "개월치")
			p.pct("적극적 투자의 최대 비중", x.SatelliteMaxPct)
			p.pct("알림을 받는 낙폭", x.DrawdownAlert())
			if x.MaxLossKRW != nil {
				p.won("견딜 수 있다고 정한 손실", *x.MaxLossKRW)
			}
			p.count("전략을 바꿀지 정하는 주기", x.StrategyIntervalMonths, "개월")
			if !p.decided(v.Assessment.Decision) || v.Assessment.RiskCap == nil {
				return nil
			}
			p.at(v.Assessment.AsOf)
			p.basis += " · 계좌 기록 " + v.Assessment.AsOf.UTC().Format(time.RFC3339Nano)
			c := v.Assessment.RiskCap
			p.pct("위험자산 상한", c.CapPct)
			p.pct("지금 위험자산 비중", c.RiskyPct)
			if c.Over {
				p.points("상한을 넘은 폭", c.RiskyPct.Sub(c.CapPct))
			}
			p.pct("비상금과 3년 안에 쓸 돈을 떼어 두고 남는 비율", c.CapacityPct)
			p.pctIf("감당할 손실로 본 비율", c.TolerancePct)
			if c.TolerancePct != nil {
				p.say("위험자산 상한은 바로 위 두 비율 가운데 작은 쪽입니다. 작은 쪽을 올려도 다른 쪽보다 높아지지 않습니다")
			}
			p.won("상한까지 채웠을 때 폭락의 손실", c.CrashLossKRW)
			return nil
		},
	},
	{
		label: "알림",
		spec:  ToolSpec{Name: "get_alerts", Description: "PBai가 알린 일 가운데 아직 끝나지 않은 것. 지금 신경 쓸 일이 있는지 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, on scope, _ map[string]string, p *page) error {
			v, err := s.Alerts.List(ctx)
			if err != nil {
				return err
			}
			none := true
			for _, a := range v.Alerts {
				if a.ClosedAt != nil || a.AccountID != "" && a.AccountID != on.account {
					continue
				}
				none = false
				p.at(a.OpenedAt)
				p.basis = "알림 " + a.ID
				p.say(p.asOf + "에 알림: " + a.Message)
			}
			if none {
				p.say("끝나지 않은 알림이 없습니다")
			}
			return nil
		},
	},
	{
		label: "전략과 백테스트",
		spec:  ToolSpec{Name: "get_strategies", Description: "등록한 전략의 상태와 검증 결과, 모의 운용, 지금까지 백테스트한 횟수. 전략이나 백테스트를 물을 때 부릅니다."},
		run: func(ctx context.Context, s Sources, _ scope, _ map[string]string, p *page) error {
			tried, err := s.Backtests.List(ctx)
			if err != nil {
				return err
			}
			p.count("서로 다른 조건으로 돌린 백테스트", tried.Tries, "가지")
			v, err := s.Strategies.List(ctx)
			if err != nil {
				return err
			}
			if len(v.Items) == 0 {
				p.say("등록한 전략이 없습니다")
			}
			for i, x := range v.Items {
				if i == 5 {
					p.say("더 오래된 전략은 줄였습니다")
					break
				}
				p.period, p.basis = "", "전략 "+x.ID
				name := "전략 '" + p.f.quote(p.from("전략 이름"), x.Card.Name) + "'"
				p.b.WriteString(name + ": " + stateLabels[x.State] + "\n")
				short := fmt.Sprintf("전략 %d", i+1)
				p.b.WriteString("아래에서 " + short + "로 부름\n")
				for _, w := range x.Card.Spec.Weights {
					p.pct(short+"의 "+assetLabels[w.Asset]+" 비중", w.Pct)
				}
				if x.Card.Spec.TrendMonths > 0 {
					p.count(short+"의 추세 평균 기간", x.Card.Spec.TrendMonths, "개월")
				}
				if t := x.Test; t != nil {
					p.over(t.From, t.To, t.Months, "개월")
					p.basis = "백테스트 " + t.BacktestID // kept with its data sets and engine version
					if t.Mock {
						p.say(short + "의 검증은 지어낸 자료로 했습니다")
					}
					p.yearly(short+" 백테스트 연 수익률(세금 뒤)", t.Strategy.CAGRPct)
					p.pct(short+" 백테스트 최대 낙폭", t.Strategy.MaxDrawdownPct)
					if t.LeftAlone != nil {
						p.yearly("같은 비중을 그대로 둔 연 수익률", t.LeftAlone.CAGRPct)
						p.pct("같은 비중을 그대로 둔 최대 낙폭", t.LeftAlone.MaxDrawdownPct)
					}
					p.pctIf(short+"가 정말 더 나을 확률(시도 횟수를 셈함)", t.ConfidencePct)
					for _, why := range t.Failures {
						p.say(short + " 탈락 이유: " + why)
					}
				}
				if m := x.Paper; m != nil {
					p.over(m.From, m.To, len(m.Dates)-1, "일")
					p.basis = "모의 운용 " + x.ID
					p.say(short + " 모의 운용: " + m.From + "부터 " + m.To + "까지")
					p.pct(short+" 모의 운용의 변화", m.ChangePct)
				}
			}
			return nil
		},
	},
	{
		label: "배우기",
		spec: ToolSpec{Name: "get_lesson", Description: "배우기 주제의 검증된 설명과 사용자가 그것을 얼마나 익혔는지. 투자 개념을 설명하기 전에 맞는 주제가 있으면 부릅니다. " +
			"drawdown: 낙폭과 회복, loss: 비중과 손실, currency: 환율, leverage: 레버리지 상품, cost: 비용, tries: 여러 번 시험한 백테스트, timing: 나눠 넣은 돈의 수익률.",
			Args: map[string][]string{"topic": app.LessonIDs()}},
		run: func(ctx context.Context, s Sources, _ scope, args map[string]string, p *page) error {
			title, text, err := s.Learning.Explanation(args["topic"])
			if err != nil {
				return err
			}
			p.source, p.basis = "배우기: "+title, "배우기 "+args["topic"]
			p.say(text)
			v, err := s.Learning.List(ctx)
			if err != nil {
				return err
			}
			for _, x := range v.Topics {
				if x.ID == args["topic"] {
					p.say("사용자: " + map[string]string{"new": "처음 보는 주제. 풀린 예부터 차근차근 설명합니다", "learning": "배우는 중", "known": "익힌 주제. 짧게 설명합니다"}[x.State])
				}
			}
			return nil
		},
	},
}

func specs() []ToolSpec {
	out := make([]ToolSpec, len(tools))
	for i, t := range tools {
		out[i] = t.spec
	}
	return out
}

// use runs the tool a call names.
func use(ctx context.Context, s Sources, on scope, c Call, f *facts) (label, text string, failed bool) {
	for _, t := range tools {
		if t.spec.Name != c.Name {
			continue
		}
		for name, values := range t.spec.Args {
			if !slices.Contains(values, c.Args[name]) {
				return t.label, fmt.Sprintf("%s는 다음 가운데 하나여야 합니다: %s", name, strings.Join(values, ", ")), true
			}
		}
		p := &page{f: f, source: t.label}
		switch err := t.run(ctx, s, on, c.Args, p); {
		case errors.Is(err, app.ErrNotFound):
			return t.label, "아직 기록이 없습니다", false
		case err != nil: // its text may hold what the provider sent
			return t.label, "지금은 읽을 수 없습니다", true
		}
		return t.label, p.b.String(), false
	}
	return c.Name, "없는 도구입니다", true
}
