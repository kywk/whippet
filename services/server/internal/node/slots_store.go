package node

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

type AssignmentState struct {
	core.ActiveAttempt
	Status string
	Acked  bool
}

func (p store) queuedWorkspaces(ctx context.Context, tx *sql.Tx) (pq.StringArray, error) {
	var workspaces pq.StringArray
	if err := tx.QueryRowContext(ctx, `SELECT ARRAY(
 SELECT w.id::text FROM workspaces w WHERE w.archive_status='active'
 AND EXISTS (SELECT FROM runs r WHERE r.workspace_id=w.id AND r.status='queued' AND (r.kind IN ('run','workspace_login_verification','validation')
  OR (r.kind='author' AND EXISTS(SELECT FROM agent_dispatches d WHERE d.run_id=r.id AND d.source_kind='direct' AND d.execution='managed')))
 AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id))
 ORDER BY w.id FOR SHARE OF w SKIP LOCKED
)`).Scan(&workspaces); err != nil {
		return nil, err
	}
	return workspaces, nil
}

func (s *Service) ReleaseSlots(ctx context.Context, managerID string, active []core.ActiveAttempt) ([]string, error) {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE managers SET last_seen_at=now() WHERE id=$1`, managerID); err != nil {
		return nil, err
	}
	// Only terminal runs absent from the authoritative active list can free a slot.
	query := `WITH reclaimed AS (UPDATE runs SET slot_released=true WHERE manager_id=$1 AND NOT slot_released
        AND status IN ('succeeded','failed','cancelled','timed_out','interrupted')
		AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=runs.id AND g.settled_at IS NULL)`
	args := []any{managerID}
	for _, a := range active {
		args = append(args, a.RunID, a.AttemptID)
		query += fmt.Sprintf(" AND NOT (id=$%d AND attempt_id=$%d)", len(args)-1, len(args))
	}
	var runs pq.StringArray
	if err := tx.QueryRowContext(ctx, query+` RETURNING id) SELECT ARRAY(SELECT id::text FROM reclaimed)`, args...).Scan(&runs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return runs, nil
}
