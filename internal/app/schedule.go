package app

import (
	"time"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

type CaptureRun = domain.CaptureRun

type DailyCaptureStatus struct {
	Enabled  bool         `json:"enabled"`
	At       string       `json:"at" doc:"HH:MM in timeZone; empty when disabled"`
	TimeZone string       `json:"timeZone"`
	Next     *time.Time   `json:"next,omitempty"`
	Last     *CaptureRun  `json:"last,omitempty"`
	Runs     []CaptureRun `json:"runs" doc:"Last 60 finished runs, newest first"`
	Missing  []string     `json:"missing" doc:"Korean calendar days without a finished run since the first available record, up to yesterday"`
}

// Do not infer a missed run for today while retries may still be underway.
func (s *DailyCaptureStatus) WithHistory(runs []CaptureRun, now time.Time) {
	s.Runs = runs
	s.Missing = []string{}
	if len(runs) == 0 {
		return
	}
	if s.Last == nil || s.Last.At.Before(runs[0].At) {
		s.Last = &runs[0]
	}
	if !s.Enabled {
		return
	}
	zone, _ := domain.MarketKR.Zone()
	seen := map[string]bool{}
	for _, run := range runs {
		seen[run.At.In(zone).Format(time.DateOnly)] = true
	}
	first := runs[len(runs)-1].At.In(zone).Format(time.DateOnly)
	today := now.In(zone)
	for i := 1; i <= 30; i++ {
		day := today.AddDate(0, 0, -i).Format(time.DateOnly)
		if day <= first {
			break
		}
		if !seen[day] {
			s.Missing = append(s.Missing, day)
		}
	}
}
