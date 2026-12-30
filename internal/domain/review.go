package domain

import "time"

type CaptureRun struct {
	At       time.Time `json:"at"`
	State    string    `json:"state" enum:"ok,incomplete,failed" doc:"incomplete: recorded, but cash or the rate is missing"`
	Detail   string    `json:"detail" doc:"Why it is not ok; never provider text"`
	Attempts int       `json:"attempts"`
}

// The evidence references are immutable. A review only adds a timestamp.
type InvestmentNote struct {
	ID         string     `json:"id"`
	Created    time.Time  `json:"created"`
	SnapshotID string     `json:"snapshotId"`
	BarSetID   string     `json:"barSetId"`
	Market     Market     `json:"market" enum:"KR,US"`
	Code       string     `json:"code"`
	Reason     string     `json:"reason"`
	Condition  string     `json:"condition"`
	ReviewDate string     `json:"reviewDate"`
	Reviewed   *time.Time `json:"reviewed,omitempty"`
}
