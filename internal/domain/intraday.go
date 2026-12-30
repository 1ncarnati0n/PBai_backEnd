package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// Timestamps are instants. Never pass intraday prices into the daily indicators.
type Minute struct {
	At     time.Time       `json:"at"`
	Open   decimal.Decimal `json:"open"`
	High   decimal.Decimal `json:"high"`
	Low    decimal.Decimal `json:"low"`
	Close  decimal.Decimal `json:"close"`
	Volume decimal.Decimal `json:"volume"`
}

type Trade struct {
	At    time.Time       `json:"at"`
	Price decimal.Decimal `json:"price"`
}
