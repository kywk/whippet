package server

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type testcaseRuns struct{ store *Postgres }

type testcaseBundle struct{ *RunBundle }

func (b testcaseBundle) Hash() (string, error) { return b.hash() }
func (b testcaseBundle) Entry() string         { return b.entry() }
func (b testcaseBundle) Origin() string        { return b.origin() }
func (b testcaseBundle) FilesJSON() string     { return jsonText(b.Files) }
func (b testcaseBundle) MetadataJSON() string  { return b.metadata() }
func (b testcaseBundle) HasModule() bool       { return b.Module != nil }

func asTestcaseBundle(bundle *RunBundle) testcase.ValidationBundle {
	if bundle == nil {
		return nil
	}
	return testcaseBundle{bundle}
}

func (testcaseRuns) BuildValidationBundle(ctx context.Context, q queryDB, d draftState) (testcase.ValidationBundle, error) {
	bundle, err := bundleForDraft(ctx, q, d)
	return asTestcaseBundle(bundle), err
}

func (testcaseRuns) InsertValidationRun(ctx context.Context, tx *sql.Tx, run testcase.ValidationRun) error {
	d := run.Draft
	_, err := tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,kind,draft_revision,script_snapshot,script_hash,timeout_ms,workspace_settings,editing_session_id,workspace_id,workspace_context,script_origin,authorization_revision,scope_proposal_id,files_snapshot,bundle_hash,bundle_metadata,custom_report)
 SELECT $1,$2,'validation',$3,$4,$5,$6,$7,$8,workspace_id,$9,$10,$11,$12,$13,$14,$15,$16 FROM tests WHERE id=$2`, run.ID, d.TestID, d.Revision, run.Script, run.Hash, d.TimeoutMS, workspacedomain.SettingsJSON(d.WorkspaceSettings), d.EditingSessionID, jsonText(d.WorkspaceContext), run.Origin, run.AuthorizationRevision, run.ScopeProposalID, run.Files, run.BundleHash, run.Metadata, run.Report)
	return err
}

func (r testcaseRuns) ReadValidationProof(ctx context.Context, tx *sql.Tx, draft draftState, lock bool) (validationEvidence, error) {
	return r.store.readValidationProof(ctx, tx, draft, lock)
}

func (testcaseRuns) RunReclaimed(ctx context.Context, q queryDB, id string) bool {
	return runReclaimed(ctx, q, id)
}

const pendingEditingRun = `(status NOT IN ('succeeded','failed','cancelled','timed_out','interrupted') OR NOT slot_released)`

func (testcaseRuns) PendingEditingRuns(ctx context.Context, q queryDB, sessionID string) ([]string, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,NOT slot_released FROM runs WHERE editing_session_id=$1 AND `+pendingEditingRun+` ORDER BY queue_seq`, sessionID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var ids []string
	var reclaimPending bool
	for rows.Next() {
		var id string
		var occupied bool
		if err := rows.Scan(&id, &occupied); err != nil {
			return ids, reclaimPending, err
		}
		ids = append(ids, id)
		reclaimPending = reclaimPending || occupied
	}
	return ids, reclaimPending, rows.Err()
}

func (testcaseRuns) HasPendingEditingRuns(ctx context.Context, q queryDB, sessionID string) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE editing_session_id=$1 AND `+pendingEditingRun+`)`, sessionID).Scan(&pending)
	return pending, err
}

func (testcaseRuns) CancelEditingRuns(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END,
          finished_at=CASE WHEN status='queued' THEN now() ELSE finished_at END WHERE editing_session_id=$1
          AND status IN ('queued','dispatched','running','collecting')`, id)
	return err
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
	return scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, id))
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
	id, err := p.EnqueueValidationSnapshot(ctx, tx, draft, asTestcaseBundle(bundle), testcaseValidationSource(source))
	if err != nil {
		return Run{}, err
	}
	return readRunInTx(ctx, tx, id)
}
