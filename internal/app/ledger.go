package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/sync/singleflight"

	"github.com/1ncarnati0n/PBai_backEnd/internal/analytics"
	"github.com/1ncarnati0n/PBai_backEnd/internal/classify"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
	"github.com/1ncarnati0n/PBai_backEnd/internal/marketdata"
)

const (
	// ledgerAge is how long a read record is reused: a long one takes many calls.
	ledgerAge     = time.Minute
	ledgerTimeout = 90 * time.Second
)

// LedgerView is what went in and out of an account since it was opened.
type LedgerView struct {
	ReadAt    time.Time              `json:"readAt"`
	Truncated bool                   `json:"truncated" doc:"The record is too long to read whole; the oldest rows are missing from every sum"`
	Total     analytics.LedgerSum    `json:"total"`
	Years     []analytics.LedgerYear `json:"years" doc:"Newest first, by settlement day"`
	Gain      Gain                   `json:"gain"`
	Notices   []string               `json:"notices" doc:"What the sums leave out"`
	Fees      []domain.Commission    `json:"fees" doc:"The account's own trading fees; empty when they could not be read"`
	Entries   []LedgerEntry          `json:"entries" doc:"Not yet settled first, then newest first"`
}

// Gain is total assets less the money put in: price, currency, dividends and costs together.
type Gain struct {
	Decision Decision         `json:"decision"`
	AsOf     *time.Time       `json:"asOf,omitempty" doc:"The snapshot whose total was used"`
	TotalKRW *decimal.Decimal `json:"totalKrw" nullable:"true"`
	GainKRW  *decimal.Decimal `json:"gainKrw" nullable:"true" doc:"Null when withheld"`
}

type LedgerEntry struct {
	Type       domain.TransactionType `json:"type" enum:"buy,sell,security_in,security_out,deposit,withdrawal,exchange_in,exchange_out,dividend,interest,fee,other"`
	Date       string                 `json:"date" doc:"Settlement day in Korea; expected when not settled"`
	Settled    bool                   `json:"settled"`
	Cancelled  bool                   `json:"cancelled" doc:"Reverses a row that is no longer listed"`
	Market     domain.Market          `json:"market" enum:"KR,US"`
	Currency   domain.Currency        `json:"currency" enum:"KRW,USD"`
	Code       string                 `json:"code" doc:"Empty for cash and bonds"`
	Name       string                 `json:"name" doc:"The code or ISIN when the name is not known"`
	Quantity   *decimal.Decimal       `json:"quantity" nullable:"true"`
	Price      *decimal.Decimal       `json:"price" nullable:"true"`
	Net        *decimal.Decimal       `json:"net" nullable:"true" doc:"After commission and tax, without a sign; null for securities moved in or out"`
	Commission decimal.Decimal        `json:"commission"`
	Tax        decimal.Decimal        `json:"tax"`
}

type record struct {
	snapshotID string
	listed     []domain.Transaction // as the provider gives them
	rows       []domain.Transaction // to add up: shares moved in or out written as trades and cash
	valued     []domain.Transaction // the moves that rest on a close, as listed
	truncated  bool
	fees       []domain.Commission
	at         time.Time
}

// Ledger reads the account's transactions from the provider. It stores nothing.
type Ledger struct {
	provider   marketdata.TransactionReader
	portfolio  *Portfolio
	securities *Securities
	now        func() time.Time
	reads      singleflight.Group

	mu     sync.Mutex
	last   map[string]record
	closes map[string]decimal.Decimal // of days gone by, which do not change
}

// NewLedger accepts a nil provider: reads then return ErrUnavailable.
func NewLedger(p marketdata.TransactionReader, portfolio *Portfolio, securities *Securities) *Ledger {
	return &Ledger{provider: p, portfolio: portfolio, securities: securities, now: time.Now, last: map[string]record{}, closes: map[string]decimal.Decimal{}}
}

// read returns the newest stored snapshot and the provider's record.
func (s *Ledger) read(ctx context.Context, accountID string) (PortfolioView, record, error) {
	acc, err := s.portfolio.store.Account(ctx, accountID)
	if err != nil {
		return PortfolioView{}, record{}, err
	}
	if s.provider == nil {
		return PortfolioView{}, record{}, ErrUnavailable
	}
	snap, err := s.portfolio.Latest(ctx, accountID)
	if err != nil {
		return PortfolioView{}, record{}, err
	}
	r, err := s.record(ctx, acc, snap)
	return snap, r, err
}

