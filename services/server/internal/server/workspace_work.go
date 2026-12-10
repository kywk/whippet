package server

import (
	"context"
	"database/sql"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

type workspaceBrowserLifecycle interface {
	CloseForWorkspace(context.Context, core.Execer, string) error
	CloseForAuthorRuns(context.Context, core.Execer, []string) error
}

type workspacePlanWork interface {
	StopWorkspaceFollowups(context.Context, *sql.Tx, string) error
}

type workspaceWorkStore struct {
	browser workspaceBrowserLifecycle
	plans   workspacePlanWork
}

const workspaceBusyRun = `status IN ('dispatched','running','collecting','cancelling')`

func (s workspaceWorkStore) CancelWorkspaceWork(ctx context.Context, tx *sql.Tx, id string, cancelActive bool) error {
	if cancelActive {
		// External tools, heartbeats and submissions lock the claim before the Run.
		if _, err := tx.ExecContext(ctx, `UPDATE external_author_claims c SET state='cancelled' FROM runs r
 WHERE c.workspace_id=$1 AND c.state='active' AND r.id=c.run_id`, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET
 status=CASE WHEN status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') THEN now() ELSE finished_at END,
 error='workspace_archiving'
 WHERE workspace_id=$1 AND (status='queued' OR ($2 AND `+workspaceBusyRun+`))`, id, cancelActive); err != nil {
		return err
	}
	if cancelActive {
		return s.browser.CloseForWorkspace(ctx, tx, id)
	}
	return nil
}

func (s workspaceWorkStore) StopWorkspaceFollowups(ctx context.Context, tx *sql.Tx, id string) error {
	return s.plans.StopWorkspaceFollowups(ctx, tx, id)
}

func (workspaceWorkStore) CancelRoleRuns(ctx context.Context, tx *sql.Tx, workspace, role string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' THEN now() ELSE finished_at END,error='credential_unavailable'
 WHERE workspace_id=$1 AND $2::uuid=ANY(resolved_role_ids) AND status IN ('queued','dispatched','running','collecting')`, workspace, role)
	return err
}

func (workspaceWorkStore) CancelScopedRuns(ctx context.Context, tx *sql.Tx, workspace, except string, proposalID *string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' THEN now() ELSE finished_at END,error='scope_confirmation_required'
 WHERE workspace_id=$1 AND id::text<>$2 AND status IN ('queued','dispatched','running','collecting') AND
 ($3::uuid IS NULL OR scope_proposal_id=$3) AND
 ((kind IN ('run','validation') AND (script_origin<>'manual' OR jsonb_typeof(workspace_context->'config')='object')) OR (kind='author' AND
 author_payload->'allowedTools' ?| ARRAY['browser_navigate','browser_snapshot','browser_click','browser_fill','browser_login','browser_login_account','update_module_candidate','commit_module_candidate','edit_module_candidate']))`, workspace, except, proposalID)
	return err
}

func (s workspaceWorkStore) CancelAccountConsumers(ctx context.Context, tx *sql.Tx, workspace, account, target string, includeVerification bool) error {
	var affected pq.StringArray
	err := tx.QueryRowContext(ctx, `SELECT ARRAY(SELECT r.id::text FROM runs r
 WHERE r.workspace_id=$1 AND r.status IN ('queued','dispatched','running','collecting')
 AND ( (r.kind<>$4 AND EXISTS (SELECT FROM jsonb_array_elements(r.resolved_account_bindings) b
        WHERE b->>'attemptId'=r.attempt_id::text AND b->>'accountId'=$2 AND ($3='' OR b->>'targetOrigin'=$3)))
       OR ($5 AND r.kind=$4 AND r.login_verification->'binding'->>'accountId'=$2 AND ($3='' OR r.login_verification->'binding'->>'targetOrigin'=$3))))`,
		workspace, account, target, workspaceLoginVerificationKind, includeVerification).Scan(&affected)
	if err != nil || len(affected) == 0 {
		return err
	}
	// External calls reserve the claim before locking its Run.
	if _, err := tx.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=ANY($1::uuid[]) AND state='active'`, affected); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' OR EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=runs.id AND route.capability='whippet.author.external') THEN now() ELSE finished_at END,error='credential_unavailable'
 WHERE id=ANY($1::uuid[]) AND status IN ('queued','dispatched','running','collecting')`, affected); err != nil {
		return err
	}
	return s.browser.CloseForAuthorRuns(ctx, tx, affected)
}

func (workspaceWorkStore) CancelProposalLoginRuns(ctx context.Context, tx *sql.Tx, workspace, proposalID, account string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='queued' THEN 'cancelled' ELSE 'cancelling' END,
 finished_at=CASE WHEN status='queued' THEN now() ELSE finished_at END
 WHERE workspace_id=$1 AND scope_proposal_id=$2 AND kind=$3 AND status IN ('queued','dispatched','running','collecting')
 AND ($4='' OR login_verification->'binding'->>'accountId'=$4)`, workspace, proposalID, workspaceLoginVerificationKind, account)
	return err
}
