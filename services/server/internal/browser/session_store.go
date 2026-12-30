package browser

import (
	"context"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// Only current, authorized leases can be discovered or watched. The caller
// also checks the current in-memory Manager connection and its epoch, and
// leaseConfigCurrent for the settings of an interactive lease.
const browserSessionAuthority = `l.reclaimed=false AND l.deadline_at>now()
 AND t.revoked_at IS NULL AND w.authorization_revision=l.authorization_revision
 AND ((l.author_run_id IS NULL AND w.lifecycle='active' AND w.scope_status='confirmed')
 OR (l.author_run_id IS NOT NULL AND w.scope_status<>'revoking' AND EXISTS(
 SELECT 1 FROM external_author_claims c JOIN runs r ON r.id=c.run_id AND r.attempt_id=c.attempt_id AND r.workspace_id=c.workspace_id
 WHERE c.run_id=l.author_run_id AND c.browser_session_id=l.session_id AND c.token_id=l.token_id AND c.workspace_id=l.workspace_id
 AND c.state='active' AND c.expires_at>now() AND c.deadline_at>now() AND r.author_intent_checked AND r.status='running' AND EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=r.id AND ad.source_kind='external')
 AND r.workspace_context=l.workspace_context)))`

// leaseConfigCurrent compares settings the way credential checks do: a lease
// snapshot leaves out test accounts and test scope, the workspace keeps them.
func leaseConfigCurrent(interactive bool, leaseContext, canonical []byte) bool {
	if !interactive {
		return true
	}
	snapshot, err := workspacedomain.DecodeContext(leaseContext)
	var config *workspacedomain.WorkspaceConfig
	if err != nil || snapshot == nil || json.Unmarshal(canonical, &config) != nil || config == nil {
		return false
	}
	return core.JSONText(workspacedomain.ScopeConfig(config)) == core.JSONText(snapshot.Config)
}

func browserSessions(ctx context.Context, q core.QueryDB, workspace, managerID, epoch string) ([]BrowserSessionItem, error) {
	var exists bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id=$1)`, workspace).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, core.ErrNotFound
	}
	rows, err := q.QueryContext(ctx, `SELECT l.session_id,l.lease_id,l.state,l.created_at,l.deadline_at,l.author_run_id IS NULL,l.workspace_context,COALESCE(w.canonical_config,'null')
 FROM agent_browser_leases l JOIN agent_tokens t ON t.id=l.token_id AND t.workspace_id=l.workspace_id
 JOIN workspaces w ON w.id=l.workspace_id
 WHERE l.workspace_id=$1 AND l.manager_id=$2 AND l.manager_epoch=$3
 AND l.state IN ('opening','ready') AND `+browserSessionAuthority+`
 ORDER BY l.created_at DESC,l.session_id DESC LIMIT 100`, workspace, managerID, epoch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []BrowserSessionItem{}
	for rows.Next() {
		var item BrowserSessionItem
		var interactive bool
		var leaseContext, canonical []byte
		if err := rows.Scan(&item.SessionID, &item.LeaseID, &item.State, &item.CreatedAt, &item.DeadlineAt, &interactive, &leaseContext, &canonical); err != nil {
			return nil, err
		}
		if !leaseConfigCurrent(interactive, leaseContext, canonical) {
			continue
		}
		item.CreatedAt, item.DeadlineAt = item.CreatedAt.UTC(), item.DeadlineAt.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

func browserSessionLiveTarget(ctx context.Context, q core.QueryDB, sessionID, leaseID string) (BrowserSessionTarget, error) {
	var target BrowserSessionTarget
	var interactive bool
	var leaseContext, canonical []byte
	err := q.QueryRowContext(ctx, `SELECT l.session_id,l.lease_id,l.workspace_id,l.manager_id,l.manager_epoch,l.author_run_id IS NULL,l.workspace_context,COALESCE(w.canonical_config,'null')
 FROM agent_browser_leases l JOIN agent_tokens t ON t.id=l.token_id AND t.workspace_id=l.workspace_id
 JOIN workspaces w ON w.id=l.workspace_id
 WHERE l.session_id=$1 AND l.lease_id=$2 AND l.state='ready' AND `+browserSessionAuthority, sessionID, leaseID).
		Scan(&target.SessionID, &target.LeaseID, &target.WorkspaceID, &target.ManagerID, &target.ManagerEpoch, &interactive, &leaseContext, &canonical)
	if err != nil {
		return target, core.DBError(err)
	}
	if !leaseConfigCurrent(interactive, leaseContext, canonical) {
		return BrowserSessionTarget{}, core.ErrNotFound
	}
	return target, nil
}

func browserLeaseOwner(ctx context.Context, q core.QueryDB, sessionID, leaseID string) (core.AgentToken, error) {
	var token core.AgentToken
	err := q.QueryRowContext(ctx, `SELECT token_id,workspace_id FROM agent_browser_leases WHERE session_id=$1 AND lease_id=$2`, sessionID, leaseID).
		Scan(&token.ID, &token.WorkspaceID)
	return token, core.DBError(err)
}

func lockBrowserCall(ctx context.Context, q core.QueryDB, sessionID, callID string) ([]byte, string, error) {
	var prior []byte
	var state string
	err := q.QueryRowContext(ctx, `SELECT request_hash,state FROM agent_browser_calls WHERE session_id=$1 AND call_id=$2 FOR UPDATE`,
		sessionID, callID).Scan(&prior, &state)
	return prior, state, core.DBError(err)
}

func lockBrowserAuthorAttempt(ctx context.Context, q core.QueryDB, runID, workspaceID string) (string, error) {
	var attemptID string
	err := q.QueryRowContext(ctx, `SELECT attempt_id FROM runs WHERE id=$1 AND workspace_id=$2 AND status='running' FOR UPDATE`,
		runID, workspaceID).Scan(&attemptID)
	return attemptID, core.DBError(err)
}
