package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/analytics"
	"github.com/1ncarnati0n/PBai_backEnd/internal/classify"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

type TargetsStore interface {
	CoolingStore
	Watchlist(ctx context.Context) ([]domain.WatchItem, error)
	AddTargets(ctx context.Context, r domain.TargetsRevision) error
	LatestTargets(ctx context.Context, accountID string) (domain.TargetsRevision, error)
}

type TargetCandidate struct {
	Market domain.Market `json:"market" enum:"KR,US"`
	Code   string        `json:"code"`
	Name   string        `json:"name"`
	Target string        `json:"target"`
}

type TargetsView struct {
	Candidates []TargetCandidate     `json:"candidates,omitempty"`
	AccountID  string                `json:"accountId"`
	Version    int64                 `json:"version" doc:"0 when nothing is saved yet"`
	SavedAt    *time.Time            `json:"savedAt" nullable:"true"`
	Targets    *domain.Targets       `json:"targets,omitempty" doc:"Absent before the first save"`
	AsOf       time.Time             `json:"asOf" doc:"When the account was read"`
	Decision   Decision              `json:"decision" doc:"withheld: lines is empty and reason says what is missing"`
	Lines      []analytics.DriftLine `json:"lines"`
	Cap        TargetCap             `json:"cap"`
}

// TargetCap holds the targets against the cap from the user's principles.
type TargetCap struct {
	Decision       Decision         `json:"decision" doc:"withheld: the cap is not known, so nothing was checked"`
	CapPct         *decimal.Decimal `json:"capPct" nullable:"true" doc:"Largest share of all financial assets that may be risky"`
	TargetRiskyPct *decimal.Decimal `json:"targetRiskyPct" nullable:"true" doc:"That share once this account is at its targets, other accounts as they are"`
	Over           bool             `json:"over"`
}

type ContributionView struct {
	AsOf         time.Time               `json:"asOf" doc:"When the account was read"`
	AmountKRW    decimal.Decimal         `json:"amountKrw"`
	Source       string                  `json:"source" enum:"deposit,cash"`
	Decision     Decision                `json:"decision" doc:"withheld: contribution is absent"`
	CapDecision  Decision                `json:"capDecision" doc:"withheld: the split was not held to the cap on risky assets, because it is not known"`
	Contribution *analytics.Contribution `json:"contribution,omitempty" doc:"Absent when withheld"`
}

const (
	FromDeposit = "deposit" // new money, not in the snapshot yet
	FromCash    = "cash"    // already in the account's cash
)

// Targets keeps an account's target weights and says how far it is from them.
type Targets struct {
	store      TargetsStore
	portfolio  *Portfolio
	principles *Principles
	now        func() time.Time
}

func NewTargets(s TargetsStore, p *Portfolio, r *Principles) *Targets {
	return &Targets{store: s, portfolio: p, principles: r, now: time.Now}
}

// Get reads stored data only.
func (s *Targets) Get(ctx context.Context, accountID string) (TargetsView, error) {
	p, rev, err := s.read(ctx, accountID)
	if err != nil {
		return TargetsView{}, err
	}
	return s.view(ctx, p, rev)
}

// Save adds a version on top of base. Targets above the cap on risky assets are refused until confirmed.
func (s *Targets) Save(ctx context.Context, accountID string, base int64, t domain.Targets, confirmed bool) (TargetsView, error) {
	p, latest, err := s.read(ctx, accountID)
	if err != nil {
		return TargetsView{}, err
	}
	if err := s.check(ctx, p, t); err != nil {
		return TargetsView{}, err
	}
	if base != latest.Version {
		return TargetsView{}, ErrConflict
	}
	rev := domain.TargetsRevision{AccountID: accountID, Version: base + 1, SavedAt: s.now().UTC(), Targets: t}
	v, err := s.view(ctx, p, rev)
	if err != nil {
		return TargetsView{}, err
	}
	if v.Cap.Over && !confirmed {
		return TargetsView{}, fmt.Errorf("%w: 이 목표대로면 위험자산이 금융자산의 %s%%로, 투자 원칙의 상한 %s%%를 넘습니다", ErrNeedsConfirmation, v.Cap.TargetRiskyPct, v.Cap.CapPct)
	}
	if next := riskyTarget(t, p.Underlyings); latest.Version > 0 && next.GreaterThan(riskyTarget(latest.Targets, p.Underlyings)) {
		if err := cool(ctx, s.store, s.now(), "targets:"+accountID, &next); err != nil {
			return TargetsView{}, err
		}
	}
	return v, s.store.AddTargets(ctx, rev)
}

