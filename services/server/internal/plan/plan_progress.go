package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// planAdvance moves one running Plan forward inside its transaction.
type planAdvance struct {
	*Service
	tx            *sql.Tx
	plan          *Plan
	session       testcase.EditingSession
	archiveStatus workspace.ArchiveStatus
}

func (p *Service) advancePlanInTx(ctx context.Context, tx *sql.Tx, plan *Plan, d testcase.DraftState, session testcase.EditingSession) error {
	if plan.Status != "running" {
		return nil
	}
	a := &planAdvance{Service: p, tx: tx, plan: plan, session: session}
	if d.Revision != plan.BaseRevision || session.ContextRevision != plan.ContextRevision {
		return a.stop(ctx, "Use Case context changed")
	}
	var err error
	if a.archiveStatus, err = p.workspaces.LockWorkStatus(ctx, tx, session.WorkspaceID); err != nil {
		return err
	}
	boundary := planBoundary(plan)
	if plan.ThroughStageID != nil && boundary < 0 {
		return a.stop(ctx, "Plan execution boundary unavailable")
	}
	for i := 0; i <= boundary; i++ {
		if ready, err := a.advanceStage(ctx, i); !ready {
			return err
		}
	}
	if plan.ThroughStageID != nil {
		plan.Status = "confirmed"
		plan.Revision++
		return pauseAtBoundary(ctx, tx, plan.ID, plan.Revision, plan.Stages)
	}
	return a.compose(ctx, d)
}

// planBoundary is the last stage to run, or -1 when the named one is missing.
func planBoundary(plan *Plan) int {
	if plan.ThroughStageID == nil {
		return len(plan.Stages) - 1
	}
	boundary := -1
	for i, stage := range plan.Stages {
		if stage.ID == *plan.ThroughStageID {
			boundary = i
		}
	}
	return boundary
}

func (a *planAdvance) stop(ctx context.Context, message string) error {
	if message == "workspace_archiving" {
		if err := a.runs.RecordPlanArchiveProgress(ctx, a.tx, core.JSONText(a.plan.Stages)); err != nil {
			return err
		}
	}
	a.plan.Status = "stopped"
	a.plan.setError(&message)
	a.plan.Revision++
	return stopPlan(ctx, a.tx, a.plan.ID, message, a.plan.Revision, a.plan.Stages)
}

// advanceStage reports whether the next stage may be looked at. Otherwise this
// one is still working, or it stopped the Plan.
func (a *planAdvance) advanceStage(ctx context.Context, i int) (ready bool, err error) {
	stage := &a.plan.Stages[i]
	if stage.Status == "ready" {
		return true, nil
	}
	if stage.Action == "reuse" {
		stage.Status = "ready"
		return true, nil
	}
	if stage.Status == "pending" {
		return false, a.dispatchStage(ctx, i)
	}
	if stage.Status == "authoring" {
		if validating, err := a.collectCandidate(ctx, stage); !validating {
			return false, err
		}
	}
	if stage.Status == "validating" {
		return a.collectValidation(ctx, stage)
	}
	return true, nil
}

func (a *planAdvance) dispatchStage(ctx context.Context, i int) error {
	stage := &a.plan.Stages[i]
	if a.archiveStatus != workspace.Active {
		return a.stop(ctx, "workspace_archiving")
	}
	if external, err := externalPlan(ctx, a.tx, a.plan.ID); err != nil {
		return err
	} else if external {
		return waitModule(ctx, a.tx, a.plan, stage)
	}
	if err := startStageDispatch(ctx, a.tx); err != nil {
		return err
	}
	if _, err := a.DispatchModule(ctx, a.tx, a.plan, a.session.WorkspaceID, i); err != nil {
		if e := rollbackStageDispatch(ctx, a.tx); e != nil {
			return e
		}
		if errors.Is(err, core.ErrAgentUnavailable) {
			return err
		}
		stage.Status = "failed"
		return a.stop(ctx, "Module dispatch unavailable; check active editing session, slug and confirmed scope")
	}
	return nil
}

