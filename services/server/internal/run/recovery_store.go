package run

import (
	"context"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type RecoveryState struct {
	Status, Reason, Worker, Task, Attempt, Bundle, Session, Kind string
	Released, Pending                                            bool
	Progress                                                     time.Time
}

// RecoveryState reports how far a Run got. A formal validation that succeeded
// without both of its report artifacts reads as missing_report.
func (PlanStore) RecoveryState(ctx context.Context, q core.QueryDB, id string) (s RecoveryState, err error) {
	err = q.QueryRowContext(ctx, `SELECT r.status,CASE WHEN r.kind='validation' AND r.status='succeeded' AND
 (SELECT count(*) FROM artifacts WHERE run_id=r.id AND attempt_id=r.attempt_id AND name IN ('report.html','results.json'))<>2
 THEN 'missing_report' ELSE coalesce(r.cancellation_reason,
 CASE WHEN r.error IN ('intent_rejected','rate_limited','invalid_output','budget_exhausted','site_unreachable','assertion_failed','snapshot_mismatch') THEN r.error END,'') END,
 CASE WHEN r.status='succeeded' THEN 'succeeded' ELSE '' END,
 '',coalesce(r.attempt_id::text,''),coalesce(r.bundle_hash,''),r.editing_session_id,r.kind,r.slot_released,
 false,
 greatest(r.created_at,r.started_at,r.finished_at,(SELECT max(created_at) FROM run_events WHERE run_id=r.id))
 FROM runs r WHERE r.id=$1`, id).Scan(&s.Status, &s.Reason, &s.Worker, &s.Task, &s.Attempt, &s.Bundle, &s.Session, &s.Kind, &s.Released, &s.Pending, &s.Progress)
	return
}

func (PlanStore) PendingEditingRuns(ctx context.Context, q core.QueryDB, id string) ([]string, bool, error) {
	return (store{}).PendingEditingRuns(ctx, q, id)
}
