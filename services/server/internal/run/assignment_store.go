package run

import (
	"context"
	"database/sql"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
)

type AssignmentScope struct {
	State                     node.AssignmentState
	Kind, WorkspaceID, Origin string
	ProposalID                *string
	WorkspaceContext, Tools   []byte
}

func (p store) AssignmentScopes(ctx context.Context, managerID string) ([]AssignmentScope, error) {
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

// managedDirectSQL is true for a Run routed to a direct source and executed
// by a Manager. Only that route may be claimed by a Manager for authoring.
const managedDirectSQL = `EXISTS(SELECT FROM agent_dispatches md WHERE md.run_id=r.id AND md.source_kind='direct' AND md.execution='managed')`

const assignmentPayloadSelect = `SELECT r.id,r.status,r.attempt_id,r.script_snapshot,r.timeout_ms,r.acknowledged_at IS NOT NULL,r.kind,COALESCE(r.author_payload::text,''),r.workspace_settings,r.workspace_id,r.test_id,r.workspace_context,r.script_origin,r.authorization_revision,r.scope_proposal_id,r.files_snapshot,r.bundle_hash,r.bundle_metadata,w.archive_status,g.run_id IS NOT NULL,COALESCE(g.author_snapshot,(SELECT ad.remote->'authorSnapshot' FROM agent_dispatches ad WHERE ad.run_id=r.id)),
 r.version_id,r.draft_revision,r.custom_report,
 ` + managedDirectSQL + `
        FROM runs r JOIN workspaces w ON w.id=r.workspace_id
        LEFT JOIN gateway_author_dispatches g ON g.run_id=r.id AND g.workspace_id=r.workspace_id
        WHERE r.manager_id=$1 AND NOT r.slot_released`

func (p store) DispatchRow(ctx context.Context, managerID string, state node.AssignmentState) core.Scanner {
	return p.db.QueryRowContext(ctx, assignmentPayloadSelect+`
 AND r.id=$2 AND r.attempt_id=$3 AND r.status=$4 AND r.acknowledged_at IS NULL`, managerID, state.RunID, state.AttemptID, state.Status)
}

func (p store) AssignmentRows(ctx context.Context, managerID string) (*sql.Rows, error) {
	return p.db.QueryContext(ctx, assignmentPayloadSelect+` ORDER BY r.queue_seq`, managerID)
}

func (s *store) QueuedLocalRun(ctx context.Context, tx *sql.Tx, workspaces pq.StringArray, workspaceLogin, customReport, managedAuthor bool) core.Scanner {
	return tx.QueryRowContext(ctx, `SELECT r.id,r.script_snapshot,r.timeout_ms,r.kind,COALESCE(r.author_payload::text,''),r.workspace_settings,r.workspace_id,r.test_id,r.workspace_context,r.script_origin,r.authorization_revision,r.scope_proposal_id,r.files_snapshot,r.bundle_hash,r.bundle_metadata,r.version_id,r.draft_revision,r.custom_report,
 `+managedDirectSQL+`,(SELECT ad.remote->'authorSnapshot' FROM agent_dispatches ad WHERE ad.run_id=r.id)
        FROM runs r
        WHERE r.status='queued' AND r.workspace_id=ANY($1::uuid[])
        AND (r.kind IN ('run','workspace_login_verification','validation') OR (r.kind='author' AND $4 AND `+managedDirectSQL+`))
        AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id)
        AND NOT EXISTS(SELECT FROM agent_dispatches dd WHERE dd.run_id=r.id AND dd.execution='delegated')
        AND (r.kind<>'workspace_login_verification' OR $2)
		AND (r.custom_report IS NULL OR $3)
        ORDER BY r.queue_seq FOR UPDATE OF r SKIP LOCKED LIMIT 1`, workspaces, workspaceLogin, customReport, managedAuthor)
}

func (s *store) BindLocalAttempt(ctx context.Context, tx *sql.Tx, run, manager, attempt string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='dispatched',manager_id=$2,attempt_id=$3,slot_released=false,
 login_attempt_deadline=CASE WHEN kind='workspace_login_verification' THEN now()+timeout_ms * interval '1 millisecond' END WHERE id=$1`, run, manager, attempt)
	return err
}

func (p store) CancelUnsafeAttempt(ctx context.Context, runID, attemptID string) error {
	_, err := p.db.ExecContext(ctx, `UPDATE runs SET status='cancelling',error='scope_confirmation_required'
 WHERE id=$1 AND attempt_id=$2 AND status IN ('dispatched','running','collecting')`, runID, attemptID)
	return err
}

func FailUnsafeQueuedRun(ctx context.Context, tx *sql.Tx, runID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='failed',error='scope_confirmation_required',finished_at=now() WHERE id=$1`, runID)
	return err
}
