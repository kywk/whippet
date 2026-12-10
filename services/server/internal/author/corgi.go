package author

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

func (p *Service[R]) SaveGatewayAuthor(ctx context.Context, tx *sql.Tx, admission *corgi.Admission, runID, workspace string, input AuthorInput) error {
	if admission == nil {
		return corgi.ErrUnavailable
	}
	if input.Budget == nil || admission.UsesAuthorRuntime() && !ValidAuthorRuntime(input.Runtime) {
		return ErrSkillUnavailable
	}
	return p.gateway.SaveDispatch(ctx, tx, *admission, runID, workspace)
}

func (p *Service[R]) ExternalGatewayAuthority(ctx context.Context, q core.QueryDB, claim ExternalClaim, budget *AuthorBudget) (*corgi.Dispatch, error) {
	return p.gateway.ExternalAuthority(ctx, q, CorgiClaim(claim), CorgiToolBudget(budget))
}

func (p *Service[R]) claimExternalGatewayAuthor(ctx context.Context, token core.AgentToken, run, reservedRequest, request string) (*ExternalTask, error) {
	task, err := p.ClaimExternalGateway(ctx, token, reservedRequest, run)
	if err != nil || task == nil {
		return task, err
	}
	if err := p.gateway.RecordExternalClaimReceipt(ctx, p.store.db, run, token.ID, request); err != nil {
		return nil, err
	}
	return task, nil
}

func (p *Service[R]) ClaimExternalGateway(ctx context.Context, token core.AgentToken, request, run string) (*ExternalTask, error) {
	ctx, cancel := corgi.CallContext(ctx)
	defer cancel()
	bound, err := p.gateway.ClaimExternal(ctx, token, request, run)
	if err != nil || !bound {
		return nil, err
	}
	claim, err := readExternalClaimForRequest(ctx, p.store.db, run, token.ID, request)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task, err := p.ExternalTask(ctx, p.store.db, claim)
	return &task, err
}

func (p *Service[R]) stageExternalGateway(ctx context.Context, token core.AgentToken, run, attempt, lease, submit string, raw []byte) (ExternalSubmitResult, error) {
	if _, err := p.ValidateExternalAuthorSubmission(ctx, token, run, raw); err != nil {
		return ExternalSubmitResult{}, err
	}
	hash, err := externalOutputHash(raw)
	if err != nil {
		return ExternalSubmitResult{}, err
	}
	if err := p.gateway.StageExternal(ctx, token, run, attempt, lease, submit, raw, hash); err != nil {
		return ExternalSubmitResult{}, err
	}
	return p.CompleteExternalAuthor(ctx, token, run, attempt, lease, submit, raw, true)
}
func CorgiClaim(c ExternalClaim) corgi.ExternalClaim {
	return corgi.ExternalClaim{
		RunID: c.RunID, WorkspaceID: c.WorkspaceID, AttemptID: c.AttemptID, LeaseID: c.LeaseID, TokenID: c.TokenID, State: c.State,
		AllowedTools: c.AllowedTools, ExpiresAt: c.ExpiresAt, DeadlineAt: c.DeadlineAt, ContextRevision: c.ContextRevision,
	}
}

func CorgiToolBudget(budget *AuthorBudget) corgi.ToolPolicy {
	if budget == nil {
		return corgi.ToolPolicy{}
	}
	return corgi.ToolPolicy{HasBudget: true, MaxToolCalls: budget.MaxToolCalls, MaxOutputTokens: budget.EffectiveMaxOutputTokens()}
}