// aside is the record as if what the user hid were kept elsewhere. views are
// the snapshots its figures are held against, oldest first.
func (r record) aside(views ...PortfolioView) record {
	seen, hidden := make([]analytics.Aside, len(views)), map[classify.Key]bool{}
	for i, v := range views {
		seen[i] = analytics.Aside{At: v.AsOf, FxUSDKRW: v.FxUSDKRW, Holdings: v.Hidden.Holdings}
		for _, h := range v.Hidden.Holdings {
			hidden[classify.KeyOf(h.Market, h.Code)] = true
		}
	}
	r.rows = analytics.SetAside(r.rows, seen...)
	r.valued = slices.DeleteFunc(slices.Clone(r.valued), func(t domain.Transaction) bool { return hidden[classify.KeyOf(t.Market, t.Code)] })
	return r
}

// Read gives the record as the provider has it, so what the user hid counts here.
func (s *Ledger) Read(ctx context.Context, accountID string) (LedgerView, error) {
	snap, r, err := s.read(ctx, accountID)
	if err != nil {
		return LedgerView{}, err
	}
	snap.TotalKRW = snap.Hidden.WholeKRW

	l := analytics.ComputeLedger(r.rows, r.at)
	out := LedgerView{ReadAt: r.at, Truncated: r.truncated, Total: l.Total, Years: l.Years, Notices: []string{}, Fees: r.fees, Entries: make([]LedgerEntry, len(r.listed))}
	if out.Years == nil {
		out.Years = []analytics.LedgerYear{}
	}
	if r.truncated {
		out.Notices = append(out.Notices, "거래가 너무 많아 오래된 내역은 읽지 못했습니다")
	}
	if l.Unconverted > 0 {
		out.Notices = append(out.Notices, fmt.Sprintf("환율이 없는 달러 거래 %d건은 합계에서 뺐습니다", l.Unconverted))
	}
	if l.UnknownRows > 0 {
		out.Notices = append(out.Notices, fmt.Sprintf("종류를 모르는 거래 %d건은 합계에서 뺐습니다", l.UnknownRows))
	}
	if n := len(snap.Hidden.Holdings); n > 0 {
		out.Notices = append(out.Notices, fmt.Sprintf("토스 기록 그대로라, 숨긴 종목 %d개도 여기서는 셉니다", n))
	}
	out.Gain = gain(snap, r)

	names := map[classify.Key]string{}
	for _, h := range slices.Concat(snap.Holdings, snap.Hidden.Holdings) {
		names[classify.KeyOf(h.Market, h.Code)] = h.Name
	}
	for i, t := range r.listed {
		e := LedgerEntry{Type: t.Type, Date: t.Date, Settled: t.Settled, Cancelled: t.Cancelled, Market: t.Market, Currency: t.Currency,
			Code: t.Code, Quantity: t.Quantity, Price: t.Price, Net: t.Net, Commission: t.Commission, Tax: t.Tax}
		k := classify.KeyOf(t.Market, t.Code)
		if e.Name = names[k]; e.Name == "" && t.Code != "" {
			e.Name = s.securities.listedName(k)
			names[k] = e.Name
		}
		if e.Name == "" {
			e.Name = t.Code
		}
		if e.Name == "" {
			e.Name = t.ISIN
		}
		out.Entries[i] = e
	}
	return out, nil
}

