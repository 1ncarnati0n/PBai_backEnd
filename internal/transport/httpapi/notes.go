package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/1ncarnati0n/PBai_backEnd/internal/app"
	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

type notesOutput struct {
	Body struct {
		Notes []domain.InvestmentNote `json:"notes"`
	}
}
type createNoteInput struct {
	Account string `path:"account" maxLength:"64"`
	Body    app.NewNote
}
type reviewNoteInput struct {
	Account string `path:"account" maxLength:"64"`
	ID      string `path:"id" maxLength:"64"`
}

func registerNotes(api huma.API, d Deps) {
	const path = "/api/v1/accounts/{account}/notes"
	huma.Get(api, path, func(ctx context.Context, in *accountInput) (*notesOutput, error) {
		list, err := d.Journal.Store.Notes(ctx, in.Account)
		if err != nil {
			return nil, problem(ctx, err)
		}
		out := &notesOutput{}
		out.Body.Notes = list
		return out, nil
	})
	huma.Post(api, path, func(ctx context.Context, in *createNoteInput) (*struct{}, error) {
		if err := d.Journal.Save(ctx, in.Account, in.Body); err != nil {
			return nil, problem(ctx, err)
		}
		return nil, nil
	})
	huma.Post(api, path+"/{id}/review", func(ctx context.Context, in *reviewNoteInput) (*struct{}, error) {
		if err := d.Journal.Store.ReviewNote(ctx, in.Account, in.ID, time.Now().UTC()); err != nil {
			return nil, problem(ctx, err)
		}
		return nil, nil
	})
}
