package app

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

type ReviewStore interface {
	Snapshot(context.Context, string) (domain.Snapshot, error)
	BarSet(context.Context, string) (domain.BarSet, error)
	AddNote(context.Context, domain.InvestmentNote) error
	ReviewNote(context.Context, string, string, time.Time) error
	Notes(context.Context, string) ([]domain.InvestmentNote, error)
	RecentRuns(context.Context) ([]domain.CaptureRun, error)
}

type Journal struct{ Store ReviewStore }

type NewNote struct {
	SnapshotID string        `json:"snapshotId" minLength:"1" maxLength:"64"`
	BarSetID   string        `json:"barSetId" minLength:"1" maxLength:"64"`
	Market     domain.Market `json:"market" enum:"KR,US"`
	Code       string        `json:"code" maxLength:"16"`
	Reason     string        `json:"reason" minLength:"1" maxLength:"2000"`
	Condition  string        `json:"condition" maxLength:"400"`
	ReviewDate string        `json:"reviewDate" maxLength:"10"`
}

func (j *Journal) Save(ctx context.Context, account string, input NewNote) error {
	reason, condition := strings.TrimSpace(input.Reason), strings.TrimSpace(input.Condition)
	if reason == "" || utf8.RuneCountInString(reason) > 2000 || utf8.RuneCountInString(condition) > 400 || (condition == "" && input.ReviewDate == "") {
		return fmt.Errorf("%w: 판단 이유와 다시 확인할 조건 또는 날짜를 적어 주세요", ErrInvalid)
	}
	if input.ReviewDate != "" {
		if _, err := time.Parse(time.DateOnly, input.ReviewDate); err != nil {
			return fmt.Errorf("%w: 재검토 날짜를 확인해 주세요", ErrInvalid)
		}
	}
	snap, err := j.Store.Snapshot(ctx, input.SnapshotID)
	if err != nil {
		return err
	}
	if snap.AccountID != account {
		return ErrNotFound
	}
	set, err := j.Store.BarSet(ctx, input.BarSetID)
	if err != nil {
		return err
	}
	if set.Code != input.Code || set.Market != input.Market || len(set.Bars) == 0 {
		return fmt.Errorf("%w: 차트와 종목이 일치하지 않습니다", ErrInvalid)
	}
	return j.Store.AddNote(ctx, domain.InvestmentNote{ID: uuid.Must(uuid.NewV7()).String(), Created: time.Now().UTC(), SnapshotID: snap.ID, BarSetID: set.ID, Reason: reason, Condition: condition, ReviewDate: input.ReviewDate})
}