// Contribute splits amount over what is short of its target. It saves nothing.
func (s *Targets) Contribute(ctx context.Context, accountID string, amount decimal.Decimal, source string) (ContributionView, error) {
	if !amount.IsPositive() || amount.GreaterThan(maxKRW) || !amount.IsInteger() {
		return ContributionView{}, fmt.Errorf("%w: 금액은 1원 이상의 원 단위여야 합니다", ErrInvalid)
	}
	if source != FromDeposit && source != FromCash {
		return ContributionView{}, fmt.Errorf("%w: 돈의 출처를 알 수 없습니다", ErrInvalid)
	}
	p, rev, err := s.read(ctx, accountID)
	if err != nil {
		return ContributionView{}, err
	}
	v := ContributionView{AsOf: p.AsOf, AmountKRW: amount, Source: source, Decision: p.Gates.ContributionGuidance}
	deposit := amount
	if source == FromCash {
		deposit = decimal.Zero
	}
	held, err := s.principles.with(ctx, deposit)
	if err != nil {
		return v, err
	}
	v.CapDecision = held.Decision
	if rev.Version == 0 {
		v.Decision = noTargets
	}
	if v.Decision.State == Withheld {
		return v, nil
	}
	if source == FromCash && amount.GreaterThan(*p.TotalCashKRW) {
		return v, fmt.Errorf("%w: 계좌의 현금 %s원보다 많습니다", ErrInvalid, p.TotalCashKRW.Floor())
	}
	var room *decimal.Decimal
	if held.RiskCap != nil {
		r := held.RiskCap.CapKRW.Sub(held.RiskCap.RiskyKRW)
		room = &r
	}
	lines := analytics.ComputeDrift(rev.Targets, p.Underlyings, *p.TotalCashKRW, p.TotalKRW)
	c := analytics.SplitContribution(lines, p.TotalKRW, amount, source == FromCash, room)
	v.Contribution = &c
	return v, nil
}

var noTargets = Decision{State: Withheld, Reason: "목표 비중을 먼저 정하세요"}

// read returns the newest snapshot and targets; version 0 when none are saved.
func (s *Targets) read(ctx context.Context, accountID string) (PortfolioView, domain.TargetsRevision, error) {
	p, err := s.portfolio.Latest(ctx, accountID)
	if err != nil {
		return p, domain.TargetsRevision{}, err
	}
	rev, err := s.store.LatestTargets(ctx, accountID)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	return p, rev, err
}

func (s *Targets) view(ctx context.Context, p PortfolioView, rev domain.TargetsRevision) (TargetsView, error) {
	candidates, err := s.candidates(ctx, p)
	if err != nil {
		return TargetsView{}, err
	}
	v := TargetsView{Candidates: candidates, AccountID: p.AccountID, Version: rev.Version, AsOf: p.AsOf, Decision: p.Gates.RuleWarnings, Lines: []analytics.DriftLine{}}
	if rev.Version == 0 {
		v.Decision, v.Cap.Decision = noTargets, noTargets
		return v, nil
	}
	v.SavedAt, v.Targets = &rev.SavedAt, &rev.Targets
	if v.Decision.State != Withheld && !p.TotalKRW.IsPositive() {
		v.Decision = Decision{State: Withheld, Reason: "계좌가 비어 있어 비중을 계산할 수 없습니다"}
	}
	if v.Decision.State != Withheld {
		v.Lines = analytics.ComputeDrift(rev.Targets, p.Underlyings, *p.TotalCashKRW, p.TotalKRW)
	}

	a, err := s.principles.with(ctx, decimal.Zero)
	if err != nil {
		return v, err
	}
	v.Cap.Decision = a.Decision
	if c := a.RiskCap; c != nil {
		// Every other account stays as it is; this one moves to its targets.
		risky := c.RiskyKRW
		for _, h := range p.Holdings {
			if !h.Defensive {
				risky = risky.Sub(h.EvaluationKRW)
			}
		}
		risky = risky.Add(p.TotalKRW.Mul(riskyTarget(rev.Targets, p.Underlyings)).Div(decimal.NewFromInt(100)))
		share := risky.Mul(decimal.NewFromInt(100)).Div(c.AssetsKRW)
		shown := share.Round(2)
		v.Cap.CapPct, v.Cap.TargetRiskyPct, v.Cap.Over = &c.CapPct, &shown, share.GreaterThan(c.CapPct)
	}
	return v, nil
}

// Unknown or mixed groups count in full until their contents can be checked.
func riskyTarget(t domain.Targets, u analytics.Underlyings) decimal.Decimal {
	exempt := map[string]bool{domain.TargetCash: true}
	for _, g := range u.Groups {
		if g.Defensive {
			exempt[g.ID] = true
		}
	}
	pct := decimal.NewFromInt(100)
	for _, l := range t.Lines {
		if exempt[l.ID] {
			pct = pct.Sub(l.Pct)
		}
	}
	return pct
}