// gain takes only what was booked before the snapshot: a later deposit is not in its total.
func gain(snap PortfolioView, r record) Gain {
	g := Gain{AsOf: &snap.AsOf}
	l := analytics.ComputeLedger(r.rows, snap.AsOf)
	withheld := snap.Quality.CashNotices()
	if missingBooking(r.rows, time.Time{}, snap.AsOf) {
		withheld = append(withheld, "기장 시각이 없는 거래가 있어 평가 시점의 손익을 확인할 수 없습니다")
	}
	if r.truncated {
		withheld = append(withheld, "오래된 내역이 빠져 넣은 돈을 모릅니다")
	}
	if l.Unconverted > 0 {
		withheld = append(withheld, "환율이 없는 달러 거래가 있어 넣은 돈을 모릅니다")
	}
	if l.HiddenAssets {
		withheld = append(withheld, "채권이나 옵션을 갖고 있는데, 토스가 보유 목록에 넣어 주지 않아 총자산을 모릅니다")
	}
	if len(withheld) > 0 {
		g.Decision = Decision{State: Withheld, Reason: strings.Join(withheld, "\n")}
		return g
	}
	g.Decision = Decision{State: Allowed}
	g.Decision.estimate(strings.Join(snap.Quality.FxNotices(), "\n"))
	if n := analytics.Pending(r.rows).Count; n > 0 {
		g.Decision.estimate(fmt.Sprintf("조회 시점에 미결제 매매 %d건이 있습니다. 결제 후 다시 확인하세요", n))
	}
	g.Decision.estimate(r.valuedIn(time.Time{}, snap.AsOf))
	if l.UnpricedMoves > 0 {
		g.Decision.estimate(fmt.Sprintf("다른 곳에서 들어오거나 나간 주식 %d건은 값을 몰라 넣은 돈에 세지 않았습니다", l.UnpricedMoves))
	}
	if l.UnknownRows > 0 {
		g.Decision.estimate("종류를 모르는 거래가 있습니다")
	}
	v := snap.TotalKRW.Sub(l.Total.NetPaidInKRW)
	g.TotalKRW, g.GainKRW = &snap.TotalKRW, &v
	return g
}

// valuedIn says how many moves booked between two times rest on a close; empty for none.
func (r record) valuedIn(from, to time.Time) string {
	n := 0
	for _, t := range r.valued {
		if t.At.After(from) && !t.At.After(to) {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("다른 곳에서 들어오거나 나간 주식 %d건은 그날 종가로 값을 매겨, 넣거나 뺀 돈으로 셌습니다", n)
}

func (s *Ledger) record(ctx context.Context, acc domain.Account, snap PortfolioView) (record, error) {
	s.mu.Lock()
	r, ok := s.last[acc.ID]
	s.mu.Unlock()
	if ok && r.snapshotID == snap.SnapshotID && s.now().Sub(r.at) < ledgerAge {
		return r, nil
	}
	shared := context.WithoutCancel(ctx)
	done := s.reads.DoChan(acc.ID+"/"+snap.SnapshotID, func() (any, error) {
		ctx, cancel := context.WithTimeout(shared, ledgerTimeout)
		defer cancel()
		at := s.now().UTC()
		rows, truncated, err := s.provider.Transactions(ctx, acc.ProviderRef)
		if err != nil {
			return record{}, err
		}
		fees, err := s.provider.Commissions(ctx, acc.ProviderRef)
		if err != nil {
			slog.WarnContext(ctx, "no commission rates", "err", err)
			fees = nil
		}
		booked, valued := analytics.BookMoves(rows, slices.Concat(snap.Holdings, snap.Hidden.Holdings), snap.AsOf, func(t domain.Transaction) *decimal.Decimal { return s.closeOn(ctx, t) })
		r := record{snapshotID: snap.SnapshotID, listed: rows, rows: booked, valued: valued, truncated: truncated, fees: append([]domain.Commission{}, fees...), at: at}
		s.mu.Lock()
		s.last[acc.ID] = r
		s.mu.Unlock()
		return r, nil
	})
	select {
	case <-ctx.Done():
		return record{}, ctx.Err()
	case r := <-done:
		return r.Val.(record), r.Err
	}
}

// closeOn is nil when there is no price: the move then counts as unknown.
func (s *Ledger) closeOn(ctx context.Context, t domain.Transaction) *decimal.Decimal {
	if t.Code == "" {
		return nil
	}
	k := fmt.Sprint(t.Market, t.Code, t.Date)
	s.mu.Lock()
	v, ok := s.closes[k]
	s.mu.Unlock()
	if ok {
		return &v
	}
	v, err := s.provider.CloseOn(ctx, t.Market, t.Code, t.Date)
	if err != nil {
		slog.WarnContext(ctx, "no close for a share moved in or out", "market", t.Market, "code", t.Code, "err", err)
		return nil
	}
	if t.Date < s.now().In(korea).Format(time.DateOnly) {
		s.mu.Lock()
		s.closes[k] = v
		s.mu.Unlock()
	}
	return &v
}