// collectCandidate binds a finished author's candidate and its validation Run.
func (a *planAdvance) collectCandidate(ctx context.Context, stage *PlanStage) (validating bool, err error) {
	if stage.AuthorRunID == nil {
		return false, a.stop(ctx, "Module author binding missing")
	}
	progress, err := a.runs.ReadPlanAuthorProgress(ctx, a.tx, *stage.AuthorRunID)
	if err != nil || !core.Terminal(progress.Status) {
		return false, err
	}
	if progress.Status != "succeeded" {
		stage.Status = "failed"
		if progress.Error == "workspace_archiving" {
			return false, a.stop(ctx, progress.Error)
		}
		return false, a.stop(ctx, "Module author did not succeed")
	}
	if !progress.Released {
		return false, nil
	}
	if len(progress.Partial) > 0 {
		return false, a.pauseAtCheckpoint(ctx, stage, progress.Partial)
	}
	var candidate string
	var revision int
	var validation *string
	var resolved bool
	if err := readCandidateValidation(ctx, a.tx, *stage.AuthorRunID, a.plan.ID, stage.ID).Scan(&candidate, &revision, &validation, &resolved); err != nil {
		return false, a.stop(ctx, "Module candidate unavailable")
	}
	if !resolved {
		return false, nil
	}
	if validation == nil {
		stage.Status = "failed"
		if a.archiveStatus != workspace.Active {
			return false, a.stop(ctx, "workspace_archiving")
		}
		return false, a.stop(ctx, "Module validation scope or revision changed")
	}
	stage.CandidateVersionID = &candidate
	stage.DraftRevision = &revision
	stage.ValidationRunID = validation
	stage.Status = "validating"
	if err := saveStages(ctx, a.tx, a.plan.ID, a.plan.Stages); err != nil {
		return false, err
	}
	return true, nil
}

func (a *planAdvance) pauseAtCheckpoint(ctx context.Context, stage *PlanStage, raw json.RawMessage) error {
	var partial author.AuthorPartial
	if json.Unmarshal(raw, &partial) != nil || partial.Reason != "checkpoint_saved" || partial.Checkpoint == nil || partial.Checkpoint.ModuleHash == nil || partial.AppliedRevision == nil {
		return a.stop(ctx, "Module checkpoint unavailable")
	}
	stage.DraftRevision = partial.AppliedRevision
	return a.stop(ctx, StageCheckpointPause)
}

// collectValidation accepts a stage only on evidence for exactly this candidate.
func (a *planAdvance) collectValidation(ctx context.Context, stage *PlanStage) (ready bool, err error) {
	if stage.ValidationRunID == nil || stage.CandidateVersionID == nil {
		return false, a.stop(ctx, "Module validation binding missing")
	}
	status, released, editing, err := a.runs.ReadPlanValidationProgress(ctx, a.tx, *stage.ValidationRunID)
	if err != nil || !core.Terminal(status) {
		return false, err
	}
	if status != "succeeded" {
		stage.Status = "failed"
		return false, a.stop(ctx, "Module validation did not succeed")
	}
	if !released {
		return false, nil
	}
	draft, session, err := a.tests.RequireEditingDraft(ctx, a.tx, stage.ModuleTestID, editing, testcase.ExistingWorkspaceWork)
	if err != nil {
		return false, a.stop(ctx, "Module editing session changed")
	}
	var revision int
	var contextRevision int64
	if err = readCandidateRevision(ctx, a.tx, *stage.CandidateVersionID).Scan(&revision, &contextRevision); err != nil {
		return false, err
	}
	if draft.Revision != revision || session.ContextRevision != contextRevision || draft.ValidationRunID == nil || *draft.ValidationRunID != *stage.ValidationRunID {
		return false, a.stop(ctx, "Module candidate changed")
	}
	proof, err := a.runs.ReadValidationProof(ctx, a.tx, draft, true)
	if err != nil || testcase.CheckPublication(revision, true, draft, proof) != nil {
		return false, a.stop(ctx, "Module validation evidence unavailable")
	}
	stage.Status = "ready"
	return true, nil
}

func (a *planAdvance) compose(ctx context.Context, d testcase.DraftState) error {
	if a.archiveStatus != workspace.Active {
		return a.stop(ctx, "workspace_archiving")
	}
	if err := saveStages(ctx, a.tx, a.plan.ID, a.plan.Stages); err != nil {
		return err
	}
	if err := startComposition(ctx, a.tx); err != nil {
		return err
	}
	composed, err := a.composePlan(ctx, a.tx, a.plan, d, a.session)
	if err != nil {
		if e := rollbackComposition(ctx, a.tx); e != nil {
			return e
		}
		if errors.Is(err, core.ErrAgentUnavailable) {
			return err
		}
		return a.stop(ctx, "Compose scope, candidate or validation binding unavailable")
	}
	*a.plan = *composed
	_, err = a.tx.ExecContext(ctx, `UPDATE interactive_execution SET state='validating',plan_revision=$2,validation_run_id=$3,stage_id=NULL,assignment_id=NULL,candidate_id=NULL,expires_at=NULL WHERE plan_id=$1 AND state!='cancelled'`, a.plan.ID, a.plan.Revision, a.plan.ValidationRunID)
	return err
}

