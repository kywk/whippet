package corgi

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
)

func deleteExternalCandidate(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM gateway_external_candidates WHERE run_id=$1`, run)
	return err
}

func completeExternalRun(ctx context.Context, q core.Execer, run, status string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status=$2,finished_at=COALESCE(finished_at,now()),slot_released=true
		WHERE id=$1 AND status IN ('queued','running','cancelling','cancelled','timed_out')`, run, status)
	return err
}

func cancelExternalClaim(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=$1 AND state='active'`, run)
	return err
}

func lockExternalClaimState(ctx context.Context, q core.QueryDB, run string) (string, error) {
	var claimState string
	err := q.QueryRowContext(ctx, `SELECT state FROM external_author_claims WHERE run_id=$1 FOR UPDATE`, run).Scan(&claimState)
	return claimState, err
}

func readExternalCandidate(ctx context.Context, q core.QueryDB, run string) (string, []byte, error) {
	var submit string
	var output []byte
	err := q.QueryRowContext(ctx, `SELECT submit_id,output FROM gateway_external_candidates WHERE run_id=$1`, run).Scan(&submit, &output)
	return submit, output, err
}

func externalGatewayToolsDrained(ctx context.Context, q core.QueryDB, run string) (bool, error) {
	var ready bool
	err := q.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM external_author_tool_calls WHERE run_id=$1 AND state='sent')
		AND NOT EXISTS(SELECT FROM agent_browser_leases WHERE author_run_id=$1 AND NOT reclaimed)`, run).Scan(&ready)
	return ready, err
}

func markExternalResultStaged(ctx context.Context, q core.Execer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE gateway_author_dispatches SET worker_result='succeeded' WHERE run_id=$1`, run)
	return err
}

func insertExternalCandidate(ctx context.Context, q core.Execer, run, submit string, hash []byte, output string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO gateway_external_candidates(run_id,submit_id,output_hash,output) VALUES($1,$2,$3,$4)`, run, submit, hash, output)
	return err
}

func readExternalCandidateHash(ctx context.Context, q core.QueryDB, run string) (string, []byte, error) {
	var priorID string
	var priorHash []byte
	err := q.QueryRowContext(ctx, `SELECT submit_id,output_hash FROM gateway_external_candidates WHERE run_id=$1`, run).Scan(&priorID, &priorHash)
	return priorID, priorHash, err
}

func hasExternalReservation(ctx context.Context, q core.QueryDB, run, token string) (bool, error) {
	var pinned bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_external_requests WHERE run_id=$1 AND token_id=$2)`, run, token).Scan(&pinned)
	return pinned, err
}

func hasActiveExternalClaim(ctx context.Context, q core.QueryDB, token string) (bool, error) {
	var active bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM external_author_claims WHERE token_id=$1 AND state='active')`, token).Scan(&active)
	return active, err
}

func lockExternalRun(ctx context.Context, q core.QueryDB, run, workspace string) (string, []byte, error) {
	var status string
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT status,author_payload FROM runs WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, run, workspace).Scan(&status, &raw)
	return status, raw, err
}

func readExternalReservation(ctx context.Context, q core.QueryDB, run string) (string, string, error) {
	var tokenID, request string
	err := q.QueryRowContext(ctx, `SELECT token_id,request_id FROM gateway_external_requests WHERE run_id=$1`, run).Scan(&tokenID, &request)
	return tokenID, request, err
}

func deleteEmptyExternalReservation(ctx context.Context, q core.Execer, run, token, request string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM gateway_external_requests x USING gateway_author_dispatches g
				WHERE x.run_id=g.run_id AND x.run_id=$1 AND x.token_id=$2 AND x.request_id=$3 AND g.gateway_attempt_id IS NULL`, run, token, request)
	return err
}

func lockExternalReservation(ctx context.Context, q core.QueryDB, run, token, request string) (string, error) {
	var pinned string
	err := q.QueryRowContext(ctx, `SELECT run_id FROM gateway_external_requests
		WHERE run_id=$1 AND token_id=$2 AND request_id=$3 FOR UPDATE`, run, token, request).Scan(&pinned)
	return pinned, err
}

func readReservedDispatch(ctx context.Context, q core.QueryDB, run, token, request, workspace string) (Dispatch, error) {
	return scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+`
		JOIN gateway_external_requests x ON x.run_id=g.run_id
		WHERE g.run_id=$1 AND x.token_id=$2 AND x.request_id=$3 AND g.workspace_id=$4 AND g.settled_at IS NULL`, run, token, request, workspace))
}

func RecordExternalClaimReceipt(ctx context.Context, q core.Execer, run, token, request string) error {
	return affected(q.ExecContext(ctx, `UPDATE gateway_external_requests
		SET claim_receipt_request_id=COALESCE(claim_receipt_request_id,$3)
		WHERE run_id=$1 AND token_id=$2 AND (claim_receipt_request_id IS NULL OR $3 IN (request_id,claim_receipt_request_id))`, run, token, request))
}

func ExternalClaimPending(ctx context.Context, q core.QueryDB, token string) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_external_requests x
		JOIN runs r ON r.id=x.run_id JOIN gateway_author_dispatches g ON g.run_id=x.run_id
		WHERE x.token_id=$1 AND r.status='queued' AND g.settled_at IS NULL)`, token).Scan(&pending)
	return pending, err
}

