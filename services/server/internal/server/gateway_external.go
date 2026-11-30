package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

var errGatewayExternalPending = errors.New("gateway external claim or submission pending")

func (p *Postgres) reserveExternalGateway(ctx context.Context, tx *sql.Tx, run, token, request string) error {
	return affected(tx.ExecContext(ctx, `INSERT INTO gateway_external_requests(run_id,token_id,request_id) VALUES($1,$2,$3)
		ON CONFLICT DO NOTHING`, run, token, request))
}

func externalGatewayClaimPending(ctx context.Context, tx *sql.Tx, token string) (bool, error) {
	var pending bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_external_requests x
		JOIN runs r ON r.id=x.run_id JOIN gateway_author_dispatches g ON g.run_id=x.run_id
		WHERE x.token_id=$1 AND r.status='queued' AND g.settled_at IS NULL)`, token).Scan(&pending)
	return pending, err
}

func (p *Postgres) claimExternalGatewayAuthor(ctx context.Context, token AgentToken, run, reservedRequest, request string) (*ExternalTask, error) {
	task, err := p.claimExternalGateway(ctx, token, reservedRequest, run)
	if err != nil || task == nil {
		return task, err
	}
	if err := recordExternalGatewayClaimReceipt(ctx, p.DB, run, token.ID, request); err != nil {
		return nil, err
	}
	return task, nil
}

// Retain the original reservation key for Gateway retries. Record the first
// MCP caller to receive the claim so that a recovery request can also replay it.
func recordExternalGatewayClaimReceipt(ctx context.Context, q siteAIExecer, run, token, request string) error {
	return affected(q.ExecContext(ctx, `UPDATE gateway_external_requests
		SET claim_receipt_request_id=COALESCE(claim_receipt_request_id,$3)
		WHERE run_id=$1 AND token_id=$2 AND (claim_receipt_request_id IS NULL OR $3 IN (request_id,claim_receipt_request_id))`, run, token, request))
}

func (p *Postgres) claimExternalGateway(ctx context.Context, token AgentToken, request, run string) (*ExternalTask, error) {
	g := p.gateway
	if g == nil || g.external == nil || token.TeamWorkerID != "" {
		return nil, errGatewayUnavailable
	}
	ctx, cancel := gatewayCallContext(ctx)
	defer cancel()
	d, err := scanGatewayDispatch(p.DB.QueryRowContext(ctx, gatewayDispatchSelect+`
		JOIN gateway_external_requests x ON x.run_id=g.run_id
		WHERE g.run_id=$1 AND x.token_id=$2 AND x.request_id=$3 AND g.workspace_id=$4 AND g.settled_at IS NULL`, run, token.ID, request, token.WorkspaceID))
	if err != nil {
		return nil, err
	}
	if d.engine != "external" || d.project != g.config.ProjectID || d.actorToken != nil && *d.actorToken != token.ID {
		return nil, ErrNotFound
	}
	controller := gatewayController{store: p, external: true}
	if d.task == nil && d.status == "queued" {
		if err := controller.reconcile(ctx, run); err != nil {
			return nil, err
		}
		d, err = scanGatewayDispatch(p.DB.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL`, run))
		if err != nil {
			return nil, err
		}
	}
	if d.task == nil || d.status != "queued" && d.status != "running" {
		return nil, nil
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Serialize the remote claim with deletion of an empty local pin. Otherwise
	// one retry could delete a prior 204 while another has acquired the seat.
	var pinned string
	if err = tx.QueryRowContext(ctx, `SELECT run_id FROM gateway_external_requests
		WHERE run_id=$1 AND token_id=$2 AND request_id=$3 FOR UPDATE`, run, token.ID, request).Scan(&pinned); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	allowed, err := gatewayActorAllowed(ctx, tx, d)
	if err != nil || !allowed {
		if err == nil {
			err = ErrNotFound
		}
		return nil, err
	}
	var tokenActive bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM agent_tokens WHERE id=$1 AND workspace_id=$2 AND revoked_at IS NULL AND team_worker_id IS NULL)`, token.ID, d.workspace).Scan(&tokenActive); err != nil {
		return nil, err
	}
	if !tokenActive {
		return nil, ErrNotFound
	}
	// The host pin survives ambiguous replies. Scoping the Gateway request ID
	// to all three identifiers lets definitively empty claims release the pin.
	key := scriptHash(token.ID + "\n" + request + "\n" + *d.task)
	assignment, err := g.external.ClaimTask(ctx, key, *d.task)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		if d.actorToken == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM gateway_external_requests x USING gateway_author_dispatches g
				WHERE x.run_id=g.run_id AND x.run_id=$1 AND x.token_id=$2 AND x.request_id=$3 AND g.gateway_attempt_id IS NULL`, run, token.ID, request)
		}
		if err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	if assignment.TaskID != *d.task {
		return nil, ErrNotFound
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if err = controller.bind(ctx, *assignment); err != nil {
		return nil, err
	}
	claim, err := scanExternalClaim(p.DB.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND token_id=$2 AND request_id=$3`, run, token.ID, request))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task, err := p.externalTask(ctx, p.DB, claim)
	return &task, err
}

func (p *Postgres) bindExternalGatewayAssignment(ctx context.Context, d gatewayDispatch, a agentgateway.Assignment) error {
	// Write back the remote attempt before attempting local admission. If the
	// process stops here, the node heartbeat recovers the same task and pin.
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	d, err = scanGatewayDispatch(tx.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL FOR UPDATE OF r,g`, d.run))
	if err != nil {
		return err
	}
	rejected, err := pinGatewayAssignment(ctx, tx, d, a, p.gateway.config.ExternalNodeID)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if rejected != nil {
		return rejected
	}
	if a.CancelRequested {
		return cancelGatewayRun(ctx, p.DB, d.run)
	}
	if d.hostAttempt != nil || d.status != "queued" {
		return nil
	}
	err = p.bindExternalGatewayRun(ctx, d)
	if errors.Is(err, ErrSkillUnavailable) {
		return errors.Join(err, rejectGatewayAuthor(ctx, p.DB, d.run, err.Error()))
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid) || workspaceErrorCode(err) != "" {
		return cancelGatewayRun(ctx, p.DB, d.run)
	}
	return err
}

