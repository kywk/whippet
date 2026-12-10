package server

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type testcaseRuns struct{ store *Postgres }

func (r testcaseRuns) BuildValidationBundle(ctx context.Context, q queryDB, d draftState) (testcase.ValidationBundle, error) {
	return r.store.RunService.BuildValidationBundle(ctx, q, d)
}

func (r testcaseRuns) InsertValidationRun(ctx context.Context, tx *sql.Tx, input testcase.ValidationRun) error {
	return r.store.RunService.InsertValidationRun(ctx, tx, input)
}

func (r testcaseRuns) ReadValidationProof(ctx context.Context, tx *sql.Tx, draft draftState, lock bool) (validationEvidence, error) {
	return r.store.RunService.ReadValidationProof(ctx, tx, draft, lock)
}

func (r testcaseRuns) RunReclaimed(ctx context.Context, q queryDB, id string) bool {
	return run.RunReclaimed(ctx, q, id)
}

func (r testcaseRuns) PendingEditingRuns(ctx context.Context, q queryDB, id string) ([]string, bool, error) {
	return r.store.RunService.PendingEditingRuns(ctx, q, id)
}

func (r testcaseRuns) HasPendingEditingRuns(ctx context.Context, q queryDB, id string) (bool, error) {
	return r.store.RunService.HasPendingEditingRuns(ctx, q, id)
}

func (r testcaseRuns) CancelEditingRuns(ctx context.Context, tx *sql.Tx, id string) error {
	return r.store.RunService.CancelEditingRuns(ctx, tx, id)
}

func (p *Postgres) admitTestcaseValidation(ctx context.Context, tx *sql.Tx, workspace string, source testcase.ValidationSource) (func(string) error, error) {
	admission, err := p.gatewayValidationAdmission(ctx, tx, workspace, validationSource{authorRunID: source.AuthorRunID, planID: source.PlanID})
	if err != nil || admission == nil {
		return nil, err
	}
	return func(id string) error { return p.saveGatewayDispatch(ctx, tx, *admission, id, workspace) }, nil
}

func testcaseValidationSource(source validationSource) testcase.ValidationSource {
	out := testcase.ValidationSource{AuthorRunID: source.authorRunID, PlanID: source.planID}
	if source.reportPreview != nil {
		out.ReportPreview = json.RawMessage(jsonText(source.reportPreview))
	}
	return out
}

func readRunInTx(ctx context.Context, tx *sql.Tx, id string) (Run, error) {
	return run.Read(ctx, tx, id)
}

func (p *Postgres) ValidateDraft(ctx context.Context, testID, sessionID string, revision int) (Run, error) {
	var run Run
	err := p.TestcaseService.ValidateDraft(ctx, testID, sessionID, revision, func(id string, tx *sql.Tx) error {
		var err error
		run, err = readRunInTx(ctx, tx, id)
		return err
	})
	if err != nil {
		return Run{}, err
	}
	return run, nil
}

func (p *Postgres) enqueueValidation(ctx context.Context, tx *sql.Tx, draft draftState, source validationSource) (Run, error) {
	id, err := p.EnqueueValidation(ctx, tx, draft, testcaseValidationSource(source))
	if err != nil {
		return Run{}, err
	}
	return readRunInTx(ctx, tx, id)
}

func (p *Postgres) enqueueValidationSnapshot(ctx context.Context, tx *sql.Tx, draft draftState, bundle *RunBundle, source validationSource) (Run, error) {
	var input testcase.ValidationBundle
	if bundle != nil {
		input = bundle
	}
	id, err := p.EnqueueValidationSnapshot(ctx, tx, draft, input, testcaseValidationSource(source))
	if err != nil {
		return Run{}, err
	}
	return readRunInTx(ctx, tx, id)
}
