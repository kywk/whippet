package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/lib/pq"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Postgres) advancePlanInTx(ctx context.Context, tx *sql.Tx, plan *Plan, d draftState, session EditingSession) error {
	stop := func(message string) error {
		if message == "workspace_archiving" {
			if err := recordPlanArchiveProgress(ctx, tx, jsonText(plan.Stages)); err != nil {
				return err
			}
		}
		plan.Status = "stopped"
		plan.Error = &message
		plan.Revision++
		_, err := tx.ExecContext(ctx, `UPDATE plans SET status='stopped',error=$2,revision=$3,stages=$4 WHERE id=$1`, plan.ID, message, plan.Revision, jsonText(plan.Stages))
		return err
	}
	if plan.Status != "running" {
		return nil
	}
	if d.Revision != plan.BaseRevision || session.ContextRevision != plan.ContextRevision {
		return stop("Use Case context changed")
	}
	archiveStatus, err := workspacedomain.LockWorkStatus(ctx, tx, session.WorkspaceID)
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
	for i := range plan.Stages {
		if i > boundary {
			plan.Status = "confirmed"
			plan.Revision++
			_, err := tx.ExecContext(ctx, `UPDATE plans SET status='confirmed',revision=$2,stages=$3 WHERE id=$1`, plan.ID, plan.Revision, jsonText(plan.Stages))
			return err
		}
		stage := &plan.Stages[i]
		if stage.Status == "ready" {
			continue
		}
		if stage.Action == "reuse" {
			stage.Status = "ready"
			continue
		}
		if stage.Status == "pending" {
			if archiveStatus != workspaceActive {
				return stop("workspace_archiving")
			}
			if _, err := tx.ExecContext(ctx, "SAVEPOINT stage_dispatch"); err != nil {
				return err
			}
			_, err := p.dispatchPlanModule(ctx, tx, plan, session.WorkspaceID, i)
			if err != nil {
				if _, e := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT stage_dispatch"); e != nil {
					return e
				}
				if errors.Is(err, errGatewayUnavailable) {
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
			var status, reason string
			var released bool
			var partialRaw []byte
			if err := tx.QueryRowContext(ctx, `SELECT status,slot_released,author_partial,COALESCE(error,'') FROM runs WHERE id=$1`, *stage.AuthorRunID).Scan(&status, &released, &partialRaw, &reason); err != nil {
				return err
			}
			if !Terminal(status) {
				return nil
			}
			if status != "succeeded" {
				stage.Status = "failed"
				if reason == "workspace_archiving" {
					return stop(reason)
				}
				return stop("Module author did not succeed")
			}
			if !released {
				return nil
			}
			if len(partialRaw) > 0 {
				var partial AuthorPartial
				if json.Unmarshal(partialRaw, &partial) != nil || partial.Reason != "checkpoint_saved" || partial.Checkpoint == nil || partial.Checkpoint.ModuleHash == nil || partial.AppliedRevision == nil {
					return stop("Module checkpoint unavailable")
				}
				stage.DraftRevision = partial.AppliedRevision
				return stop(stageCheckpointPause)
			}
			var candidate string
			var revision int
			var validation *string
			var resolved bool
			if err := tx.QueryRowContext(ctx, `SELECT c.id,c.revision,q.validation_run_id,q.resolved FROM plan_module_candidates c JOIN module_validation_requests q ON q.source_run_id=c.source_run_id WHERE c.source_run_id=$1 AND c.plan_id=$2 AND c.stage_id=$3`, *stage.AuthorRunID, plan.ID, stage.ID).Scan(&candidate, &revision, &validation, &resolved); err != nil {
				return stop("Module candidate unavailable")
			}
			if !resolved {
				return nil
			}
			if validation == nil {
				stage.Status = "failed"
				if archiveStatus != workspaceActive {
					return stop("workspace_archiving")
				}
				return stop("Module validation scope or revision changed")
			}
			stage.CandidateVersionID = &candidate
			stage.DraftRevision = &revision
			stage.ValidationRunID = validation
			stage.Status = "validating"
			if _, err := tx.ExecContext(ctx, `UPDATE plans SET stages=$2 WHERE id=$1`, plan.ID, jsonText(plan.Stages)); err != nil {
				return err
			}
		}
		if stage.Status == "validating" {
			if stage.ValidationRunID == nil || stage.CandidateVersionID == nil {
				return stop("Module validation binding missing")
			}
			var status, editing string
			var released bool
			if err := tx.QueryRowContext(ctx, `SELECT status,slot_released,editing_session_id FROM runs WHERE id=$1`, *stage.ValidationRunID).Scan(&status, &released, &editing); err != nil {
				return err
			}
			if !Terminal(status) {
				return nil
			}
			if status != "succeeded" {
				stage.Status = "failed"
				return stop("Module validation did not succeed")
			}
			if !released {
				return nil
			}
			md, ms, err := requireEditingDraft(ctx, tx, stage.ModuleTestID, editing, existingWorkspaceWork)
			if err != nil {
				return stop("Module editing session changed")
			}
			var revision int
			var contextRevision int64
			if err = tx.QueryRowContext(ctx, `SELECT revision,context_revision FROM plan_module_candidates WHERE id=$1`, *stage.CandidateVersionID).Scan(&revision, &contextRevision); err != nil {
				return err
			}
			if md.Revision != revision || ms.ContextRevision != contextRevision || md.ValidationRunID == nil || *md.ValidationRunID != *stage.ValidationRunID {
				return stop("Module candidate changed")
			}
			proof, err := p.validationProof(ctx, tx, md)
			if err != nil || checkPublication(revision, true, md, proof) != nil {
				return stop("Module validation evidence unavailable")
			}
			stage.Status = "ready"
		}
	}
	if archiveStatus != workspaceActive {
		return stop("workspace_archiving")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE plans SET stages=$2 WHERE id=$1`, plan.ID, jsonText(plan.Stages)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT compose_candidate"); err != nil {
		return err
	}
	composed, err := p.composePlan(ctx, tx, plan, d, session)
	if err != nil {
		if _, e := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT compose_candidate"); e != nil {
			return e
		}
		if errors.Is(err, errGatewayUnavailable) {
			return err
		}
		return stop("Compose scope, candidate or validation binding unavailable")
	}
	*plan = *composed
	return nil
}

type planRunWork struct {
	runID                     string
	testID, sessionID, planID *string
}

func (p *Postgres) planWorkForRuns(ctx context.Context, runIDs []string) ([]planRunWork, error) {
	rows, err := p.DB.QueryContext(ctx, `SELECT r.id,q.test_id,q.editing_session_id,
 COALESCE(r.author_payload->'platform'->>'planId',c.plan_id::text)
 FROM runs r
 LEFT JOIN module_validation_requests q ON q.source_run_id=r.id AND NOT q.resolved AND r.slot_released AND r.status='succeeded'
 LEFT JOIN module_validation_requests v ON v.validation_run_id=r.id
 LEFT JOIN plan_module_candidates c ON c.source_run_id=v.source_run_id
 WHERE r.id=ANY($1::uuid[]) AND r.kind IN ('author','validation')
 AND (r.status IN ('failed','cancelled','timed_out','interrupted') OR (r.status='succeeded' AND r.slot_released))
 ORDER BY r.id`, pq.Array(runIDs))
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

func (p *Postgres) progressPlanWork(ctx context.Context, runIDs, planIDs []string) error {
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
				errs = errors.Join(errs, p.scheduleModuleValidation(ctx, item.runID, *item.testID, *item.sessionID))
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
		errs = errors.Join(errs, p.progressPlan(ctx, id))
	}
	return errs
}

func (p *Postgres) progressPlan(ctx context.Context, id string) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	plan, d, s, err := lockPlan(ctx, tx, id, existingWorkspaceWork)
	if err == nil && plan.Status == "running" {
		err = p.advancePlanInTx(ctx, tx, plan, d, s)
	}
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		_, err = tx.ExecContext(ctx, `WITH stopped AS (
 UPDATE plans SET status='stopped',revision=revision+1,error='Owning editing session changed'
 WHERE id=$1 AND status='running' RETURNING id::text AS id
 ) UPDATE runs r SET status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END
 FROM stopped s WHERE r.status IN ('queued','dispatched','running','collecting')
 AND (r.author_payload->'platform'->>'planId'=s.id OR r.id IN (
 SELECT q.validation_run_id FROM module_validation_requests q JOIN runs source ON source.id=q.source_run_id
 WHERE source.author_payload->'platform'->>'planId'=s.id))`, id)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

const (
	planRecoveryBatch    = 32
	planRecoveryInterval = 10 * time.Second
)

type planRecoveryCursor struct {
	id   string
	kind int
}

// Durable work can outlive the Manager connection or the previous Server.
// A rotating cursor lets one bounded sweep reach past unfinished Plans.
func (e *Engine) runPlanRecovery(ctx context.Context, p *Postgres) {
	ticker := time.NewTicker(planRecoveryInterval)
	defer ticker.Stop()
	var cursor planRecoveryCursor
	for ctx.Err() == nil {
		step, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := p.recoverPlanWork(step, &cursor)
		cancel()
		if err != nil && ctx.Err() == nil {
			e.log.Error("recover plan progress", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *Postgres) recoverPlanWork(ctx context.Context, cursor *planRecoveryCursor) error {
	rows, err := p.DB.QueryContext(ctx, `WITH cursor_key AS (
 SELECT COALESCE(NULLIF($1,'')::uuid,'00000000-0000-0000-0000-000000000000') AS id,
 CASE WHEN $1='' THEN -1 ELSE $2::integer END AS kind
 ) SELECT id,kind FROM (
 (SELECT p.id,0 AS kind FROM plans p CROSS JOIN cursor_key k
  WHERE p.status='running' AND p.id>=k.id AND (p.id,0)>(k.id,k.kind) ORDER BY p.id LIMIT $3)
 UNION ALL
 (SELECT q.source_run_id,1 AS kind FROM module_validation_requests q CROSS JOIN cursor_key k
  WHERE NOT q.resolved AND q.source_run_id>=k.id AND (q.source_run_id,1)>(k.id,k.kind) ORDER BY q.source_run_id LIMIT $3)
 ) AS pending ORDER BY id,kind LIMIT $3`, cursor.id, cursor.kind, planRecoveryBatch)
	if err != nil {
		return err
	}
	defer rows.Close()
	var runIDs, planIDs []string
	var last planRecoveryCursor
	for rows.Next() {
		if err := rows.Scan(&last.id, &last.kind); err != nil {
			return err
		}
		if last.kind == 0 {
			planIDs = append(planIDs, last.id)
		} else {
			runIDs = append(runIDs, last.id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if len(runIDs)+len(planIDs) < planRecoveryBatch {
		last = planRecoveryCursor{}
	}
	*cursor = last
	return p.progressPlanWork(ctx, runIDs, planIDs)
}
