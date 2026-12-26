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

func (p *Service) advancePlanInTx(ctx context.Context, tx *sql.Tx, plan *Plan, d testcase.DraftState, session testcase.EditingSession) error {
	stop := func(message string) error {
		if message == "workspace_archiving" {
			if err := p.runs.RecordPlanArchiveProgress(ctx, tx, core.JSONText(plan.Stages)); err != nil {
				return err
			}
		}
		plan.Status = "stopped"
		plan.Error = &message
		plan.Revision++
		err := stopPlan(ctx, tx, plan.ID, message, plan.Revision, plan.Stages)
		return err
	}
	if plan.Status != "running" {
		return nil
	}
	if d.Revision != plan.BaseRevision || session.ContextRevision != plan.ContextRevision {
		return stop("Use Case context changed")
	}
	archiveStatus, err := p.workspaces.LockWorkStatus(ctx, tx, session.WorkspaceID)
	if err != nil {
		return err
	}
	boundary := len(plan.Stages) - 1
	if plan.ThroughStageID != nil {
		boundary = -1
		for i, stage := range plan.Stages {
			if stage.ID == *plan.ThroughStageID {
				boundary = i
			}
		}
		if boundary < 0 {
			return stop("Plan execution boundary unavailable")
		}
	}
	for i := 0; i <= boundary; i++ {
		stage := &plan.Stages[i]
		if stage.Status == "ready" {
			continue
		}
		if stage.Action == "reuse" {
			stage.Status = "ready"
			continue
		}
		if stage.Status == "pending" {
			if archiveStatus != workspace.Active {
				return stop("workspace_archiving")
			}
			if external, e := externalPlan(ctx, tx, plan.ID); e != nil {
				return e
			} else if external {
				return waitModule(ctx, tx, plan, stage)
			}
			if err := startStageDispatch(ctx, tx); err != nil {
				return err
			}
			_, err := p.DispatchModule(ctx, tx, plan, session.WorkspaceID, i)
			if err != nil {
				if e := rollbackStageDispatch(ctx, tx); e != nil {
					return e
				}
				if errors.Is(err, core.ErrAgentUnavailable) {
					return err
				}
				stage.Status = "failed"
				return stop("Module dispatch unavailable; check active editing session, slug and confirmed scope")
			}
			return nil
		}
		if stage.Status == "authoring" {
			if stage.AuthorRunID == nil {
				return stop("Module author binding missing")
			}
			progress, err := p.runs.ReadPlanAuthorProgress(ctx, tx, *stage.AuthorRunID)
			if err != nil {
				return err
			}
			if !core.Terminal(progress.Status) {
				return nil
			}
			if progress.Status != "succeeded" {
				stage.Status = "failed"
				if progress.Error == "workspace_archiving" {
					return stop(progress.Error)
				}
				return stop("Module author did not succeed")
			}
			if !progress.Released {
				return nil
			}
			if len(progress.Partial) > 0 {
				var partial author.AuthorPartial
				if json.Unmarshal(progress.Partial, &partial) != nil || partial.Reason != "checkpoint_saved" || partial.Checkpoint == nil || partial.Checkpoint.ModuleHash == nil || partial.AppliedRevision == nil {
					return stop("Module checkpoint unavailable")
				}
				stage.DraftRevision = partial.AppliedRevision
				return stop(StageCheckpointPause)
			}
			var candidate string
			var revision int
			var validation *string
			var resolved bool
			if err := readCandidateValidation(ctx, tx, *stage.AuthorRunID, plan.ID, stage.ID).Scan(&candidate, &revision, &validation, &resolved); err != nil {
				return stop("Module candidate unavailable")
			}
			if !resolved {
				return nil
			}
			if validation == nil {
				stage.Status = "failed"
				if archiveStatus != workspace.Active {
					return stop("workspace_archiving")
				}
				return stop("Module validation scope or revision changed")
			}
			stage.CandidateVersionID = &candidate
			stage.DraftRevision = &revision
			stage.ValidationRunID = validation
			stage.Status = "validating"
			if err := saveStages(ctx, tx, plan.ID, plan.Stages); err != nil {
				return err
			}
		}
		if stage.Status == "validating" {
			if stage.ValidationRunID == nil || stage.CandidateVersionID == nil {
				return stop("Module validation binding missing")
			}
			status, released, editing, err := p.runs.ReadPlanValidationProgress(ctx, tx, *stage.ValidationRunID)
			if err != nil {
				return err
			}
			if !core.Terminal(status) {
				return nil
			}
			if status != "succeeded" {
				stage.Status = "failed"
				return stop("Module validation did not succeed")
			}
			if !released {
				return nil
			}
			md, ms, err := p.tests.RequireEditingDraft(ctx, tx, stage.ModuleTestID, editing, testcase.ExistingWorkspaceWork)
			if err != nil {
				return stop("Module editing session changed")
			}
			var revision int
			var contextRevision int64
			if err = readCandidateRevision(ctx, tx, *stage.CandidateVersionID).Scan(&revision, &contextRevision); err != nil {
				return err
			}
			if md.Revision != revision || ms.ContextRevision != contextRevision || md.ValidationRunID == nil || *md.ValidationRunID != *stage.ValidationRunID {
				return stop("Module candidate changed")
			}
			proof, err := p.runs.ReadValidationProof(ctx, tx, md, true)
			if err != nil || testcase.CheckPublication(revision, true, md, proof) != nil {
				return stop("Module validation evidence unavailable")
			}
			stage.Status = "ready"
		}
	}
	if plan.ThroughStageID != nil {
		plan.Status = "confirmed"
		plan.Revision++
		err := pauseAtBoundary(ctx, tx, plan.ID, plan.Revision, plan.Stages)
		return err
	}
	if archiveStatus != workspace.Active {
		return stop("workspace_archiving")
	}
	if err := saveStages(ctx, tx, plan.ID, plan.Stages); err != nil {
		return err
	}
	if err := startComposition(ctx, tx); err != nil {
		return err
	}
	composed, err := p.composePlan(ctx, tx, plan, d, session)
	if err != nil {
		if e := rollbackComposition(ctx, tx); e != nil {
			return e
		}
		if errors.Is(err, core.ErrAgentUnavailable) {
			return err
		}
		return stop("Compose scope, candidate or validation binding unavailable")
	}
	*plan = *composed
	_, err = tx.ExecContext(ctx, `UPDATE interactive_execution SET state='validating',plan_revision=$2,validation_run_id=$3,stage_id=NULL,assignment_id=NULL,candidate_id=NULL,expires_at=NULL WHERE plan_id=$1 AND state!='cancelled'`, plan.ID, plan.Revision, plan.ValidationRunID)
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