func ReserveExternal(ctx context.Context, q core.Execer, run, token, request string) error {
	return affected(q.ExecContext(ctx, `INSERT INTO gateway_external_requests(run_id,token_id,request_id) VALUES($1,$2,$3)
		ON CONFLICT DO NOTHING`, run, token, request))
}

func HasUnreportedExternalClaim(ctx context.Context, q core.QueryDB, run, token string) (bool, error) {
	var unreported bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_external_requests x JOIN gateway_author_dispatches g USING(run_id)
			WHERE x.run_id=$1 AND x.token_id=$2 AND x.claim_receipt_request_id IS NULL AND g.actor_token_id IS NULL AND g.settled_at IS NULL)`, run, token).Scan(&unreported)
	return unreported, err
}

func FindExternalReservation(ctx context.Context, q core.QueryDB, token, request, workspace string) (string, string, error) {
	var runID, requestID string
	err := q.QueryRowContext(ctx, `SELECT x.run_id,x.request_id FROM gateway_external_requests x
		JOIN gateway_author_dispatches g USING(run_id) JOIN runs r ON r.id=x.run_id
		WHERE x.token_id=$1 AND g.workspace_id=$3 AND g.settled_at IS NULL
		 AND (x.request_id=$2 OR (r.status='queued' AND g.actor_token_id IS NULL))
		ORDER BY (x.request_id=$2) DESC,r.queue_seq LIMIT 1`, token, request, workspace).Scan(&runID, &requestID)
	return runID, requestID, err
}

func LockNextExternalRun(ctx context.Context, q core.QueryDB, workspace, token string) (string, error) {
	var runID string
	err := q.QueryRowContext(ctx, `SELECT r.id FROM runs r
 JOIN gateway_author_dispatches g ON g.run_id=r.id
 WHERE r.workspace_id=$1 AND r.kind='author' AND EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external') AND r.status='queued'
 AND (g.actor_token_id IS NULL OR g.actor_token_id=$2)
 AND NOT EXISTS(SELECT FROM gateway_external_requests x WHERE x.run_id=r.id)
 AND r.author_payload->>'skillId' IN ('test-author','acceptance-summary','module-authoring','usecase-planner','workspace-author')
 ORDER BY r.queue_seq FOR UPDATE OF r SKIP LOCKED LIMIT 1`, workspace, token).Scan(&runID)
	return runID, err
}

func HasDispatch(ctx context.Context, q core.QueryDB, run, workspace string) (bool, error) {
	var exists bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=$1 AND workspace_id=$2)`, run, workspace).Scan(&exists)
	return exists, err
}

func HasActiveExternalReservation(ctx context.Context, q core.QueryDB, run, token string) (bool, error) {
	var exists bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_external_requests x JOIN gateway_author_dispatches g ON g.run_id=x.run_id
		 WHERE x.run_id=$1 AND x.token_id=$2 AND g.settled_at IS NULL)`, run, token).Scan(&exists)
	return exists, err
}

func ExternalRunAuthorizationRevision(ctx context.Context, q core.QueryDB, run, workspace string) (int64, error) {
	var revision int64
	err := q.QueryRowContext(ctx, `SELECT w.authorization_revision FROM runs r JOIN workspaces w ON w.id=r.workspace_id WHERE r.id=$1 AND r.workspace_id=$2 AND EXISTS(SELECT FROM gateway_author_dispatches route WHERE route.run_id=r.id AND route.capability='whippet.author.external')`, run, workspace).Scan(&revision)
	return revision, core.DBError(err)
}
