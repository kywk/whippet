package corgi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

func (p *Service) gatewayActiveRun(ctx context.Context, q core.QueryDB, run, attempt, manager string) (*Dispatch, error) {
	d, err := readDispatch(ctx, q, run)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	g := p.gateway
	if g == nil || core.StringValue(d.node) != g.config.NodeID ||
		core.StringValue(d.manager) != manager || core.StringValue(d.HostAttempt) != attempt || d.attempt == nil ||
		d.version == nil || d.TaskID == nil || d.remoteCancelling || d.result != nil || d.status != "dispatched" && d.status != "running" {
		return nil, core.ErrNotFound
	}
	allowed, err := gatewayActorAllowed(ctx, q, d)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, core.ErrNotFound
	}
	if err = d.verifyScope(ctx, q); err != nil {
		return nil, err
	}
	d.policy, err = p.author.AssignmentPolicy(ctx, q, ActiveRun{ID: d.RunID, Kind: d.kind, WorkspaceID: d.workspace, Status: d.status})
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (p *Service) Callback(ctx context.Context, q core.QueryDB, run, attempt, manager string) (*Dispatch, error) {
	d, err := p.gatewayActiveRun(ctx, q, run, attempt, manager)
	if d != nil && d.kind != "author" {
		return nil, core.ErrNotFound
	}
	return d, err
}

// Use the same digest in both halves of the Gateway grant. Drafts and other
// large tool arguments stay inside Whippet's existing validation boundary.
func (p *Service) AuthorizeTool(ctx context.Context, tx *sql.Tx, d *Dispatch, id, name, digest string, replay bool) error {
	if d == nil {
		return nil
	}
	if !d.policy.HasBudget || !core.ValidID(id) || !sha256Digest.MatchString(digest) || !slices.Contains(d.policy.AllowedTools, name) {
		return core.ErrHistoryUnavailable
	}
	priorName, priorDigest, err := readToolReceipt(ctx, tx, d.RunID, id)
	if replay {
		if err != nil || priorName != name || priorDigest != digest {
			return core.ErrHistoryUnavailable
		}
	} else {
		if !errors.Is(err, sql.ErrNoRows) {
			return core.ErrHistoryUnavailable
		}
		count, err := countToolCalls(ctx, tx, d.RunID)
		if err != nil {
			return err
		}
		if count >= d.policy.MaxToolCalls {
			return core.ErrHistoryUnavailable
		}
	}
	ctx, cancel := CallContext(ctx)
	defer cancel()
	args := json.RawMessage(core.JSONText(map[string]string{"whippet_arguments_sha256": digest}))
	g := p.gateway
	client, config, err := d.client(ctx, p, tx)
	if err != nil || g.consumerBlocked(config, false) {
		return core.ErrHistoryUnavailable
	}
	node := g.node
	if d.engine == "external" {
		node = g.external
	}
	owns := func(grant agentgateway.ToolGrant) bool {
		return agentgateway.ValidID(grant.ID) && grant.ProjectID == d.CorgiProjectID && grant.WorkspaceID == d.CorgiWorkspaceID &&
			grant.UserID == d.ActorID && grant.TaskID == *d.TaskID && grant.AttemptID == *d.attempt &&
			grant.ToolID == name && grant.ExpiresAt.After(time.Now())
	}
	lease := d.lease()
	grant, err := node.Grant(ctx, lease, id, name, args)
	if err != nil || !owns(grant) {
		return core.ErrHistoryUnavailable
	}
	// Replay is only for a domain receipt already saved under the same call
	// identity and argument hash. Grant() rechecks current policy and lease.
	if replay {
		return nil
	}
	consumed, err := client.ConsumeGrant(ctx, d.ActorID, grant.ID, args)
	if err != nil {
		if failure := classifyGatewayConsumerFailure(err); failure.governance {
			_ = p.recordGatewayConsumerHealth(ctx, config, failure.code, failure.delay)
		}
	}
	switch {
	case errors.Is(err, agentgateway.ErrGrantAlreadyConsumed):
		// Consume v1 checks used_at before comparing arguments. Grant rechecks
		// the lease and policy and returns the same ID only for the same call,
		// tool and digest. The caller still holds its domain transaction lock.
		confirmed, err := node.Grant(ctx, lease, id, name, args)
		if err != nil || confirmed.ID != grant.ID || !confirmed.ExpiresAt.Equal(grant.ExpiresAt) || !owns(confirmed) {
			return core.ErrHistoryUnavailable
		}
	case err != nil || consumed.ID != grant.ID || !owns(consumed):
		return core.ErrHistoryUnavailable
	}
	err = insertToolReceipt(ctx, tx, d.RunID, id, name, digest)
	return err
}

