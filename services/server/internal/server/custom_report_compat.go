package server

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

const reportConfigure = customreport.Configure

type customReportAuthoring interface {
	ReadSession(context.Context, queryDB, draftState) (customreport.SessionState, error)
	ApplyTool(context.Context, *sql.Tx, draftState, *customreport.SessionState, string, string, json.RawMessage) (any, error)
}

type customReportServices struct {
	http           customReportAPI
	authoring      customReportAuthoring
	forPublication testcase.PublicationReportReader
}

func (p *Postgres) withCustomReport() {
	service := customreport.NewService(p.DB, customReportDrafts{}, p.RunService, p.enqueueCustomReportPreview)
	p.customReports = customReportServices{http: service, authoring: service, forPublication: service.ForPublication}
}

type customReportDrafts struct{}

func (customReportDrafts) LockDraft(ctx context.Context, tx *sql.Tx, testID, sessionID string) (draftState, error) {
	draft, _, err := testcase.RequireEditingDraft(ctx, tx, testID, sessionID)
	return draft, err
}

func (customReportDrafts) TestKind(ctx context.Context, q queryDB, id string) (string, error) {
	return testcase.TestKind(ctx, q, id)
}

func (customReportDrafts) SourceReportSettings(ctx context.Context, q queryDB, id string) ([]byte, error) {
	return testcase.SourceReportSettings(ctx, q, id)
}

func (p *Postgres) enqueueCustomReportPreview(ctx context.Context, tx *sql.Tx, draft draftState, settings *customReportSettings, authorRunID string) (string, error) {
	evidence, err := p.enqueueValidation(ctx, tx, draft, validationSource{authorRunID: authorRunID, reportPreview: settings})
	return evidence.ID, err
}

func (p *Postgres) customReportForPublication(ctx context.Context, tx *sql.Tx, draft draftState) (any, *string, error) {
	return p.customReports.forPublication(ctx, tx, draft)
}

type authorReports struct{ store *Postgres }

func (a authorReports) ReadSession(ctx context.Context, q queryDB, draft draftState) (author.CustomReportSession, error) {
	state, err := a.store.customReports.authoring.ReadSession(ctx, q, draft)
	return author.CustomReportSession(state), err
}

func (a authorReports) ApplyTool(ctx context.Context, tx *sql.Tx, draft draftState, report *author.CustomReportSession, run, name string, args []byte) (any, error) {
	return a.store.customReports.authoring.ApplyTool(ctx, tx, draft, (*customreport.SessionState)(report), run, name, args)
}
