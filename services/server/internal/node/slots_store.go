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

type AssignmentScope struct {
	State                     AssignmentState
	Kind, WorkspaceID, Origin string
	ProposalID                *string
	WorkspaceContext, Tools   []byte
}

func (p store) queuedWorkspaces(ctx context.Context, tx *sql.Tx) (pq.StringArray, error) {
	var workspaces pq.StringArray
	if err := tx.QueryRowContext(ctx, `SELECT ARRAY(
 SELECT w.id::text FROM workspaces w WHERE w.archive_status='active'
 AND EXISTS (SELECT FROM runs r WHERE r.workspace_id=w.id AND r.status='queued' AND (r.kind IN ('run','workspace_login_verification') OR (r.kind='validation' AND r.custom_report IS NOT NULL))
 AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id))
 ORDER BY w.id FOR SHARE OF w SKIP LOCKED
)`).Scan(&workspaces); err != nil {
		return nil, err
	}
	return workspaces, nil
}

func (p store) assignmentScopes(ctx context.Context, managerID string) ([]AssignmentScope, error) {
	// Read only the frozen scope and tool names needed to reauthorize in-flight work.
	rows, err := p.db.QueryContext(ctx, `SELECT r.id,r.attempt_id,r.status,r.acknowledged_at IS NOT NULL,
 r.kind,r.workspace_id,r.script_origin,r.scope_proposal_id,
 CASE WHEN r.status IN ('dispatched','running','collecting') THEN r.workspace_context END,
 CASE WHEN r.kind='author' AND r.status IN ('dispatched','running','collecting') THEN r.author_payload->'allowedTools' END
 FROM runs r WHERE r.manager_id=$1 AND NOT r.slot_released ORDER BY r.queue_seq`, managerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var checks []AssignmentScope
	for rows.Next() {
		var c AssignmentScope
		if err := rows.Scan(&c.State.RunID, &c.State.AttemptID, &c.State.Status, &c.State.Acked,
			&c.Kind, &c.WorkspaceID, &c.Origin, &c.ProposalID, &c.WorkspaceContext, &c.Tools); err != nil {
			return nil, err
		}
		checks = append(checks, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return checks, nil
}

const assignmentPayloadSelect = `SELECT r.id,r.status,r.attempt_id,r.script_snapshot,r.timeout_ms,r.acknowledged_at IS NOT NULL,r.kind,COALESCE(r.author_payload::text,''),r.workspace_settings,r.workspace_id,r.test_id,r.workspace_context,r.script_origin,r.authorization_revision,r.scope_proposal_id,r.files_snapshot,r.bundle_hash,r.bundle_metadata,w.archive_status,g.run_id IS NOT NULL,g.author_snapshot,
 r.version_id,r.draft_revision,r.custom_report
        FROM runs r JOIN workspaces w ON w.id=r.workspace_id
        LEFT JOIN gateway_author_dispatches g ON g.run_id=r.id AND g.workspace_id=r.workspace_id
        WHERE r.manager_id=$1 AND NOT r.slot_released`

func (p store) dispatchRow(ctx context.Context, managerID string, state AssignmentState) core.Scanner {
	return p.db.QueryRowContext(ctx, assignmentPayloadSelect+`
 AND r.id=$2 AND r.attempt_id=$3 AND r.status=$4 AND r.acknowledged_at IS NULL`, managerID, state.RunID, state.AttemptID, state.Status)
}

func (p store) assignmentRows(ctx context.Context, managerID string) (*sql.Rows, error) {
	return p.db.QueryContext(ctx, assignmentPayloadSelect+` ORDER BY r.queue_seq`, managerID)
}

func (s *Service) AssignmentScopes(ctx context.Context, managerID string) ([]AssignmentScope, error) {
	return s.store.assignmentScopes(ctx, managerID)
}

func (s *Service) DispatchRow(ctx context.Context, managerID string, state AssignmentState) core.Scanner {
	return s.store.dispatchRow(ctx, managerID, state)
}

func (s *Service) AssignmentRows(ctx context.Context, managerID string) (*sql.Rows, error) {
	return s.store.assignmentRows(ctx, managerID)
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

func (s *Service) QueuedLocalRun(ctx context.Context, tx *sql.Tx, workspaces pq.StringArray, workspaceLogin, customReport bool) core.Scanner {
	return tx.QueryRowContext(ctx, `SELECT r.id,r.script_snapshot,r.timeout_ms,r.kind,COALESCE(r.author_payload::text,''),r.workspace_settings,r.workspace_id,r.test_id,r.workspace_context,r.script_origin,r.authorization_revision,r.scope_proposal_id,r.files_snapshot,r.bundle_hash,r.bundle_metadata,r.version_id,r.draft_revision,r.custom_report
        FROM runs r
        WHERE r.status='queued' AND (r.kind IN ('run','workspace_login_verification') OR (r.kind='validation' AND r.custom_report IS NOT NULL)) AND r.workspace_id=ANY($1::uuid[])
        AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id)
        AND (r.kind<>'workspace_login_verification' OR $2)
		AND (r.custom_report IS NULL OR $3)
        ORDER BY r.queue_seq FOR UPDATE OF r SKIP LOCKED LIMIT 1`, workspaces, workspaceLogin, customReport)
}

func (s *Service) BindLocalAttempt(ctx context.Context, tx *sql.Tx, run, manager, attempt string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='dispatched',manager_id=$2,attempt_id=$3,slot_released=false,
 login_attempt_deadline=CASE WHEN kind='workspace_login_verification' THEN now()+timeout_ms * interval '1 millisecond' END WHERE id=$1`, run, manager, attempt)
	return err
}
