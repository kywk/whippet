package browser

import (
	"context"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

const browserLeaseColumns = `session_id,lease_id,state,reclaimed,token_id,workspace_id,manager_id,manager_epoch,registry_version,registry_sha256,workspace_context,authorization_revision,deadline_at,author_run_id`

func scanBrowserLease(row core.Scanner) (BrowserLease, error) {
	var lease BrowserLease
	err := row.Scan(&lease.SessionID, &lease.LeaseID, &lease.State, &lease.Reclaimed, &lease.TokenID,
		&lease.WorkspaceID, &lease.ManagerID, &lease.ManagerEpoch, &lease.RegistryVersion,
		&lease.RegistrySHA256, &lease.WorkspaceContext, &lease.AuthorizationRevision, &lease.DeadlineAt, &lease.AuthorRunID)
	if err != nil {
		return BrowserLease{}, core.DBError(err)
	}
	return lease, nil
}

func browserLeaseByRequest(ctx context.Context, q core.QueryDB, tokenID, requestID string) (BrowserLease, error) {
	return scanBrowserLease(q.QueryRowContext(ctx, `SELECT `+browserLeaseColumns+` FROM agent_browser_leases WHERE token_id=$1 AND request_id=$2 AND author_run_id IS NULL`, tokenID, requestID))
}

func browserLeaseOwned(ctx context.Context, q core.QueryDB, token core.AgentToken, sessionID, leaseID string, lock bool) (BrowserLease, error) {
	stmt := `SELECT ` + browserLeaseColumns + ` FROM agent_browser_leases
		WHERE session_id=$1 AND lease_id=$2 AND token_id=$3 AND workspace_id=$4`
	if lock {
		stmt += " FOR UPDATE"
	}
	return scanBrowserLease(q.QueryRowContext(ctx, stmt, sessionID, leaseID, token.ID, token.WorkspaceID))
}

func browserLeaseBySession(ctx context.Context, q core.QueryDB, sessionID string) (BrowserLease, error) {
	return scanBrowserLease(q.QueryRowContext(ctx, `SELECT `+browserLeaseColumns+` FROM agent_browser_leases WHERE session_id=$1`, sessionID))
}

func browserLeaseForClaim(ctx context.Context, q core.QueryDB, sessionID, runID string, token core.AgentToken) (BrowserLease, error) {
	return scanBrowserLease(q.QueryRowContext(ctx, `SELECT `+browserLeaseColumns+` FROM agent_browser_leases WHERE session_id=$1 AND author_run_id=$2 AND token_id=$3 AND workspace_id=$4`, sessionID, runID, token.ID, token.WorkspaceID))
}

func insertBrowserLease(ctx context.Context, q core.Execer, requestID string, lease BrowserLease) error {
	_, err := q.ExecContext(ctx, `INSERT INTO agent_browser_leases(session_id,lease_id,request_id,token_id,workspace_id,manager_id,manager_epoch,
		registry_version,registry_sha256,workspace_context,authorization_revision,state,deadline_at,author_run_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'opening',$12,$13)`, lease.SessionID, lease.LeaseID, requestID,
		lease.TokenID, lease.WorkspaceID, lease.ManagerID, lease.ManagerEpoch, lease.RegistryVersion,
		lease.RegistrySHA256, lease.WorkspaceContext, lease.AuthorizationRevision, lease.DeadlineAt, lease.AuthorRunID)
	return core.DBError(err)
}

func readExternalBrowserScope(ctx context.Context, q core.QueryDB, workspace, tokenID, runID string, sessionID *string) ([]byte, *string, error) {
	var raw []byte
	var proposalID *string
	err := q.QueryRowContext(ctx, `SELECT r.workspace_context,r.scope_proposal_id
 FROM external_author_claims c JOIN runs r ON r.id=c.run_id AND r.attempt_id=c.attempt_id AND r.workspace_id=c.workspace_id
 WHERE c.run_id=$1 AND c.token_id=$2 AND c.workspace_id=$3 AND ($4::uuid IS NULL OR c.browser_session_id=$4)
 AND c.state='active' AND c.expires_at>now() AND c.deadline_at>now()
 AND r.author_intent_checked AND r.status='running' AND (EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external') OR EXISTS(SELECT FROM agent_dispatches ad WHERE ad.run_id=r.id AND ad.source_kind='external'))`, runID, tokenID, workspace, sessionID).Scan(&raw, &proposalID)
	return raw, proposalID, err
}

func closeLockedBrowserLease(ctx context.Context, q core.Execer, sessionID string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE session_id=$1`, sessionID)
	return err
}

func markBrowserLeaseReclaimPending(ctx context.Context, q core.Execer, managerID string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='reclaim_pending' WHERE manager_id=$1 AND NOT reclaimed`, managerID)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE agent_browser_calls SET state='unknown' WHERE state='sent' AND session_id IN
		(SELECT session_id FROM agent_browser_leases WHERE manager_id=$1 AND NOT reclaimed)`, managerID)
	return err
}

func expireBrowserLeases(ctx context.Context, q core.Execer) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
		WHERE NOT reclaimed AND state IN ('opening','ready') AND deadline_at<=now()`)
	return err
}

func browserLeasesToClose(ctx context.Context, q core.QueryDB, managerID string) ([]BrowserLease, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+browserLeaseColumns+` FROM agent_browser_leases
		WHERE manager_id=$1 AND NOT reclaimed AND state IN ('closing','reclaim_pending')
		AND (close_sent_at IS NULL OR close_sent_at < now()-interval '5 seconds') ORDER BY created_at`, managerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var leases []BrowserLease
	for rows.Next() {
		lease, err := scanBrowserLease(rows)
		if err != nil {
			return nil, err
		}
		leases = append(leases, lease)
	}
	return leases, rows.Err()
}