func (p *Postgres) bindExternalGatewayRun(ctx context.Context, d gatewayDispatch) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = requireActiveWorkspace(ctx, tx, d.workspace); err != nil {
		return err
	}
	var tokenID, request string
	if err = tx.QueryRowContext(ctx, `SELECT token_id,request_id FROM gateway_external_requests WHERE run_id=$1`, d.run).Scan(&tokenID, &request); err != nil {
		return dbError(err)
	}
	token, err := scanAgentToken(tx.QueryRowContext(ctx, `SELECT `+agentTokenColumns+` FROM agent_tokens WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, tokenID, d.workspace))
	if err != nil {
		return err
	}
	if token.RevokedAt != nil || token.TeamWorkerID != "" || d.actorToken != nil && *d.actorToken != token.ID {
		return ErrNotFound
	}
	var status string
	var raw []byte
	if err = tx.QueryRowContext(ctx, `SELECT status,author_payload FROM runs WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, d.run, d.workspace).Scan(&status, &raw); err != nil {
		return err
	}
	if status != "queued" {
		return nil
	}
	allowed, err := gatewayActorAllowed(ctx, tx, d)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrNotFound
	}
	var active bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM external_author_claims WHERE token_id=$1 AND state='active')`, token.ID).Scan(&active); err != nil {
		return err
	}
	if active {
		return ErrConflict
	}
	if _, err = p.claimExternalRunInTx(ctx, tx, token, request, d.run, raw, true); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) externalGatewayAuthority(ctx context.Context, q queryDB, c externalClaim, budget *AuthorBudget) (*gatewayDispatch, error) {
	d, err := scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1`, c.RunID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if p.gateway == nil || p.gateway.external == nil || d.project != p.gateway.config.ProjectID ||
		d.engine != "external" || d.workspace != c.WorkspaceID || stringValue(d.hostAttempt) != c.AttemptID ||
		stringValue(d.node) != p.gateway.config.ExternalNodeID || d.attempt == nil || d.task == nil ||
		d.remoteCancelling || d.status != "running" || d.result != nil || c.TeamWorkerID != nil {
		return nil, ErrConflict
	}
	var pinned bool
	if err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_external_requests WHERE run_id=$1 AND token_id=$2)`, c.RunID, c.TokenID).Scan(&pinned); err != nil {
		return nil, err
	}
	allowed, err := gatewayActorAllowed(ctx, q, d)
	if err != nil {
		return nil, err
	}
	if !pinned || !allowed {
		return nil, ErrNotFound
	}
	d.allowedTools = c.AllowedTools
	d.budget = budget
	return &d, nil
}

func (p *Postgres) renewExternalGateway(ctx context.Context, d *gatewayDispatch) error {
	if d == nil {
		return nil
	}
	ctx, cancel := gatewayCallContext(ctx)
	defer cancel()
	h, err := p.gateway.external.Heartbeat(ctx, []agentgateway.Lease{d.lease()}, false)
	if err != nil {
		return errGatewayUnavailable
	}
	for _, a := range h.Assignments {
		if a.Lease == d.lease() && !a.CancelRequested && d.matchesAssignmentWork(a) && d.matchesAuthorSource(a) {
			return nil
		}
	}
	return ErrConflict
}

func (p *Postgres) stageExternalGateway(ctx context.Context, token AgentToken, run, attempt, lease, submit string, raw []byte) (ExternalSubmitResult, error) {
	if _, err := p.validateExternalAuthorSubmission(ctx, token, run, raw); err != nil {
		return ExternalSubmitResult{}, err
	}
	hash, err := externalOutputHash(raw)
	if err != nil {
		return ExternalSubmitResult{}, err
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return ExternalSubmitResult{}, err
	}
	defer tx.Rollback()
	claim, err := p.lockExternalClaim(ctx, tx, token, run, attempt, lease)
	if err != nil {
		return ExternalSubmitResult{}, err
	}
	if claim.State == "submitted" {
		tx.Rollback()
		return p.completeExternalAuthor(ctx, token, run, attempt, lease, submit, raw, true)
	}
	var priorID string
	var priorHash []byte
	err = tx.QueryRowContext(ctx, `SELECT submit_id,output_hash FROM gateway_external_candidates WHERE run_id=$1`, run).Scan(&priorID, &priorHash)
	switch {
	case err == nil:
		if priorID != submit || !bytes.Equal(priorHash, hash[:]) {
			return ExternalSubmitResult{}, ErrConflict
		}
	case errors.Is(err, sql.ErrNoRows):
		if err = p.externalLive(ctx, tx, claim); err != nil {
			return ExternalSubmitResult{}, err
		}
		if ready, err := externalGatewayToolsDrained(ctx, tx, run); err != nil || !ready {
			if err == nil {
				err = errGatewayExternalPending
			}
			return ExternalSubmitResult{}, err
		}
		d, err := p.externalGatewayAuthority(ctx, tx, claim, nil)
		if err != nil || d == nil {
			if err == nil {
				err = ErrNotFound
			}
			return ExternalSubmitResult{}, err
		}
		if err = p.renewExternalGateway(ctx, d); err != nil {
			return ExternalSubmitResult{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO gateway_external_candidates(run_id,submit_id,output_hash,output) VALUES($1,$2,$3,$4)`, run, submit, hash[:], string(raw)); err != nil {
			return ExternalSubmitResult{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET worker_result='succeeded' WHERE run_id=$1`, run); err != nil {
			return ExternalSubmitResult{}, err
		}
	default:
		return ExternalSubmitResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return ExternalSubmitResult{}, err
	}
	controller := gatewayController{store: p, external: true}
	callCtx, cancel := gatewayCallContext(ctx)
	defer cancel()
	if err = controller.reconcile(callCtx, run); err != nil && !errors.Is(err, ErrNotFound) {
		return ExternalSubmitResult{}, errGatewayExternalPending
	}
	claim, err = scanExternalClaim(p.DB.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1 AND token_id=$2`, run, token.ID))
	if err != nil {
		return ExternalSubmitResult{}, err
	}
	if claim.State != "submitted" {
		if claim.State == "active" {
			return ExternalSubmitResult{}, errGatewayExternalPending
		}
		return ExternalSubmitResult{}, ErrConflict
	}
	return p.completeExternalAuthor(ctx, token, run, attempt, lease, submit, raw, true)
}

