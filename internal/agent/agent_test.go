package agent

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata/mock"
	papersmock "github.com/1ncarnati0n/PBai_backEnd/internal/papers/mock"
	"github.com/1ncarnati0n/PBai_backEnd/internal/storage/sqlite"
)

var ctx = context.Background()

func usd(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// scripted plays one reply after another and keeps everything it was sent.
type scripted struct {
	replies  []func(ctx context.Context, in Input) (Reply, error)
	most     decimal.Decimal
	invented bool
	prompt   Prompt
	got      []Input
}

func (m *scripted) Name() string           { return "scripted" }
func (m *scripted) Invented() bool         { return m.invented }
func (m *scripted) Start(p Prompt) Session { m.prompt = p; return m }

func (m *scripted) Ceiling(Input) (decimal.Decimal, error) { return m.most, nil }

func (m *scripted) Next(ctx context.Context, in Input) (Reply, error) {
	m.got = append(m.got, in)
	r := m.replies[0]
	m.replies = m.replies[1:]
	return r(ctx, in)
}

func (m *scripted) sent() string {
	var b strings.Builder
	for _, t := range m.prompt.Past {
		b.WriteString(t.Question + "\n" + t.Answer + "\n")
	}
	for _, in := range m.got {
		b.WriteString(in.Text + "\n")
		for _, r := range in.Results {
			b.WriteString(r.Text + "\n")
		}
	}
	return b.String()
}

func says(text string) func(context.Context, Input) (Reply, error) {
	return func(context.Context, Input) (Reply, error) {
		return Reply{Text: text, Stop: StopDone, Model: "scripted", Usage: Usage{CostUSD: usd("0.01")}}, nil
	}
}

func calls(names ...string) func(context.Context, Input) (Reply, error) {
	return func(context.Context, Input) (Reply, error) {
		r := Reply{Stop: StopTools, Model: "scripted", Usage: Usage{CostUSD: usd("0.01")}}
		for _, n := range names {
			r.Calls = append(r.Calls, Call{ID: n, Name: n, Args: map[string]string{"topic": "currency"}})
		}
		return r, nil
	}
}

// cites answers with the figure a tool gave under label, as it said to cite it.
func (m *scripted) cites(before, label, after string) func(context.Context, Input) (Reply, error) {
	return func(ctx context.Context, in Input) (Reply, error) {
		mark := ""
		for _, sent := range m.got {
			for _, r := range sent.Results {
				for line := range strings.Lines(r.Text) {
					if f := strings.Split(line, " | "); len(f) == 3 && f[1] == label {
						mark = f[0]
					}
				}
			}
		}
		return says(before+mark+after)(ctx, in)
	}
}

// onChart are the securities whose bars are stored.
var onChart = map[domain.Market]string{domain.MarketKR: "005930", domain.MarketUS: "MSFT"}

func newAgent(t *testing.T, m Model) (*Agent, domain.Account) {
	t.Helper()
	db, _, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "pbai.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := sqlite.NewStore(ctx, db, "mock")
	if err != nil {
		t.Fatal(err)
	}
	provider := mock.New()
	portfolio := app.NewPortfolio(provider, store)
	if err := portfolio.RegisterAccounts(ctx); err != nil {
		t.Fatal(err)
	}
	accounts, err := portfolio.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, fx := range []decimal.Decimal{provider.Fx.Sub(usd("50")), provider.Fx} { // an earlier record, and only the rate moved since
		provider.Fx = fx
		if _, err := portfolio.Capture(ctx, accounts[0].ID); err != nil {
			t.Fatal(err)
		}
	}
	securities, charts := app.NewSecurities(provider, provider, store), app.NewCharts(provider, store, "mock")
	if err := securities.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	for _, m := range []domain.Market{domain.MarketKR, domain.MarketUS} {
		if _, err := charts.Capture(ctx, m, onChart[m], app.ChartOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	principles := app.NewPrinciples(store, portfolio)
	ledger := app.NewLedger(provider, portfolio, securities)
	targets, risk := app.NewTargets(store, portfolio, principles), app.NewRisk(ledger)
	alerts, backtests := app.NewAlerts(store, portfolio, targets, principles, risk), app.NewBacktests(store, mock.New())
	research := app.NewResearch(store, papersmock.New(), backtests, slog.New(slog.DiscardHandler))
	a := New(store, Sources{Charts: charts, Securities: securities, Research: research, Portfolio: portfolio, Targets: targets, Returns: app.NewReturns(ledger, store), Risk: risk, Principles: principles,
		Alerts: alerts, Strategies: app.NewStrategies(store, backtests, principles, alerts, mock.New()), Backtests: backtests,
		Learning: app.NewLearning(store, portfolio, principles, risk, backtests), Profiles: app.NewProfiles(store)}, m, slog.New(slog.DiscardHandler))
	t.Cleanup(a.Close)
	return a, accounts[0]
}

func ask(t *testing.T, a *Agent, in AskInput) RunView {
	t.Helper()
	v, err := a.Ask(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	a.idle.Wait()
	if v, err = a.Run(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	return v
}

// Every tool is read, and nothing that went out holds an amount, the account or the name.
func TestNothingPrivateGoesOut(t *testing.T) {
	var all []string
	for _, x := range tools {
		all = append(all, x.spec.Name)
	}
	m := &scripted{}
	m.replies = []func(context.Context, Input) (Reply, error){calls(all...), m.cites("총자산은 ", "총자산", "입니다"), says("네")}
	a, account := newAgent(t, m)
	loss := usd("7654321")
	essential := usd("2345678")
	p := domain.Principles{MonthlyEssentialKRW: &essential, EmergencyMonths: 6, MaxLossKRW: &loss, CrashPct: usd("50"), SatelliteMaxPct: usd("10"),
		StrategyAutomation: "propose", StrategyIntervalMonths: 6}
	for _, k := range domain.OutsideKinds {
		p.OutsideAccounts = append(p.OutsideAccounts, domain.OutsideAccount{Kind: k, Held: "no"})
	}
	if _, err := a.sources.Principles.Save(ctx, 0, p, true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.sources.Profiles.Save(ctx, 0, domain.Profile{Name: "홍길동", IncomeBand: "unknown"}); err != nil {
		t.Fatal(err)
	}
	v := ask(t, a, AskInput{AccountID: account.ID, Question: "홍길동인데 1,500만 원 넣은 " + account.ProviderRef + " 계좌 어때요?",
		Screen: ScreenInput{Name: "compare", Securities: []string{"KR:005930", "US:MSFT"}}})
	if v.State != "done" || v.Facts[0].Label != "총자산" && !v.Facts[0].Amount {
		t.Fatalf("%+v", v)
	}
	if v = ask(t, a, AskInput{AccountID: account.ID, ConversationID: v.ConversationID, Question: "그럼요?"}); v.State != "done" || len(m.prompt.Past) != 1 {
		t.Fatalf("%+v %+v", v, m.prompt.Past)
	}

	sent := m.sent()
	portfolio, err := a.sources.Portfolio.Latest(ctx, account.ID)
	if err != nil {
		t.Fatal(err)
	}
	secret := []string{"홍길동", account.ID, account.ProviderRef, account.Masked, "1,500", "7654321", "7,654,321", "2345678",
		portfolio.TotalKRW.Round(0).String(), won(portfolio.TotalKRW)}
	for _, h := range portfolio.Holdings {
		secret = append(secret, h.EvaluationKRW.Round(0).String(), won(h.EvaluationKRW))
	}
	for _, s := range secret {
		if len(s) > 3 && strings.Contains(sent, s) {
			t.Errorf("%q went out", s)
		}
	}
	if found := regexp.MustCompile(`\p{Nd}[\p{Nd},.]*\s*(?:원|만|억|달러)|\p{Nd}{1,3},\p{Nd}{3}|\p{Nd}{6,}`).FindAllString(sent, -1); len(found) > 0 {
		t.Errorf("amounts went out: %q", found)
	}
	for _, r := range m.got[1].Results {
		if r.Failed || strings.TrimSpace(r.Text) == "" {
			t.Errorf("%s: %q", r.CallID, r.Text)
		}
	}
	if !strings.Contains(sent, "| 총자산 | (금액") || !strings.Contains(sent, "비중 | ") || !strings.Contains(sent, "(금액)입니다") {
		t.Errorf("%s", sent)
	}
}

// A share the user hid is in no figure; the model learns only that some are left out.
func TestHiddenSharesAreOnlyCounted(t *testing.T) {
	m := &scripted{}
	m.replies = []func(context.Context, Input) (Reply, error){calls("get_portfolio"), says("네")}
	a, account := newAgent(t, m)
	if err := a.sources.Portfolio.Hide(ctx, account.ID, domain.MarketUS, "NVDA"); err != nil {
		t.Fatal(err)
	}
	ask(t, a, AskInput{AccountID: account.ID, Question: "어때요?"})
	if sent := m.sent(); !strings.Contains(sent, "숨긴 종목 1개") || strings.Contains(sent, "NVIDIA") || !strings.Contains(sent, "Microsoft") {
		t.Errorf("%s", sent)
	}
}

func TestAnswerWithoutEvidenceIsMendedOnceThenRemoved(t *testing.T) {
	m := &scripted{}
	m.replies = []func(context.Context, Input) (Reply, error){
		calls("get_portfolio"), says("총자산은 98,765,432원"), m.cites("총자산은 ", "총자산", ""),
		says("총자산은 98,765,432원"), says("그래도 98,765,432원"),
	}
	a, account := newAgent(t, m)
	v := ask(t, a, AskInput{AccountID: account.ID, Question: "얼마예요?"})
	if v.State != "done" || v.Answer[len(v.Answer)-1].Kind != "fact" || !strings.Contains(m.got[2].Text, "98,765,432원") {
		t.Fatalf("%+v", v)
	}
	if v = ask(t, a, AskInput{AccountID: account.ID, Question: "얼마예요?"}); show(v.Answer) != "그래도 <빠짐>" {
		t.Errorf("%+v", v.Answer)
	}
}

func TestSpendingLimit(t *testing.T) {
	m := &scripted{most: usd("0.6"), replies: []func(context.Context, Input) (Reply, error){
		says("하나"),
		func(context.Context, Input) (Reply, error) { return Reply{}, errors.New("connection lost") },
	}}
	a, account := newAgent(t, m)
	q := AskInput{AccountID: account.ID, Question: "질문"}
	st, err := a.SetLimit(ctx, 0, usd("1"))
	if err != nil || !st.Ready || !st.LimitUSD.Equal(usd("1")) {
		t.Fatalf("%v %+v", err, st)
	}
	if v := ask(t, a, q); v.State != "done" || !v.CostUSD.Equal(usd("0.01")) || !v.CostKnown {
		t.Fatalf("%+v", v)
	}
	// A call that failed may still be billed, so it counts at its most.
	if v := ask(t, a, q); v.State != "failed" || !v.CostUSD.Equal(usd("0.6")) || v.CostKnown {
		t.Fatalf("%+v", v)
	}
	if v := ask(t, a, q); v.State != "stopped" || len(m.got) != 2 { // 0.61 + 0.6 is over
		t.Fatalf("%+v, %d calls", v, len(m.got))
	}
	if st, err = a.SetLimit(ctx, 1, usd("0.5")); err != nil || st.Ready || st.Reason == "" {
		t.Fatalf("%v %+v", err, st)
	}
	if _, err := a.Ask(ctx, q); !errors.Is(err, app.ErrConflict) || !strings.Contains(err.Error(), "한도") {
		t.Errorf("%v", err)
	}
	if _, err := a.SetLimit(ctx, 1, usd("5")); !errors.Is(err, app.ErrConflict) {
		t.Errorf("%v", err)
	}
	// Next month, in Korea, starts at nothing.
	now := time.Now().In(korea)
	a.now = func() time.Time { return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 1, 0, korea) }
	if st, err = a.Status(ctx); err != nil || !st.Ready || !st.SpentUSD.IsZero() {
		t.Errorf("%v %+v", err, st)
	}
}

func TestOneRunAtATimeAndCancel(t *testing.T) {
	started := make(chan struct{})
	m := &scripted{replies: []func(context.Context, Input) (Reply, error){func(ctx context.Context, _ Input) (Reply, error) {
		close(started)
		<-ctx.Done()
		return Reply{}, ctx.Err()
	}}}
	a, account := newAgent(t, m)
	request, done := context.WithCancel(ctx)
	v, err := a.Ask(request, AskInput{AccountID: account.ID, Question: "질문"})
	if err != nil || v.State != "running" {
		t.Fatalf("%v %+v", err, v)
	}
	done() // the browser leaving does not stop it
	<-started
	if _, err := a.Ask(ctx, AskInput{AccountID: account.ID, Question: "또"}); !errors.Is(err, app.ErrConflict) {
		t.Errorf("%v", err)
	}
	if _, err := a.Cancel(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	a.idle.Wait()
	if v, err = a.Run(ctx, v.ID); err != nil || v.State != "cancelled" {
		t.Errorf("%v %+v", err, v)
	}
}

func TestAskRefusals(t *testing.T) {
	a, account := newAgent(t, nil)
	if st, err := a.Status(ctx); err != nil || st.Ready || !strings.Contains(st.Reason, "PBAI_ANTHROPIC_API_KEY") {
		t.Errorf("%v %+v", err, st)
	}
	if _, err := a.Ask(ctx, AskInput{AccountID: account.ID, Question: "질문"}); !errors.Is(err, app.ErrConflict) {
		t.Errorf("%v", err)
	}
	a.model = &scripted{}
	for _, in := range []AskInput{{AccountID: "x", Question: "질문"}, {AccountID: account.ID, Question: "질문", ConversationID: "x"}, {AccountID: account.ID, Question: "질문", Topic: "x"}} {
		if _, err := a.Ask(ctx, in); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := a.Ask(ctx, AskInput{AccountID: account.ID, Question: " "}); !errors.Is(err, app.ErrInvalid) {
		t.Errorf("%v", err)
	}
	// A run whose end was never stored: the server went down.
	if err := a.store.AddAgentRun(ctx, domain.AgentRun{ID: "r", ConversationID: "r", AccountID: account.ID, StartedAt: time.Now(), Question: "질문"}); err != nil {
		t.Fatal(err)
	}
	if v, err := a.Run(ctx, "r"); err != nil || v.State != "interrupted" {
		t.Errorf("%v %+v", err, v)
	}
}

func TestLessonQuestionGoesAlongAndCountsAsHelp(t *testing.T) {
	m := &scripted{replies: []func(context.Context, Input) (Reply, error){calls("get_lesson"), says("먼저 바탕을 생각해 보세요")}}
	a, account := newAgent(t, m)
	if v := ask(t, a, AskInput{AccountID: account.ID, Question: "힌트요", Topic: "currency"}); v.State != "done" || v.Topic != "currency" {
		t.Fatalf("%+v", v)
	}
	l, err := a.sources.Learning.Get(ctx, account.ID, "currency")
	if err != nil || !l.Helped || !strings.Contains(m.got[0].Text, l.Question.Prompt) {
		t.Errorf("%v %+v %q", err, l, m.got[0].Text)
	}
}

func TestToolsOnlyTakeWhatTheyList(t *testing.T) {
	a, account := newAgent(t, nil)
	for _, c := range []Call{{Name: "place_order"}, {Name: "get_lesson", Args: map[string]string{"topic": "x"}}, {Name: "get_lesson"}} {
		if _, text, failed := use(ctx, a.sources, scope{account: account.ID, day: time.Now()}, c, newFacts()); !failed {
			t.Errorf("%+v: %s", c, text)
		}
	}
	for _, x := range specs() {
		if !strings.HasPrefix(x.Name, "get_") || slices.Contains([]string{""}, x.Description) {
			t.Errorf("%+v", x)
		}
	}
}

// Another period is told to the model once; if it stands, the sentence does not.
func TestWrongPeriodIsMendedOnceThenWithheld(t *testing.T) {
	m := &scripted{}
	wrong := says("최근 1년 총자산은 [[F1|최근 1년|원]]입니다. 끝")
	m.replies = []func(context.Context, Input) (Reply, error){calls("get_portfolio"), wrong, wrong}
	a, account := newAgent(t, m)
	v := ask(t, a, AskInput{AccountID: account.ID, Question: "얼마예요?"})
	if show(v.Answer) != "<보류> 끝" || len(v.Facts) != 0 || !strings.Contains(m.got[2].Text, "맞는 인용은 [[F1|") {
		t.Errorf("%+v\n%s", v, m.got[2].Text)
	}
}

// Told only the cap, a model advised raising the loss one can bear, which the other limit would have stopped.
func TestToolsSayWhatHoldsTheCap(t *testing.T) {
	a, account := newAgent(t, &scripted{})
	essential, loss, none := usd("2000000"), usd("10000000"), usd("0")
	p := domain.Principles{MonthlyEssentialKRW: &essential, EmergencyMonths: 6, NearTermGoalsKRW: &none, MaxLossKRW: &loss, CrashPct: usd("50"), SatelliteMaxPct: usd("10"),
		StrategyAutomation: "propose", StrategyIntervalMonths: 6}
	for _, k := range domain.OutsideKinds {
		p.OutsideAccounts = append(p.OutsideAccounts, domain.OutsideAccount{Kind: k, Held: domain.HeldNone})
	}
	if _, err := a.sources.Principles.Save(ctx, 0, p, true); err != nil {
		t.Fatal(err)
	}
	v, err := a.sources.Portfolio.Latest(ctx, account.ID)
	if err != nil {
		t.Fatal(err)
	}
	set := domain.Targets{BandPct: usd("5"), Lines: []domain.TargetLine{{ID: domain.TargetCash, Pct: usd("20")}, {ID: v.Underlyings.Groups[0].ID, Pct: usd("80")}}}
	if _, err := a.sources.Targets.Save(ctx, account.ID, 0, set, true); err != nil {
		t.Fatal(err)
	}
	f, sent := newFacts(), ""
	for _, name := range []string{"get_principles", "get_targets"} {
		_, text, failed := use(ctx, a.sources, scope{account: account.ID, day: time.Now()}, Call{Name: name}, f)
		if failed {
			t.Fatal(text)
		}
		sent += text
	}
	for _, want := range []string{"| 위험자산 상한 | 51.43%", "| 상한을 넘은 폭 | 31.65%p", "떼어 두고 남는 비율 | 69.13%", "감당할 손실로 본 비율 | 51.43%", "작은 쪽", "| 목표대로 채웠을 때 위험자산 비중 | 80%"} {
		if !strings.Contains(sent, want) {
			t.Errorf("no %q in\n%s", want, sent)
		}
	}
	if last := f.list[len(f.list)-1].Basis; !strings.Contains(last, "목표 1판") || !strings.Contains(last, "투자 원칙 1판") {
		t.Error(last)
	}
}

// Every figure a tool gives says what it covers and what it came from.
func TestEveryFigureHasABasis(t *testing.T) {
	a, account := newAgent(t, &scripted{})
	on := scope{account: account.ID, day: time.Now(), screen: ScreenInput{Securities: []string{"KR:005930", "US:MSFT"}}}
	for _, x := range tools {
		f := newFacts()
		if _, _, failed := use(ctx, a.sources, on, Call{Name: x.spec.Name, Args: map[string]string{"topic": "currency"}}, f); failed {
			t.Errorf("%s failed", x.spec.Name)
		}
		for _, y := range f.list {
			if !y.tagged || y.Basis == "" && y.Label != "서로 다른 조건으로 돌린 백테스트" {
				t.Errorf("%s: %+v", x.spec.Name, y)
			}
			if last, _ := utf8.DecodeLastRuneInString(y.Value); y.Unit == "" && !unicode.IsDigit(last) { // the model then adds the unit once more: 667일일
				t.Errorf("%s: no unit for %s", x.spec.Name, y.Value)
			}
		}
	}
}

// The model hears which screen it is asked on and reads what is there; it cannot ask for anything else.
func TestScreenGoesAlongWithTheQuestion(t *testing.T) {
	m := &scripted{}
	a, account := newAgent(t, m)
	about := func(s ScreenInput) (sent, read string) {
		t.Helper()
		m.got, m.replies = nil, []func(context.Context, Input) (Reply, error){calls("get_securities"), says("네")}
		if v := ask(t, a, AskInput{AccountID: account.ID, Question: "이 종목 어때요?", Screen: s}); v.State != "done" || v.Steps[0].Text != m.got[0].Text {
			t.Fatalf("%+v", v)
		}
		return m.got[0].Text, m.got[1].Results[0].Text
	}
	sent, read := about(ScreenInput{Name: "chart", Securities: []string{"KR:005930"}})
	if !strings.Contains(sent, "(지금 보는 화면: 차트. 화면의 종목: 삼성전자)\n이 종목 어때요?") {
		t.Error(sent)
	}
	if strings.Count(read, "삼성전자 가격 변화") != 2 || !strings.Contains(read, "| 삼성전자 종가 | (금액") || strings.Contains(read, "Microsoft") {
		t.Error(read)
	}
	// The comparison is read over its own days.
	_, read = about(ScreenInput{Name: "compare", Securities: []string{"KR:005930", "US:MSFT"}, From: "2026-06-01", To: "2026-06-30"})
	if strings.Count(read, "가격 변화") != 2 || !strings.Contains(read, "|2026-06-01~2026-06-30 · 표본 ") {
		t.Error(read)
	}
	for want, s := range map[string]ScreenInput{
		"띄운 종목이 없습니다":  {Name: "targets"},
		"일봉을 받아 두지 않은": {Name: "chart", Securities: []string{"US:AAPL"}},
		"모자라":          {Name: "chart", Securities: []string{"KR:005930"}, From: "2100-01-01"},
	} {
		if _, read = about(s); !strings.Contains(read, want) {
			t.Errorf("%+v: %s", s, read)
		}
	}
	if sent, _ = about(ScreenInput{}); strings.Contains(sent, "화면") {
		t.Error(sent)
	}
	if _, err := a.Ask(ctx, AskInput{AccountID: account.ID, Question: "질문", Screen: ScreenInput{Name: "x"}}); !errors.Is(err, app.ErrInvalid) {
		t.Errorf("%v", err)
	}
}

// The contract lists the screens in a tag, which cannot be read from the map.
func TestEveryScreenHasAName(t *testing.T) {
	field, _ := reflect.TypeFor[ScreenInput]().FieldByName("Name")
	listed := strings.Split(field.Tag.Get("enum"), ",")
	if named := slices.Sorted(maps.Keys(screens)); !slices.Equal(slices.Sorted(slices.Values(listed)), named) {
		t.Errorf("%v\n%v", listed, named)
	}
	for id, name := range screens {
		if _, tab, ok := strings.Cut(name, " > "); !strings.Contains(system, name) && (!ok || !strings.Contains(system, tab)) {
			t.Errorf("the instructions never name %s", id)
		}
	}
}

func TestChangeSinceTheEarlierRecord(t *testing.T) {
	a, account := newAgent(t, &scripted{})
	f := newFacts()
	_, text, failed := use(ctx, a.sources, scope{account: account.ID, day: time.Now()}, Call{Name: "get_change"}, f)
	share := func(label string) string {
		i := slices.IndexFunc(f.list, func(x Fact) bool { return x.Label == label })
		if i < 0 {
			t.Fatalf("no %s in %s", label, text)
		}
		return f.list[i].Value
	}
	// 50 won on 14,884 dollars, against 38,138,900 won before.
	if failed || share("총자산이 달라진 비율") != "1.95%" || share("환율이 바꾼 몫") != "1.95%p" || share("가격이 바꾼 몫") != "0%p" || share("환율이 바꾼 금액") != "744,200원" {
		t.Errorf("%s %+v", text, f.list)
	}
	if !strings.Contains(text, "Vanguard S&P 500 ETF의 가격과 환율이 바꾼 몫 | 0.71%p") || strings.Contains(text, "삼성전자") || strings.Contains(text, "744,200") {
		t.Error(text)
	}
}
