package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// TargetCash is the line for cash, in either currency.
const TargetCash = "cash"

// Targets are the shares of one account the user wants to hold. They sum to 100.
type Targets struct {
	BandPct decimal.Decimal `json:"bandPct" pattern:"^[0-9]{1,2}([.][0-9]{1,2})?$" doc:"How far a share may drift, in percentage points, before it is reported"`
	Lines   []TargetLine    `json:"lines" minItems:"1" maxItems:"50"`
}

type TargetLine struct {
	ID  string          `json:"id" maxLength:"40" doc:"cash, or an underlying's id as in underlyings.groups"`
	Pct decimal.Decimal `json:"pct" pattern:"^[0-9]{1,3}([.][0-9]{1,2})?$" doc:"Share of the account's total by value, not multiplied by leverage"`
}

// TargetsRevision is one saved version for an account. Versions start at 1 and are never rewritten.
type TargetsRevision struct {
	AccountID string
	Version   int64
	SavedAt   time.Time
	Targets   Targets
}

// TradingCosts are explicit scenario inputs, not statutory rates or a tax filing.
type TradingCosts struct {
	FeePct     decimal.Decimal `json:"feePct" pattern:"^[0-9]{1,2}([.][0-9]{1,4})?$" doc:"Percent of turnover, both directions"`
	SellTaxPct decimal.Decimal `json:"sellTaxPct" pattern:"^[0-9]{1,2}([.][0-9]{1,4})?$" doc:"Percent of gross sale proceeds, excluding capital gains tax"`
}