func (d *Dispatch) validateModelRequest(raw json.RawMessage) error {
	var request struct {
		Messages  []json.RawMessage `json:"messages"`
		Stream    *bool             `json:"stream"`
		Store     *bool             `json:"store"`
		MaxTokens int               `json:"max_completion_tokens"`
		Reasoning string            `json:"reasoning_effort"`
		Parallel  *bool             `json:"parallel_tool_calls"`
		Tools     []struct {
			Type     string `json:"type"`
			Function struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !d.policy.HasBudget || decoder.Decode(&request) != nil || len(request.Messages) == 0 || request.Stream == nil || *request.Stream || request.Store == nil || *request.Store ||
		request.Parallel != nil && *request.Parallel || request.MaxTokens < 1 || request.MaxTokens > d.policy.MaxOutputTokens {
		return core.ErrInvalid
	}
	if !agentgateway.ValidID(d.ModelID) {
		return core.ErrInvalid
	}
	for _, tool := range request.Tools {
		if tool.Type != "function" || !slices.Contains(d.policy.AllowedTools, tool.Function.Name) {
			return core.ErrInvalid
		}
	}
	return nil
}

// A local authorization callback and a later browser/account lookup each
// re-evaluate current Workspace membership. Removal closes both paths.
func (p *Service) CheckCredential(ctx context.Context, tx *sql.Tx, run, attempt, manager string) error {
	_, err := p.gatewayActiveRun(ctx, tx, run, attempt, manager)
	return err
}

type WorkerRequest struct {
	RequestID string          `json:"requestId"`
	Request   json.RawMessage `json:"request,omitempty"`
	Name      string          `json:"name,omitempty"`
	Digest    string          `json:"digest,omitempty"`
}

func (p *Service) CheckWorker(ctx context.Context, run, attempt, manager string) error {
	d, err := p.Callback(ctx, p.db, run, attempt, manager)
	if err != nil || d == nil {
		return core.ErrNotFound
	}
	return nil
}

func (p *Service) CallWorker(ctx context.Context, run, attempt, manager, operation string, body WorkerRequest, serverTool func(string) bool) (json.RawMessage, error) {
	d, err := p.Callback(ctx, p.db, run, attempt, manager)
	if err != nil || d == nil {
		return nil, core.ErrNotFound
	}
	if operation == "model" {
		validationErr := d.validateModelRequest(body.Request)
		if body.Name != "" || body.Digest != "" || validationErr != nil {
			return nil, core.ErrInvalid
		}
		// The node path owns credentials, attempt budget and provider URL.
		modelCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
		defer cancel()
		result, err := p.gateway.node.Model(modelCtx, d.lease(), body.RequestID, body.Request)
		if err != nil {
			return nil, core.ErrHistoryUnavailable
		}
		return result, nil
	}
	if len(body.Request) != 0 || serverTool(body.Name) || body.Name == "read_conversation_history" {
		return nil, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = p.runs.LockAttempt(ctx, tx, manager, run, attempt); err == nil {
		d, err = p.Callback(ctx, tx, run, attempt, manager)
		if err == nil && d != nil {
			err = p.AuthorizeTool(ctx, tx, d, body.RequestID, body.Name, body.Digest, false)
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return nil, core.ErrHistoryUnavailable
	}
	return json.RawMessage(`{"authorized":true}`), nil
}