func externalGatewayToolsDrained(ctx context.Context, q queryDB, run string) (bool, error) {
	var ready bool
	err := q.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM external_author_tool_calls WHERE run_id=$1 AND state='sent')
		AND NOT EXISTS(SELECT FROM agent_browser_leases WHERE author_run_id=$1 AND NOT reclaimed)`, run).Scan(&ready)
	return ready, err
}

func (p *Postgres) reconcileExternalGateway(ctx context.Context, d gatewayDispatch, stopping bool) error {
	g := p.gateway
	if g.external == nil {
		return errGatewayUnavailable
	}
	if stopping {
		if err := cancelGatewayRun(ctx, p.DB, d.run); err != nil {
			return err
		}
		if _, err := p.DB.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=$1 AND state='active'`, d.run); err != nil {
			return err
		}
		if _, err := p.DB.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE author_run_id=$1 AND NOT reclaimed AND state IN ('opening','ready')`, d.run); err != nil {
			return err
		}
	}
	ready, err := externalGatewayToolsDrained(ctx, p.DB, d.run)
	if err != nil {
		return err
	}
	var task agentgateway.Task
	switch {
	case d.remoteCancelling && ready && d.attempt != nil:
		task, err = g.external.Finish(ctx, d.lease(), "cancelled", "")
	case d.remoteCancelling:
		return nil
	case stopping:
		task, err = g.project.Cancel(ctx, d.actor, *d.task)
	default:
		task, err = g.project.Lookup(ctx, d.actor, *d.task)
	}
	if err != nil {
		return err
	}
	if !d.owns(task) {
		return p.reconcileGatewayCapabilityMismatch(ctx, d, task)
	}
	if task.Status == "cancelling" || task.Status == "running" {
		if d.attempt == nil || task.Attempt == nil || task.Attempt.ID != *d.attempt ||
			task.Attempt.NodeID != g.config.ExternalNodeID || task.Attempt.Version != *d.version {
			return nil
		}
		if task.Status == "cancelling" {
			if _, err = p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET remote_cancelling=true WHERE run_id=$1`, d.run); err != nil {
				return err
			}
			return cancelGatewayRun(ctx, p.DB, d.run)
		}
		if !ready || d.result == nil || stopping {
			return nil
		}
		task, err = g.external.Finish(ctx, d.lease(), "succeeded", d.resultRef())
		if err != nil {
			return err
		}
		if !d.owns(task) {
			return ErrNotFound
		}
	}
	switch task.Status {
	case "cancelled", "failed":
		if !ready {
			return nil
		}
		return p.finishExternalGatewayRun(ctx, d, task.Status)
	case "succeeded":
		if stopping || !ready || d.result == nil || task.ResultRef != d.resultRef() ||
			task.Attempt == nil || task.Attempt.ID != stringValue(d.attempt) || task.Attempt.NodeID != g.config.ExternalNodeID || d.version == nil || task.Attempt.Version != *d.version {
			if stopping && ready {
				return p.finishExternalGatewayRun(ctx, d, "cancelled")
			}
			return ErrConflict
		}
		claim, err := scanExternalClaim(p.DB.QueryRowContext(ctx, `SELECT `+externalClaimColumns+` FROM external_author_claims WHERE run_id=$1`, d.run))
		if err != nil {
			return err
		}
		token := AgentToken{ID: claim.TokenID, WorkspaceID: claim.WorkspaceID}
		var submit string
		var output []byte
		if err = p.DB.QueryRowContext(ctx, `SELECT submit_id,output FROM gateway_external_candidates WHERE run_id=$1`, d.run).Scan(&submit, &output); err != nil {
			return err
		}
		_, err = p.completeExternalAuthor(ctx, token, d.run, claim.AttemptID, claim.LeaseID, submit, output, true)
		return err
	default:
		return nil
	}
}

func (p *Postgres) finishExternalGatewayRun(ctx context.Context, d gatewayDispatch, status string) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var claimState string
	err = tx.QueryRowContext(ctx, `SELECT state FROM external_author_claims WHERE run_id=$1 FOR UPDATE`, d.run).Scan(&claimState)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if claimState == "timed_out" {
		status = "timed_out"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE external_author_claims SET state='cancelled' WHERE run_id=$1 AND state='active'`, d.run); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=$2,finished_at=COALESCE(finished_at,now()),slot_released=true
		WHERE id=$1 AND status IN ('queued','running','cancelling','cancelled','timed_out')`, d.run, status); err != nil {
		return err
	}
	if err = p.finishExternalGatewayInTx(ctx, tx, d.run); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) finishExternalGatewayInTx(ctx context.Context, tx *sql.Tx, run string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM gateway_external_candidates WHERE run_id=$1`, run); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET slot_released=true WHERE id=$1`, run); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET settled_at=now() WHERE run_id=$1 AND settled_at IS NULL`, run); err != nil {
		return err
	}
	return nil
}