func markBrowserCloseSent(ctx context.Context, q core.Execer, sessionID string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET close_sent_at=now() WHERE session_id=$1 AND NOT reclaimed`, sessionID)
	return err
}

func markBrowserReady(ctx context.Context, q core.Execer, managerID, epoch, sessionID, leaseID string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='ready' WHERE session_id=$1 AND lease_id=$2
		AND manager_id=$3 AND manager_epoch=$4 AND state='opening' AND NOT reclaimed AND deadline_at>now()
		AND NOT EXISTS(SELECT FROM gateway_browser_reservations WHERE session_id=$1 AND (lease_id IS NULL OR expires_at<=now() OR settled_at IS NOT NULL))`, sessionID, leaseID, managerID, epoch)
	return err
}

func rejectBrowserOpen(ctx context.Context, q core.Execer, managerID, epoch, sessionID, leaseID string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closed',reclaimed=true WHERE session_id=$1 AND lease_id=$2
		AND manager_id=$3 AND manager_epoch=$4 AND state='opening'`, sessionID, leaseID, managerID, epoch)
	return err
}

func markBrowserClosed(ctx context.Context, q core.Execer, managerID, sessionID, leaseID string, reclaimed bool) error {
	if reclaimed {
		_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closed',reclaimed=true WHERE session_id=$1 AND lease_id=$2
			AND manager_id=$3 AND NOT reclaimed`, sessionID, leaseID, managerID)
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='reclaim_pending' WHERE session_id=$1 AND lease_id=$2
		AND manager_id=$3 AND NOT reclaimed`, sessionID, leaseID, managerID)
	return err
}

func completeBrowserCall(ctx context.Context, q core.Execer, sessionID, callID, fixedError string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_calls SET state='replied',reply_error=$3
		WHERE session_id=$1 AND call_id=$2 AND state='sent'`, sessionID, callID, fixedError)
	return err
}

func markBrowserCallUnknown(ctx context.Context, q core.Execer, sessionID, callID string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_calls SET state='unknown' WHERE session_id=$1 AND call_id=$2 AND state='sent'`, sessionID, callID)
	return err
}

func recoverBrowserLeases(ctx context.Context, q core.Execer) error {
	if _, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='reclaim_pending' WHERE NOT reclaimed`); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `UPDATE agent_browser_calls SET state='unknown' WHERE state='sent'`); err != nil {
		return err
	}
	return nil
}

func browserCallRequestHash(ctx context.Context, q core.QueryDB, session, call string) ([]byte, error) {
	var prior []byte
	err := q.QueryRowContext(ctx, `SELECT request_hash FROM agent_browser_calls WHERE session_id=$1 AND call_id=$2`, session, call).Scan(&prior)
	return prior, err
}

func browserCallPending(ctx context.Context, q core.QueryDB, session string) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_browser_calls WHERE session_id=$1 AND state='sent')`, session).Scan(&pending)
	return pending, err
}

func insertBrowserCall(ctx context.Context, q core.Execer, session, call string, hash []byte) error {
	if _, err := q.ExecContext(ctx, `INSERT INTO agent_browser_calls(session_id,call_id,request_hash,state) VALUES($1,$2,$3,'sent')`, session, call, hash); err != nil {
		return core.DBError(err)
	}
	if _, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET last_activity_at=now() WHERE session_id=$1`, session); err != nil {
		return err
	}
	return nil
}

func (LifecycleStore) RevokeTokenBrowserLeases(ctx context.Context, q core.Execer, id, workspace string) error {
	if _, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
 WHERE token_id=$1 AND workspace_id=$2 AND NOT reclaimed`, id, workspace); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `UPDATE agent_browser_calls SET state='unknown' WHERE state='sent' AND session_id IN
 (SELECT session_id FROM agent_browser_leases WHERE token_id=$1 AND workspace_id=$2 AND NOT reclaimed)`, id, workspace); err != nil {
		return err
	}
	return nil
}

// LifecycleStore applies browser state changes within a caller's transaction
// or on its connection pool.
type LifecycleStore struct{}

func (LifecycleStore) ReclaimUnopened(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closed',reclaimed=true
	WHERE session_id=$1 AND state='opening'`, session)
	return err
}

func (LifecycleStore) StopOpeningOrReady(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
	WHERE session_id=$1 AND NOT reclaimed AND state IN ('ready','opening')`, session)
	return err
}

func (LifecycleStore) CloseUnreclaimed(ctx context.Context, q core.Execer, session string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE session_id=$1 AND NOT reclaimed`, session)
	return err
}

func (LifecycleStore) CloseForAuthorRun(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
	WHERE author_run_id=$1 AND NOT reclaimed AND state IN ('opening','ready')`, run)
	return err
}

func (LifecycleStore) CloseForAuthorRuns(ctx context.Context, q core.Execer, runs []string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE author_run_id=ANY($1::uuid[])
	AND NOT reclaimed AND state IN ('opening','ready')`, pq.StringArray(runs))
	return err
}

func (LifecycleStore) CloseForWorkspace(ctx context.Context, q core.Execer, workspace string) error {
	_, err := q.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing'
	WHERE workspace_id=$1 AND NOT reclaimed AND state IN ('opening','ready')`, workspace)
	return err
}

func (LifecycleStore) IsReclaimed(ctx context.Context, q core.QueryDB, session string) (bool, error) {
	var reclaimed bool
	err := q.QueryRowContext(ctx, `SELECT reclaimed FROM agent_browser_leases WHERE session_id=$1`, session).Scan(&reclaimed)
	return reclaimed, err
}