type planRunWork struct {
	runID                     string
	testID, sessionID, planID *string
}

func (p *Service) planWorkForRuns(ctx context.Context, runIDs []string) ([]planRunWork, error) {
	rows, err := listPlanWork(ctx, p.db, runIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var work []planRunWork
	for rows.Next() {
		var item planRunWork
		if err := rows.Scan(&item.runID, &item.testID, &item.sessionID, &item.planID); err != nil {
			return nil, err
		}
		work = append(work, item)
	}
	return work, rows.Err()
}

func (p *Service) ProgressWork(ctx context.Context, runIDs, planIDs []string) error {
	plans := make(map[string]struct{}, len(planIDs))
	for _, id := range planIDs {
		plans[id] = struct{}{}
	}
	var errs error
	if len(runIDs) != 0 {
		work, err := p.planWorkForRuns(ctx, runIDs)
		errs = err
		for _, item := range work {
			if item.testID != nil {
				errs = errors.Join(errs, p.ScheduleModuleValidation(ctx, item.runID, *item.testID, *item.sessionID))
			}
			if item.planID != nil {
				plans[*item.planID] = struct{}{}
			}
		}
	}
	ids := make([]string, 0, len(plans))
	for id := range plans {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		errs = errors.Join(errs, p.ProgressPlan(ctx, id))
	}
	return errs
}

func (p *Service) ProgressPlan(ctx context.Context, id string) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan, d, s, err := p.LockPlan(ctx, tx, id, testcase.ExistingWorkspaceWork)
	if err == nil && plan.Status == "composed" {
		// Evidence conflicts leave validation intact. Never commit a partial enqueue.
		_, err = p.ensureSummary(ctx, tx, plan, d, s, false)
		if errors.Is(err, core.ErrConflict) || errors.Is(err, core.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	if err == nil && plan.Status == "running" {
		err = p.advancePlanInTx(ctx, tx, plan, d, s)
	}
	if errors.Is(err, core.ErrConflict) || errors.Is(err, core.ErrNotFound) {
		err = stopOrphanedPlan(ctx, tx, id)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

const (
	RecoveryBatch        = 32
	planRecoveryInterval = time.Second
)

type RecoveryCursor struct {
	ID   string
	kind int
}

// Durable work can outlive the Manager connection or the previous Server.
// A rotating cursor lets one bounded sweep reach past unfinished Plans.
func (p *Service) RunRecovery(ctx context.Context, log *slog.Logger) {
	ticker := time.NewTicker(planRecoveryInterval)
	defer ticker.Stop()
	var cursor RecoveryCursor
	for ctx.Err() == nil {
		step, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := p.RecoverWork(step, &cursor)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Error("recover plan progress", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *Service) RecoverWork(ctx context.Context, cursor *RecoveryCursor) error {
	rows, err := listRecoveryWork(ctx, p.db, cursor.ID, cursor.kind, RecoveryBatch)
	if err != nil {
		return err
	}
	defer rows.Close()
	var runIDs, planIDs []string
	var last RecoveryCursor
	for rows.Next() {
		if err := rows.Scan(&last.ID, &last.kind); err != nil {
			return err
		}
		if last.kind == 0 {
			planIDs = append(planIDs, last.ID)
		} else {
			runIDs = append(runIDs, last.ID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if len(runIDs)+len(planIDs) < RecoveryBatch {
		last = RecoveryCursor{}
	}
	*cursor = last
	return p.ProgressWork(ctx, runIDs, planIDs)
}
func (p *Service) StopWorkspaceFollowups(ctx context.Context, tx *sql.Tx, id string) error {
	if err := resolveWorkspaceModuleRequests(ctx, tx, id); err != nil {
		return err
	}
	rows, err := stopWorkspacePlans(ctx, tx, id)
	if err != nil {
		return err
	}
	var plans [][]byte
	for rows.Next() {
		var stages []byte
		if err := rows.Scan(&stages); err != nil {
			rows.Close()
			return err
		}
		plans = append(plans, stages)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, stages := range plans {
		if err := p.runs.RecordPlanArchiveProgress(ctx, tx, string(stages)); err != nil {
			return err
		}
	}
	return nil
}
