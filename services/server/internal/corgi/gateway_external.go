package corgi

import (
	"bytes"
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

var ErrExternalPending = errors.New("gateway external claim or submission pending")

// Retain the original reservation key for Gateway retries. Record the first
// MCP caller to receive the claim so that a recovery request can also replay it.

func (p *Service) ClaimExternal(ctx context.Context, token core.AgentToken, request, run string) (bool, error) {
	g := p.gateway
	if g == nil || g.external == nil {
		return false, ErrUnavailable
	}
	d, err := readReservedDispatch(ctx, p.db, run, token.ID, request, token.WorkspaceID)
	if err != nil {
		return false, err
	}
	if d.engine != "external" || d.actorToken != nil && *d.actorToken != token.ID {
		return false, core.ErrNotFound
	}
	controller := Controller{service: p, external: true}
	if d.TaskID == nil && d.status == "queued" {
		if err := controller.Reconcile(ctx, run); err != nil {
			return false, err
		}
		d, err = readActiveDispatch(ctx, p.db, run)
		if err != nil {
			return false, err
		}
	}
	if d.TaskID == nil || d.status != "queued" && d.status != "running" {
		return false, nil
	}
	if err = d.verifyScope(ctx, p.db); err != nil {
		return false, err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// Serialize the remote claim with deletion of an empty local pin. Otherwise
	// one retry could delete a prior 204 while another has acquired the seat.
	if _, err = lockExternalReservation(ctx, tx, run, token.ID, request); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	allowed, err := gatewayActorAllowed(ctx, tx, d)
	if err != nil || !allowed {
		if err == nil {
			err = core.ErrNotFound
		}
		return false, err
	}
	tokenActive, err := p.tokens.AgentTokenActive(ctx, tx, d.workspace, token.ID)
	if err != nil {
		return false, err
	}
	if !tokenActive {
		return false, core.ErrNotFound
	}
	// The host pin survives ambiguous replies. Scoping the Gateway request ID
	// to all three identifiers lets definitively empty claims release the pin.
	key := core.ScriptHash(token.ID + "\n" + request + "\n" + *d.TaskID)
	assignment, err := g.external.ClaimTask(ctx, key, *d.TaskID)
	if err != nil {
		return false, err
	}
	if assignment == nil {
		if d.actorToken == nil {
			err = deleteEmptyExternalReservation(ctx, tx, run, token.ID, request)
		}
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	if assignment.TaskID != *d.TaskID {
		return false, core.ErrNotFound
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if err = controller.Bind(ctx, *assignment); err != nil {
		return false, err
	}
	g.externalSession.acceptClaim(*assignment)
	return true, nil
}

func (p *Service) bindExternalGatewayAssignment(ctx context.Context, d Dispatch, a agentgateway.Assignment) error {
	// Write back the remote attempt before attempting local admission. If the
	// process stops here, the node heartbeat recovers the same task and pin.
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	d, err = lockDispatch(ctx, tx, d.RunID)
	if err != nil {
		return err
	}
	rejected, err := p.pinGatewayAssignment(ctx, tx, d, a, p.gateway.config.ExternalNodeID, p.gateway.external)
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
		return cancelGatewayRun(ctx, p.db, d.RunID)
	}
	if d.HostAttempt != nil || d.status != "queued" {
		return nil
	}
	err = p.bindExternalGatewayRun(ctx, d)
	if errors.Is(err, core.ErrSkillUnavailable) {
		return errors.Join(err, rejectGatewayAuthor(ctx, p.db, d.RunID, err.Error()))
	}
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrConflict) || errors.Is(err, core.ErrInvalid) || workspacedomain.ErrorCode(err) != "" {
		return cancelGatewayRun(ctx, p.db, d.RunID)
	}
	return err
}

func (p *Service) bindExternalGatewayRun(ctx context.Context, d Dispatch) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = p.requireActiveWorkspace(ctx, tx, d.workspace); err != nil {
		return err
	}
	tokenID, request, err := readExternalReservation(ctx, tx, d.RunID)
	if err != nil {
		return core.DBError(err)
	}
	token, err := p.tokens.FindAgentTokenForUpdate(ctx, tx, d.workspace, tokenID)
	if err != nil {
		return err
	}
	if token.RevokedAt != nil || d.actorToken != nil && *d.actorToken != token.ID {
		return core.ErrNotFound
	}
	status, raw, err := lockExternalRun(ctx, tx, d.RunID, d.workspace)
	if err != nil {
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
		return core.ErrNotFound
	}
	active, err := hasActiveExternalClaim(ctx, tx, token.ID)
	if err != nil {
		return err
	}
	if active {
		return core.ErrConflict
	}
	if err = p.author.BindExternal(ctx, tx, token, request, d.RunID, raw); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service) ExternalAuthority(ctx context.Context, q core.QueryDB, c ExternalClaim, policy ToolPolicy) (*Dispatch, error) {
	d, err := readDispatch(ctx, q, c.RunID)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if p.gateway == nil || p.gateway.external == nil ||
		d.engine != "external" || d.workspace != c.WorkspaceID || core.StringValue(d.HostAttempt) != c.AttemptID ||
		core.StringValue(d.node) != p.gateway.config.ExternalNodeID || d.attempt == nil || d.TaskID == nil ||
		d.remoteCancelling || d.status != "running" || d.result != nil {
		return nil, core.ErrConflict
	}
	pinned, err := hasExternalReservation(ctx, q, c.RunID, c.TokenID)
	if err != nil {
		return nil, err
	}
	allowed, err := gatewayActorAllowed(ctx, q, d)
	if err != nil {
		return nil, err
	}
	if !pinned || !allowed {
		return nil, core.ErrNotFound
	}
	if err = d.verifyScope(ctx, q); err != nil {
		return nil, err
	}
	d.policy = policy
	d.policy.AllowedTools = c.AllowedTools
	return &d, nil
}

func (p *Service) RenewExternal(ctx context.Context, d *Dispatch) error {
	if d == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.gateway.externalSession.renew(*d)
}

func (p *Service) StageExternal(ctx context.Context, token core.AgentToken, run, attempt, lease, submit string, raw []byte, hash [32]byte) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	claim, err := p.author.LockExternalClaim(ctx, tx, token, run, attempt, lease)
	if err != nil {
		return err
	}
	if claim.State == "submitted" {
		tx.Rollback()
		return nil
	}
	priorID, priorHash, err := readExternalCandidateHash(ctx, tx, run)
	switch {
	case err == nil:
		if priorID != submit || !bytes.Equal(priorHash, hash[:]) {
			return core.ErrConflict
		}
	case errors.Is(err, sql.ErrNoRows):
		if err = p.author.CheckExternalLive(ctx, tx, claim); err != nil {
			return err
		}
		if ready, err := externalGatewayToolsDrained(ctx, tx, run); err != nil || !ready {
			if err == nil {
				err = ErrExternalPending
			}
			return err
		}
		d, err := p.ExternalAuthority(ctx, tx, claim, ToolPolicy{})
		if err != nil || d == nil {
			if err == nil {
				err = core.ErrNotFound
			}
			return err
		}
		if err = p.RenewExternal(ctx, d); err != nil {
			return err
		}
		if err = insertExternalCandidate(ctx, tx, run, submit, hash[:], string(raw)); err != nil {
			return err
		}
		if err = markExternalResultStaged(ctx, tx, run); err != nil {
			return err
		}
	default:
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	controller := Controller{service: p, external: true}
	callCtx, cancel := CallContext(ctx)
	defer cancel()
	if err = controller.Reconcile(callCtx, run); err != nil && !errors.Is(err, core.ErrNotFound) {
		return ErrExternalPending
	}
	claim, err = p.author.ReadExternalClaim(ctx, p.db, run, token.ID)
	if err != nil {
		return err
	}
	if claim.State != "submitted" {
		if claim.State == "active" {
			return ErrExternalPending
		}
		return core.ErrConflict
	}
	return nil
}

func (p *Service) reconcileExternalGateway(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d Dispatch, stopping bool) error {
	g := p.gateway
	if g.external == nil {
		return ErrUnavailable
	}
	if stopping {
		if err := cancelGatewayRun(ctx, p.db, d.RunID); err != nil {
			return err
		}
		if err := cancelExternalClaim(ctx, p.db, d.RunID); err != nil {
			return err
		}
		if err := p.browser.CloseForAuthorRun(ctx, p.db, d.RunID); err != nil {
			return err
		}
	}
	ready, err := externalGatewayToolsDrained(ctx, p.db, d.RunID)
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
		d, task, err = p.cancelGatewayTask(ctx, client, config, d)
	default:
		d, task, err = p.lookupGatewayTask(ctx, client, config, d)
	}
	if err != nil {
		return err
	}
	if !d.owns(task) {
		return p.reconcileGatewayCapabilityMismatch(ctx, client, config, d, task)
	}
	if task.Status == "cancelling" || task.Status == "running" {
		if d.attempt == nil || task.Attempt == nil || task.Attempt.ID != *d.attempt ||
			task.Attempt.NodeID != g.config.ExternalNodeID || task.Attempt.Version != *d.version {
			return nil
		}
		if task.Status == "cancelling" {
			if err = markRemoteCancelling(ctx, p.db, d.RunID); err != nil {
				return err
			}
			return cancelGatewayRun(ctx, p.db, d.RunID)
		}
		if !ready || d.result == nil || stopping {
			return nil
		}
		task, err = g.external.Finish(ctx, d.lease(), "succeeded", d.resultRef())
		if err != nil {
			return err
		}
		if !d.owns(task) {
			return core.ErrNotFound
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
			task.Attempt == nil || task.Attempt.ID != core.StringValue(d.attempt) || task.Attempt.NodeID != g.config.ExternalNodeID || d.version == nil || task.Attempt.Version != *d.version {
			if stopping && ready {
				return p.finishExternalGatewayRun(ctx, d, "cancelled")
			}
			return core.ErrConflict
		}
		claim, err := p.author.ReadExternalClaim(ctx, p.db, d.RunID, "")
		if err != nil {
			return err
		}
		token := core.AgentToken{ID: claim.TokenID, WorkspaceID: claim.WorkspaceID}
		submit, output, err := readExternalCandidate(ctx, p.db, d.RunID)
		if err != nil {
			return err
		}
		return p.author.CompleteExternal(ctx, token, d.RunID, claim.AttemptID, claim.LeaseID, submit, output)
	default:
		return nil
	}
}

func (p *Service) finishExternalGatewayRun(ctx context.Context, d Dispatch, status string) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	claimState, err := lockExternalClaimState(ctx, tx, d.RunID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if claimState == "timed_out" {
		status = "timed_out"
	}
	if err = cancelExternalClaim(ctx, tx, d.RunID); err != nil {
		return err
	}
	if err = completeExternalRun(ctx, tx, d.RunID, status); err != nil {
		return err
	}
	if err = p.FinishExternalInTx(ctx, tx, d.RunID); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service) FinishExternalInTx(ctx context.Context, tx *sql.Tx, run string) error {
	if err := deleteExternalCandidate(ctx, tx, run); err != nil {
		return err
	}
	if err := releaseRunSlot(ctx, tx, run); err != nil {
		return err
	}
	if err := markDispatchSettled(ctx, tx, run); err != nil {
		return err
	}
	return nil
}
