package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/customreport"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func (p *services) withCustomReport() {
	service := customreport.NewService(p.DB, customReportDrafts{}, p.RunService, p.enqueueCustomReportPreview)
	p.customReports = service
}

type customReportDrafts struct{}

func (customReportDrafts) LockDraft(ctx context.Context, tx *sql.Tx, testID, sessionID string) (testcase.DraftState, error) {
	draft, _, err := testcase.RequireEditingDraft(ctx, tx, testID, sessionID)
	return draft, err
}

func (customReportDrafts) TestKind(ctx context.Context, q core.QueryDB, id string) (string, error) {
	return testcase.TestKind(ctx, q, id)
}

func (customReportDrafts) SourceReportSettings(ctx context.Context, q core.QueryDB, id string) ([]byte, error) {
	return testcase.SourceReportSettings(ctx, q, id)
}

func (p *services) enqueueCustomReportPreview(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, settings *rundomain.CustomReportSettings, authorRunID string) (string, error) {
	evidence, err := p.enqueueValidation(ctx, tx, draft, validationSource{authorRunID: authorRunID, reportPreview: settings})
	return evidence.ID, err
}

func (p *services) customReportForPublication(ctx context.Context, tx *sql.Tx, draft testcase.DraftState) (any, *string, error) {
	return p.customReports.ForPublication(ctx, tx, draft)
}

type authorReports struct{ reports **customreport.Service }

func (a authorReports) ReadSession(ctx context.Context, q core.QueryDB, draft testcase.DraftState) (author.CustomReportSession, error) {
	state, err := (*a.reports).ReadSession(ctx, q, draft)
	return author.CustomReportSession(state), err
}

func (a authorReports) ApplyTool(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, report *author.CustomReportSession, run, name string, args []byte) (any, error) {
	return (*a.reports).ApplyTool(ctx, tx, draft, (*customreport.SessionState)(report), run, name, args)
}