func (s *Targets) check(ctx context.Context, p PortfolioView, t domain.Targets) error {
	invalid := func(format string, a ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
	}
	if !t.BandPct.IsPositive() || t.BandPct.GreaterThan(decimal.NewFromInt(50)) {
		return invalid("허용 폭은 0보다 크고 50 이하인 퍼센트포인트여야 합니다")
	}
	joined, err := s.joined(ctx, p)
	if err != nil {
		return err
	}
	seen, sum := map[string]bool{}, decimal.Zero
	for _, l := range t.Lines {
		if l.ID != domain.TargetCash && !classify.ValidUnderlying(l.ID) {
			return invalid("기초자산 %q을(를) 알 수 없습니다", l.ID)
		}
		if seen[l.ID] {
			return invalid("%s이(가) 두 번 들어 있습니다", l.ID)
		}
		seen[l.ID] = true
		if to := joined(l.ID); to != l.ID {
			return invalid("%s은(는) %s 묶음에 들어 있습니다. 묶음에 비중을 정하세요", l.ID, to)
		}
		if l.Pct.IsNegative() {
			return invalid("비중은 0%% 이상이어야 합니다")
		}
		sum = sum.Add(l.Pct)
	}
	if !sum.Equal(decimal.NewFromInt(100)) {
		return invalid("비중의 합이 100%%여야 합니다. 지금은 %s%%입니다", sum)
	}
	return nil
}

// joined returns a function from an id to the group it belongs to. A target on
// a member would never be met, because its value counts toward the group.
func (s *Targets) joined(ctx context.Context, p PortfolioView) (func(string) string, error) {
	saved, err := s.portfolio.store.Underlyings(ctx)
	if err != nil {
		return nil, err
	}
	to := map[string]string{}
	for _, u := range saved {
		if classify.ValidUnderlying(u.Underlying) {
			to[classify.KeyOf(u.Market, u.Code).ID()] = u.Underlying
		}
	}
	for _, g := range p.Underlyings.Groups {
		for _, m := range g.Members {
			to[classify.KeyOf(m.Market, m.Code).ID()] = g.ID
		}
	}
	return func(id string) string {
		if g, ok := to[id]; ok {
			return g
		}
		if market, code, ok := strings.Cut(id, ":"); ok {
			g, _ := classify.Underlying(classify.KeyOf(domain.Market(market), code), "")
			return g
		}
		return id
	}, nil
}

// RebalanceView pins the simulation to one account snapshot and target revision.
type RebalanceView struct {
	SnapshotID  string                   `json:"snapshotId"`
	Version     int64                    `json:"version"`
	AsOf        time.Time                `json:"asOf"`
	Decision    Decision                 `json:"decision"`
	CapDecision Decision                 `json:"capDecision"`
	Costs       domain.TradingCosts      `json:"costs"`
	Plan        *analytics.RebalancePlan `json:"plan,omitempty"`
}

type RebalanceScenario struct {
	DepositKRW  decimal.Decimal `json:"depositKrw" pattern:"^[0-9]{1,14}$"`
	OnlyDeposit bool            `json:"onlyDeposit"`
	Candidate   string          `json:"candidate" maxLength:"40"`
}

