package run

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

// PlanStore provides transaction-scoped operations used by Plan orchestration.
type PlanStore struct{}

func (PlanStore) PlanSlotReleased(ctx context.Context, q core.QueryDB, run string) (released bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT slot_released FROM runs WHERE id=$1`, run).Scan(&released)
	return
}

func (PlanStore) HasPlanContinuationWork(ctx context.Context, q core.QueryDB, module, session, plan string) (active bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE (editing_session_id IN ($1,$2) OR author_payload->'platform'->>'planId'=$3) AND (status NOT IN ('succeeded','failed','cancelled','timed_out','interrupted') OR NOT slot_released))`, module, session, plan).Scan(&active)
	return
}

func (PlanStore) ReadPlanComposeFailure(ctx context.Context, q core.QueryDB, run, test, session, workspace string, revision int) (id, status, detail string, err error) {
	err = q.QueryRowContext(ctx, `SELECT id,status,COALESCE(error,'') FROM runs WHERE id=$1 AND test_id=$2 AND editing_session_id=$3 AND workspace_id=$4 AND draft_revision=$5 AND kind='validation' AND status IN ('failed','timed_out') AND slot_released AND NOT cancel_requested`, run, test, session, workspace, revision).Scan(&id, &status, &detail)
	return
}

func (PlanStore) CancelPlanRun(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET cancellation_reason='user_cancelled',status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END,finished_at=CASE WHEN status='queued' THEN now() ELSE finished_at END WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, run)
	return err
}

type PlanAuthorProgress struct {
	Status   string
	Released bool
	Partial  []byte
	Error    string
}

func (PlanStore) ReadPlanAuthorProgress(ctx context.Context, q core.QueryDB, run string) (progress PlanAuthorProgress, err error) {
	err = q.QueryRowContext(ctx, `SELECT status,slot_released,author_partial,COALESCE(error,'') FROM runs WHERE id=$1`, run).Scan(&progress.Status, &progress.Released, &progress.Partial, &progress.Error)
	return
}

func (PlanStore) ReadPlanValidationProgress(ctx context.Context, q core.QueryDB, run string) (status string, released bool, session string, err error) {
	err = q.QueryRowContext(ctx, `SELECT status,slot_released,editing_session_id FROM runs WHERE id=$1`, run).Scan(&status, &released, &session)
	return
}

func (PlanStore) HasPlanComposeFailure(ctx context.Context, q core.QueryDB, run, test, session, workspace string, revision int) (failed bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE id=$1 AND kind='validation' AND test_id=$2 AND editing_session_id=$3 AND workspace_id=$4 AND draft_revision=$5 AND status IN ('failed','timed_out') AND NOT cancel_requested)`, run, test, session, workspace, revision).Scan(&failed)
	return
}

type PlanRetrySource struct {
	Test, Session, Status string
	Released              bool
	Input                 []byte
	DraftRevision         int
	Workspace, Kind       string
	Cancelled             bool
}

func (PlanStore) ReadPlanRetrySource(ctx context.Context, q core.QueryDB, run string) (source PlanRetrySource, err error) {
	err = q.QueryRowContext(ctx, `SELECT r.test_id,r.editing_session_id,r.status,r.slot_released,r.author_payload,r.draft_revision,r.workspace_id,t.kind,r.cancel_requested FROM runs r JOIN tests t ON t.id=r.test_id WHERE r.id=$1`, run).Scan(&source.Test, &source.Session, &source.Status, &source.Released, &source.Input, &source.DraftRevision, &source.Workspace, &source.Kind, &source.Cancelled)
	return
}

func (PlanStore) HasPlanRetryWork(ctx context.Context, q core.QueryDB, module, session string) (pending bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE editing_session_id IN ($1,$2) AND (status NOT IN ('succeeded','failed','timed_out','cancelled','interrupted') OR NOT slot_released))`, module, session).Scan(&pending)
	return
}

func (PlanStore) HasPlanWork(ctx context.Context, q core.QueryDB, session, plan string) (active bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs r WHERE (r.editing_session_id=$1 OR r.author_payload->'platform'->>'planId'=$2) AND (r.status NOT IN ('succeeded','failed','cancelled','timed_out','interrupted') OR NOT r.slot_released))`, session, plan).Scan(&active)
	return
}

func (PlanStore) HasPlanSummaryWork(ctx context.Context, q core.QueryDB, session string) (active bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE editing_session_id=$1 AND kind='author' AND (status NOT IN ('succeeded','failed','cancelled','timed_out','interrupted') OR NOT slot_released))`, session).Scan(&active)
	return
}
func (PlanStore) RecordArchiveProgress(ctx context.Context, tx *sql.Tx, runID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO run_events(run_id,event_id,attempt_id,kind,message)
 SELECT id,$2,attempt_id,'log','workspace_archiving' FROM runs WHERE id=$1 AND attempt_id IS NOT NULL ON CONFLICT DO NOTHING`, runID, core.ArchiveProgressEventID)
	return err
}

func (PlanStore) RecordPlanArchiveProgress(ctx context.Context, tx *sql.Tx, stages string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO run_events(run_id,event_id,attempt_id,kind,message)
 SELECT r.id,$2,r.attempt_id,'log','workspace_archiving' FROM jsonb_array_elements($1::jsonb) s
 JOIN runs r ON r.id IN ((s->>'authorRunId')::uuid,(s->>'validationRunId')::uuid)
 WHERE r.status='succeeded' AND r.attempt_id IS NOT NULL ORDER BY r.queue_seq DESC LIMIT 1 ON CONFLICT DO NOTHING`, stages, core.ArchiveProgressEventID)
	return err
}
