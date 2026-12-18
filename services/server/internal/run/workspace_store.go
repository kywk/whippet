package run

import (
	"context"
	"database/sql"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type WorkspaceRunStore struct{}

const workspaceBusyRun = `status IN ('dispatched','running','collecting','cancelling')`

func (WorkspaceRunStore) CancelWorkspaceRuns(ctx context.Context, tx *sql.Tx, id string, cancelActive bool) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET
 status=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN now() ELSE finished_at END,
 error='workspace_archiving'
 WHERE workspace_id=$1 AND (status='queued' OR ($2 AND `+workspaceBusyRun+`))`, id, cancelActive)
	return err
}

func (WorkspaceRunStore) CancelRoleRuns(ctx context.Context, tx *sql.Tx, workspace, role string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN now() ELSE finished_at END,error='credential_unavailable'
 WHERE workspace_id=$1 AND $2::uuid=ANY(resolved_role_ids) AND status IN ('queued','dispatched','running','collecting')`, workspace, role)
	return err
}

func (WorkspaceRunStore) CancelScopedRuns(ctx context.Context, tx *sql.Tx, workspace, except string, proposalID *string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN now() ELSE finished_at END,error='scope_confirmation_required'
 WHERE workspace_id=$1 AND id::text<>$2 AND status IN ('queued','dispatched','running','collecting') AND
 ($3::uuid IS NULL OR scope_proposal_id=$3) AND
 ((kind IN ('run','validation') AND (script_origin<>'manual' OR jsonb_typeof(workspace_context->'config')='object')) OR (kind='author' AND
 author_payload->'allowedTools' ?| ARRAY['browser_navigate','browser_snapshot','browser_click','browser_fill','browser_login','browser_login_account','update_module_candidate','commit_module_candidate','edit_module_candidate']))`, workspace, except, proposalID)
	return err
}

func (WorkspaceRunStore) AccountConsumerIDs(ctx context.Context, tx *sql.Tx, id, account, target string, includeVerification bool) ([]string, error) {
	var affected pq.StringArray
	err := tx.QueryRowContext(ctx, `SELECT ARRAY(SELECT r.id::text FROM runs r
 WHERE r.workspace_id=$1 AND r.status IN ('queued','dispatched','running','collecting')
 AND ( (r.kind<>$4 AND EXISTS (SELECT FROM jsonb_array_elements(r.resolved_account_bindings) b
        WHERE b->>'attemptId'=r.attempt_id::text AND b->>'accountId'=$2 AND ($3='' OR b->>'targetOrigin'=$3)))
       OR ($5 AND r.kind=$4 AND r.login_verification->'binding'->>'accountId'=$2 AND ($3='' OR r.login_verification->'binding'->>'targetOrigin'=$3))))`, id, account, target, workspace.WorkspaceLoginVerificationKind, includeVerification).Scan(&affected)
	return affected, err
}

func (WorkspaceRunStore) CancelAccountRuns(ctx context.Context, tx *sql.Tx, ids []string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN now() ELSE finished_at END,error='credential_unavailable'
 WHERE id=ANY($1::uuid[]) AND status IN ('queued','dispatched','running','collecting')`, pq.StringArray(ids))
	return err
}

func (WorkspaceRunStore) CancelProposalLoginRuns(ctx context.Context, tx *sql.Tx, workspaceID, proposalID, account string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=runs.id AND ad.source_kind='external') THEN now() ELSE finished_at END
 WHERE workspace_id=$1 AND scope_proposal_id=$2 AND kind=$3 AND status IN ('queued','dispatched','running','collecting')
 AND ($4='' OR login_verification->'binding'->>'accountId'=$4)`, workspaceID, proposalID, workspace.WorkspaceLoginVerificationKind, account)
	return err
}
