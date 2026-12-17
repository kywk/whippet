package assembly

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type testcaseRuns struct{ runs **run.Service }

func (r testcaseRuns) BuildValidationBundle(ctx context.Context, q core.QueryDB, d testcase.DraftState) (testcase.ValidationBundle, error) {
	return (*r.runs).BuildValidationBundle(ctx, q, d)
}

func (r testcaseRuns) InsertValidationRun(ctx context.Context, tx *sql.Tx, input testcase.ValidationRun) error {
	return (*r.runs).InsertValidationRun(ctx, tx, input)
}

func (r testcaseRuns) ReadValidationProof(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, lock bool) (testcase.PublicationProof, error) {
	return (*r.runs).ReadValidationProof(ctx, tx, draft, lock)
}

func (r testcaseRuns) RunReclaimed(ctx context.Context, q core.QueryDB, id string) bool {
	return run.RunReclaimed(ctx, q, id)
}

func (r testcaseRuns) PendingEditingRuns(ctx context.Context, q core.QueryDB, id string) ([]string, bool, error) {
	return (*r.runs).PendingEditingRuns(ctx, q, id)
}

func (r testcaseRuns) HasPendingEditingRuns(ctx context.Context, q core.QueryDB, id string) (bool, error) {
	return (*r.runs).HasPendingEditingRuns(ctx, q, id)
}

func (r testcaseRuns) CancelEditingRuns(ctx context.Context, tx *sql.Tx, id string) error {
	return (*r.runs).CancelEditingRuns(ctx, tx, id)
}

func (p *services) admitTestcaseValidation(ctx context.Context, tx *sql.Tx, workspace string, source testcase.ValidationSource) (func(string) error, error) {
	// A workspace whose QA instance lists validate in its execution policy delegates formal validation:
	// the Run is sealed into a validation job for that instance and never reaches a Manager (AA-11).
	if p.AgentRouter != nil {
		dv := run.DelegatedValidation{Router: p.AgentRouter}
		if instance, ok, err := dv.Pick(ctx, tx, workspace); err != nil {
			return nil, err
		} else if ok {
			return func(id string) error { return dv.Issue(ctx, tx, id, instance) }, nil
		}
	}
	admission, err := p.managedValidation(ctx, tx, workspace, validationSource{authorRunID: source.AuthorRunID, planID: source.PlanID})
	if err != nil || admission == nil {
		return nil, err
	}
	return func(id string) error { return p.Corgi.SaveDispatch(ctx, tx, *admission, id, workspace) }, nil
}

func testcaseValidationSource(source validationSource) testcase.ValidationSource {
	out := testcase.ValidationSource{AuthorRunID: source.authorRunID, PlanID: source.planID}
	if source.reportPreview != nil {
		out.ReportPreview = json.RawMessage(core.JSONText(source.reportPreview))
	}
	return out
}

func readRunInTx(ctx context.Context, tx *sql.Tx, id string) (run.Run, error) {
	return run.Read(ctx, tx, id)
}

func (p *services) enqueueValidation(ctx context.Context, tx *sql.Tx, draft testcase.DraftState, source validationSource) (run.Run, error) {
	id, err := p.TestcaseService.EnqueueValidation(ctx, tx, draft, testcaseValidationSource(source))
	if err != nil {
		return run.Run{}, err
	}
	return readRunInTx(ctx, tx, id)
}