func (s *Targets) Preview(ctx context.Context, accountID, snapshotID string, version int64, costs domain.TradingCosts, scenario RebalanceScenario) (RebalanceView, error) {
	amount := scenario.DepositKRW
	if amount.IsNegative() || amount.GreaterThan(maxKRW) || !amount.IsInteger() || scenario.OnlyDeposit && amount.IsZero() {
		return RebalanceView{}, fmt.Errorf("%w: 이번 달 적립금을 원 단위로 확인하세요", ErrInvalid)
	}
	if costs.FeePct.IsNegative() || costs.SellTaxPct.IsNegative() || costs.FeePct.Add(costs.SellTaxPct).GreaterThanOrEqual(decimal.NewFromInt(100)) {
		return RebalanceView{}, fmt.Errorf("%w: 수수료와 매도세율은 음수가 아니고 합이 100%% 미만이어야 합니다", ErrInvalid)
	}
	p, rev, err := s.read(ctx, accountID)
	if err != nil {
		return RebalanceView{}, err
	}
	if rev.Version != version || p.SnapshotID != snapshotID {
		return RebalanceView{}, ErrConflict
	}
	v := RebalanceView{SnapshotID: p.SnapshotID, Version: rev.Version, AsOf: p.AsOf, Decision: p.Gates.CashPlans, Costs: costs, CapDecision: Decision{State: Withheld, Reason: "미리보기 보류"}}
	if rev.Version == 0 {
		v.Decision = noTargets
	}
	if v.Decision.State == Withheld {
		return v, nil
	}
	if !p.TotalKRW.IsPositive() || p.TotalCashKRW == nil || p.TotalCashKRW.IsNegative() {
		v.Decision = Decision{State: Withheld, Reason: "평가액 또는 현금을 확인하세요"}
		return v, nil
	}
	if err := s.check(ctx, p, rev.Targets); err != nil {
		return v, err
	}
	rules, err := s.principles.Get(ctx)
	if err != nil {
		return v, err
	}
	v.CapDecision = rules.Assessment.Decision
	cap := rules.Assessment.RiskCap
	if rules.Version == 0 {
		cap = nil
		v.CapDecision = Decision{State: Withheld, Reason: "투자 원칙을 아직 정하지 않아 상한을 적용하지 못했습니다"}
	}
	input := analytics.RebalanceInput{Deposit: amount, OnlyDeposit: scenario.OnlyDeposit}
	if scenario.Candidate != "" {
		if err := s.priceCandidate(ctx, p, rev.Targets, scenario.Candidate, &input); err != nil {
			return v, err
		}
	}
	plan := analytics.SimulateRebalance(p.Analytics, p.Underlyings, rev.Targets, costs, cap, rules.Principles, input)
	v.Plan = &plan
	return v, nil
}

func (s *Targets) candidates(ctx context.Context, p PortfolioView) ([]TargetCandidate, error) {
	items, err := s.store.Watchlist(ctx)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	joined, err := s.joined(ctx, p)
	if err != nil {
		return nil, err
	}
	var result []TargetCandidate
	for _, w := range items {
		if slices.ContainsFunc(slices.Concat(p.Holdings, p.Hidden.Holdings), func(h analytics.HoldingMetric) bool { return w.Market == h.Market && w.Code == h.Code }) {
			continue
		}
		k := classify.KeyOf(w.Market, w.Code)
		id := joined(k.ID())
		if id == k.ID() {
			id, _ = classify.Underlying(k, w.Name)
		}
		if classify.ValidUnderlying(id) {
			result = append(result, TargetCandidate{w.Market, w.Code, w.Name, id})
		}
	}
	return result, nil
}

func (s *Targets) priceCandidate(ctx context.Context, p PortfolioView, t domain.Targets, key string, input *analytics.RebalanceInput) error {
	list, err := s.candidates(ctx, p)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(c TargetCandidate) bool { return classify.KeyOf(c.Market, c.Code).ID() == key })
	if i < 0 || !slices.ContainsFunc(t.Lines, func(l domain.TargetLine) bool { return l.ID == list[i].Target && l.Pct.IsPositive() }) {
		return fmt.Errorf("%w: 목표 비중이 있는 미보유 관심종목을 고르세요", ErrInvalid)
	}
	c := list[i]
	provider, ok := s.portfolio.provider.(interface {
		marketdata.QuoteReader
		AddLeverage(context.Context, []domain.Holding)
	})
	if !ok {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, captureTimeout)
	defer cancel()
	quotes, err := provider.Quotes(ctx, c.Market, []string{c.Code})
	if err != nil {
		return err
	}
	if len(quotes) != 1 || quotes[0].Market != c.Market || quotes[0].Code != c.Code || !quotes[0].Last.IsPositive() {
		return fmt.Errorf("%w: 편입 종목 시세가 없습니다", ErrInvalid)
	}
	holdings := []domain.Holding{{Market: c.Market, Code: c.Code, Name: c.Name, Currency: c.Market.Currency()}}
	provider.AddLeverage(ctx, holdings)
	h := holdings[0]
	one := decimal.NewFromInt(1)
	if h.Leverage == nil || !h.Leverage.Equal(one) {
		return fmt.Errorf("%w: 1배로 확인한 종목만 편입할 수 있습니다", ErrInvalid)
	}
	price := quotes[0].Last
	if h.Currency == domain.USD {
		price = price.Mul(p.FxUSDKRW)
	}
	if !price.IsPositive() {
		return fmt.Errorf("%w: 평가 환율을 확인하세요", ErrInvalid)
	}
	// A one-unit quote is a buy option only. Unheld instruments count toward the risk cap.
	input.Target = c.Target
	input.Candidate = analytics.HoldingMetric{Market: h.Market, Code: h.Code, Name: h.Name, Currency: h.Currency, Quantity: one, LastPrice: quotes[0].Last, EvaluationKRW: price, Leverage: h.Leverage}
	return nil
}
