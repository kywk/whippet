package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func (p *Service) LockPlan(ctx context.Context, tx *sql.Tx, id string, access ...testcase.WorkspaceEditingAccess) (*Plan, testcase.DraftState, testcase.EditingSession, error) {
	var test, session string
	if err := readOwner(ctx, tx, id).Scan(&test, &session); err != nil {
		return nil, testcase.DraftState{}, testcase.EditingSession{}, core.DBError(err)
	}
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, test, session, access...)
	if err != nil {
		return nil, d, s, err
	}
	if err = p.RefreshOutcomesInTx(ctx, tx, test); err != nil {
		return nil, d, s, err
	}
	plan, err := lockByID(ctx, tx, id)
	return plan, d, s, err
}
func priorPlanOperation(ctx context.Context, tx *sql.Tx, id, operation string, revision int) (*Plan, error) {
	var raw []byte
	err := readPlanOperation(ctx, tx, id, operation, revision).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result Plan
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func savePlanOperation(ctx context.Context, tx *sql.Tx, plan *Plan, operation string, revision int) error {
	err := insertPlanOperation(ctx, tx, plan.ID, operation, revision, core.JSONText(plan))
	return err
}
func (p *Service) ConfirmPlan(ctx context.Context, id string, revision int) (*Plan, error) {
	return p.ConfirmPlanThrough(ctx, id, revision, "")
}

// An empty boundary confirms the remaining Plan; a Stage ID confirms only through that Stage.
func (p *Service) ConfirmPlanThrough(ctx context.Context, id string, revision int, through string) (*Plan, error) {
	if revision < 1 {
		return nil, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	plan, d, s, err := p.LockPlan(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	result, err := p.ConfirmLocked(ctx, tx, plan, d, s, revision, through)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
func (p *Service) ConfirmLocked(ctx context.Context, tx *sql.Tx, plan *Plan, d testcase.DraftState, s testcase.EditingSession, revision int, through string) (*Plan, error) {
	id := plan.ID
	prior, err := priorPlanOperation(ctx, tx, id, "confirm", revision)
	if err != nil {
		return nil, err
	}
	if prior != nil {
		if core.StringValue(prior.ThroughStageID) != through {
			return nil, core.ErrConflict
		}
		return prior, nil
	}
	if plan.Revision != revision || (plan.Status != "draft" && plan.Status != "confirmed") || plan.BaseRevision != d.Revision || plan.ContextRevision != s.ContextRevision {
		return nil, core.ErrConflict
	}
	boundary := -1
	firstPending := -1
	for i, stage := range plan.Stages {
		if stage.ID == through {
			boundary = i
		}
		if stage.Status != "ready" && firstPending < 0 {
			firstPending = i
		}
		if stage.Status == "ready" {
			if err = p.retryPriorStage(ctx, tx, plan, stage, s.WorkspaceID); err != nil {
				return nil, core.ErrConflict
			}
		}
	}
	if through != "" && (boundary < 0 || boundary < firstPending || firstPending < 0) {
		return nil, core.ErrConflict
	}
	plan.ThroughStageID = nil
	if through != "" {
		plan.ThroughStageID = &through
	}
	plan.Status = "running"
	plan.Revision++
	if err = startPlan(ctx, tx, plan.ID, plan.Revision, plan.ThroughStageID); err != nil {
		return nil, err
	}
	if err = p.advancePlanInTx(ctx, tx, plan, d, s); err != nil {
		return nil, err
	}
	if err = savePlanOperation(ctx, tx, plan, "confirm", revision); err != nil {
		return nil, err
	}
	return plan, nil
}
func (p *Service) CancelPlan(ctx context.Context, id string, revision int) (*Plan, error) {
	if revision < 1 {
		return nil, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	plan, _, _, err := p.LockPlan(ctx, tx, id, testcase.ExistingWorkspaceWork)
	if err != nil {
		return nil, err
	}
	prior, err := priorPlanOperation(ctx, tx, id, "cancel", revision)
	if err != nil {
		return nil, err
	}
	if prior != nil {
		return prior, tx.Commit()
	}
	if plan.Revision != revision || plan.Status == "done" || plan.Status == "stopped" && core.StringValue(plan.Error) != StageCheckpointPause {
		return nil, core.ErrConflict
	}
	result, err := p.CancelLocked(ctx, tx, plan)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
func (p *Service) CancelLocked(ctx context.Context, tx *sql.Tx, plan *Plan) (*Plan, error) {
	id, revision := plan.ID, plan.Revision
	var err error
	runs := []string{}
	if plan.ValidationRunID != nil {
		runs = append(runs, *plan.ValidationRunID)
	}
	for _, s := range plan.Stages {
		if s.AuthorRunID != nil {
			runs = append(runs, *s.AuthorRunID)
			var pending *string
			err := readModuleValidation(ctx, tx, *s.AuthorRunID).Scan(&pending)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			if pending != nil {
				runs = append(runs, *pending)
			}
		}
		if s.ValidationRunID != nil {
			runs = append(runs, *s.ValidationRunID)
		}
	}
	rows, err := listActiveSummaryRuns(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var run string
		if err = rows.Scan(&run); err != nil {
			rows.Close()
			return nil, err
		}
		runs = append(runs, run)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if err = p.runs.CancelPlanRun(ctx, tx, run); err != nil {
			return nil, err
		}
	}
	plan, err = cancelPlan(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err = savePlanOperation(ctx, tx, plan, "cancel", revision); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE interactive_execution SET state='cancelled',assignment_id=NULL,expires_at=NULL WHERE plan_id=$1", id)
	return plan, err
}

// No run lock is taken: completion commits before invoking this seam. Cancel
// locks Plan then Run, so using a run->plan lock order here would deadlock.
func (p *Service) RefreshOutcomes(ctx context.Context, test string) error {
	return refreshOutcomes(ctx, p.db, test)
}

func (p *Service) RefreshOutcomesInTx(ctx context.Context, tx *sql.Tx, test string) error {
	return refreshOutcomes(ctx, tx, test)
}

func (p *Service) composePlan(ctx context.Context, tx *sql.Tx, plan *Plan, d testcase.DraftState, s testcase.EditingSession) (*Plan, error) {
	var origin string
	if err := readScriptOrigin(ctx, tx, plan.ID).Scan(&origin); err != nil {
		return nil, err
	}
	script, stages, err := p.composeUseCase(ctx, tx, s.WorkspaceID, plan.Stages, plan.ID)
	if err != nil {
		return nil, err
	}
	if err := p.tests.SaveComposedRevision(ctx, tx, d, script, origin, stages); err != nil {
		return nil, err
	}
	d, err = p.tests.ReadDraftState(ctx, tx, d.TestID)
	if err != nil {
		return nil, err
	}
	bundle, err := p.runs.BuildValidationBundle(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	runID, err := p.tests.EnqueueValidationSnapshot(ctx, tx, d, bundle, testcase.ValidationSource{PlanID: plan.ID})
	if err != nil {
		return nil, err
	}
	run, err := p.runs.ReadRun(ctx, tx, runID)
	if err != nil {
		return nil, err
	}
	for i := range plan.Stages {
		plan.Stages[i].Status = "ready"
	}
	plan, err = saveComposition(ctx, tx, plan.ID, d.Revision, plan.Stages, run.ID)
	if err != nil {
		return nil, err
	}

	return plan, nil
}
