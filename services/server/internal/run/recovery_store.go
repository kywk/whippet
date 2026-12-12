package run

import (
	"context"
	"database/sql"
	"github.com/whippet/whippet/services/server/internal/core"
	"time"
)

type RecoveryState struct {
	Status, Reason, Worker, Task, Attempt, Bundle, Session, Kind string
	Released, Pending                                            bool
	Progress                                                     time.Time
}

func (PlanStore) RecoveryState(ctx context.Context, q core.QueryDB, id string) (s RecoveryState, err error) {
	err = q.QueryRowContext(ctx, `SELECT r.status,CASE WHEN r.kind='validation' AND g.worker_result='succeeded' AND
 (SELECT count(*) FROM artifacts WHERE run_id=r.id AND attempt_id=r.attempt_id AND name IN ('report.html','results.json'))<>2
 THEN 'missing_report' ELSE coalesce(r.cancellation_reason,CASE WHEN r.status<>'cancelled' THEN g.last_reason_code END,
 CASE WHEN r.error IN ('intent_rejected','rate_limited','invalid_output','budget_exhausted','site_unreachable','assertion_failed','snapshot_mismatch') THEN r.error END,'') END,coalesce(g.worker_result,''),
 coalesce(g.task_id,''),coalesce(r.attempt_id::text,''),coalesce(r.bundle_hash,''),r.editing_session_id,r.kind,r.slot_released,
 g.run_id IS NOT NULL AND g.settled_at IS NULL AND (g.worker_result IS NOT NULL OR g.remote_cancelling OR g.retry_after IS NOT NULL OR (g.submit_started AND g.task_id IS NULL)),
 greatest(r.created_at,r.started_at,r.finished_at,g.settled_at,(SELECT max(created_at) FROM run_events WHERE run_id=r.id))
 FROM runs r LEFT JOIN gateway_author_dispatches g ON g.run_id=r.id WHERE r.id=$1`, id).Scan(&s.Status, &s.Reason, &s.Worker, &s.Task, &s.Attempt, &s.Bundle, &s.Session, &s.Kind, &s.Released, &s.Pending, &s.Progress)
	return
}

// Compare persisted snapshots after admission, including resolved execution
// bindings and Corgi target. A mismatch rolls back the entire enqueue.
func (PlanStore) SameValidation(ctx context.Context, tx *sql.Tx, old, newID string) error {
	var match bool
	err := tx.QueryRowContext(ctx, `SELECT
 (a.workspace_id,a.test_id,a.editing_session_id,a.draft_revision,a.script_snapshot,a.script_hash,a.script_origin,
 a.timeout_ms,a.workspace_settings,a.workspace_context,a.authorization_revision,a.scope_proposal_id,a.files_snapshot,
 a.bundle_hash,a.bundle_metadata,a.custom_report,g.corgi_workspace_id,g.corgi_project_id,g.target_type,g.target_id,g.capability)
 IS NOT DISTINCT FROM
 (b.workspace_id,b.test_id,b.editing_session_id,b.draft_revision,b.script_snapshot,b.script_hash,b.script_origin,
 b.timeout_ms,b.workspace_settings,b.workspace_context,b.authorization_revision,b.scope_proposal_id,b.files_snapshot,
 b.bundle_hash,b.bundle_metadata,b.custom_report,h.corgi_workspace_id,h.corgi_project_id,h.target_type,h.target_id,h.capability)
 FROM runs a JOIN gateway_author_dispatches g ON g.run_id=a.id
 CROSS JOIN runs b JOIN gateway_author_dispatches h ON h.run_id=b.id
 WHERE a.id=$1 AND b.id=$2 AND a.cancellation_reason='lease_expired' AND a.status='cancelled'
 AND g.settled_at IS NOT NULL AND g.worker_result='succeeded' AND a.slot_released AND a.kind='validation' AND b.kind='validation'
 FOR UPDATE OF a,g`, old, newID).Scan(&match)
	if err != nil || !match {
		return core.ErrConflict
	}
	return nil
}

func (PlanStore) PendingEditingRuns(ctx context.Context, q core.QueryDB, id string) ([]string, bool, error) {
	return (store{}).PendingEditingRuns(ctx, q, id)
}
