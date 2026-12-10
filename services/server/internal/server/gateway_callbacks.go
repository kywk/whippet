package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const gatewayModelFrameLimit = 1 << 20

func (p *Postgres) gatewayActiveRun(ctx context.Context, q queryDB, run, attempt, manager string) (*gatewayDispatch, error) {
	d, err := scanGatewayDispatch(q.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1`, run))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	g := p.gateway
	if g == nil || stringValue(d.node) != g.config.NodeID ||
		stringValue(d.manager) != manager || stringValue(d.hostAttempt) != attempt || d.attempt == nil ||
		d.version == nil || d.task == nil || d.remoteCancelling || d.result != nil || d.status != "dispatched" && d.status != "running" {
		return nil, ErrNotFound
	}
	allowed, err := gatewayActorAllowed(ctx, q, d)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrNotFound
	}
	if err = d.verifyScope(ctx, q); err != nil {
		return nil, err
	}
	var a Assignment
	a.ID, a.Kind, a.WorkspaceID, a.Status = d.run, d.kind, d.workspace, d.status
	var author, scope []byte
	if err = q.QueryRowContext(ctx, `SELECT author_payload,workspace_context,scope_proposal_id,script_origin FROM runs WHERE id=$1`, run).Scan(&author, &scope, &a.scopeProposalID, &a.ScriptOrigin); err != nil {
		return nil, err
	}
	if err = decodeAssignmentAuthor(&a, string(author)); err != nil {
		return nil, err
	}
	if a.WorkspaceContext, err = workspacedomain.DecodeContext(scope); err != nil {
		return nil, err
	}
	if err = p.assignmentAllowed(ctx, q, &a); err != nil {
		return nil, err
	}
	if a.Author != nil {
		d.allowedTools = a.Author.AllowedTools
		d.budget = a.Author.Budget
	}
	return &d, nil
}

func (p *Postgres) gatewayCallback(ctx context.Context, q queryDB, run, attempt, manager string) (*gatewayDispatch, error) {
	d, err := p.gatewayActiveRun(ctx, q, run, attempt, manager)
	if d != nil && d.kind != "author" {
		return nil, ErrNotFound
	}
	return d, err
}

// Use the same digest in both halves of the Gateway grant. Drafts and other
// large tool arguments stay inside Whippet's existing validation boundary.
func (p *Postgres) authorizeGatewayTool(ctx context.Context, tx *sql.Tx, d *gatewayDispatch, id, name, digest string, replay bool) error {
	if d == nil {
		return nil
	}
	if d.budget == nil || !ValidID(id) || !inspectionDigest.MatchString(digest) || !slices.Contains(d.allowedTools, name) {
		return ErrHistoryUnavailable
	}
	var priorName, priorDigest string
	err := tx.QueryRowContext(ctx, `SELECT tool_id,argument_digest FROM gateway_tool_calls WHERE run_id=$1 AND call_id=$2`, d.run, id).Scan(&priorName, &priorDigest)
	if replay {
		if err != nil || priorName != name || priorDigest != digest {
			return ErrHistoryUnavailable
		}
	} else {
		if !errors.Is(err, sql.ErrNoRows) {
			return ErrHistoryUnavailable
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM gateway_tool_calls WHERE run_id=$1`, d.run).Scan(&count); err != nil {
			return err
		}
		if count >= d.budget.MaxToolCalls {
			return ErrHistoryUnavailable
		}
	}
	ctx, cancel := gatewayCallContext(ctx)
	defer cancel()
	args := json.RawMessage(jsonText(map[string]string{"whippet_arguments_sha256": digest}))
	g := p.gateway
	client, config, err := d.client(ctx, p, tx)
	if err != nil || g.consumerBlocked(config, false) {
		return ErrHistoryUnavailable
	}
	node := g.node
	if d.engine == "external" {
		node = g.external
	}
	owns := func(grant agentgateway.ToolGrant) bool {
		return agentgateway.ValidID(grant.ID) && grant.ProjectID == d.corgiProject && grant.WorkspaceID == d.corgiWorkspace &&
			grant.UserID == d.actor && grant.TaskID == *d.task && grant.AttemptID == *d.attempt &&
			grant.ToolID == name && grant.ExpiresAt.After(time.Now())
	}
	lease := d.lease()
	grant, err := node.Grant(ctx, lease, id, name, args)
	if err != nil || !owns(grant) {
		return ErrHistoryUnavailable
	}
	// Replay is only for a domain receipt already saved under the same call
	// identity and argument hash. Grant() rechecks current policy and lease.
	if replay {
		return nil
	}
	consumed, err := client.ConsumeGrant(ctx, d.actor, grant.ID, args)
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
			return ErrHistoryUnavailable
		}
	case err != nil || consumed.ID != grant.ID || !owns(consumed):
		return ErrHistoryUnavailable
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO gateway_tool_calls(run_id,call_id,tool_id,argument_digest) VALUES($1,$2,$3,$4)`, d.run, id, name, digest)
	return err
}

func (d *gatewayDispatch) validateModelRequest(raw json.RawMessage) error {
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
	if d.budget == nil || decoder.Decode(&request) != nil || len(request.Messages) == 0 || request.Stream == nil || *request.Stream || request.Store == nil || *request.Store ||
		request.Parallel != nil && *request.Parallel || request.MaxTokens < 1 || request.MaxTokens > d.budget.effectiveMaxOutputTokens() {
		return ErrInvalid
	}
	if !agentgateway.ValidID(d.modelID) {
		return ErrInvalid
	}
	for _, tool := range request.Tools {
		if tool.Type != "function" || !slices.Contains(d.allowedTools, tool.Function.Name) {
			return ErrInvalid
		}
	}
	return nil
}

func (a *API) gatewayWorkerCall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := a.store.(*Postgres)
	if !ok || p.gateway == nil || r.TLS == nil || a.engine == nil {
		a.fail(w, ErrNotFound)
		return
	}
	run, attempt := r.PathValue("id"), r.PathValue("attemptId")
	operation := r.PathValue("operation")
	if !ValidID(run) || !ValidID(attempt) || operation != "model" && operation != "tool-grant" {
		a.fail(w, ErrNotFound)
		return
	}
	node := nodeFromContext(r.Context())
	manager, epoch, ready := a.engine.credentialManager(node.ID)
	if !ready || manager != p.gateway.config.ManagerID || node.ID != manager {
		a.fail(w, ErrNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gatewayModelFrameLimit))
	if err != nil || !utf8.Valid(raw) || strictJSONNoDuplicates(raw) != nil {
		a.fail(w, ErrInvalid)
		return
	}
	var body struct {
		RequestID string          `json:"requestId"`
		Request   json.RawMessage `json:"request,omitempty"`
		Name      string          `json:"name,omitempty"`
		Digest    string          `json:"digest,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !ValidID(body.RequestID) {
		a.fail(w, ErrInvalid)
		return
	}
	ctx := r.Context()
	d, err := p.gatewayCallback(ctx, p.DB, run, attempt, manager)
	if d == nil || err != nil {
		a.fail(w, ErrNotFound)
		return
	}
	var result json.RawMessage
	if operation == "model" {
		validationErr := d.validateModelRequest(body.Request)
		if body.Name != "" || body.Digest != "" || validationErr != nil {
			a.fail(w, ErrInvalid)
			return
		}
		// The node path owns credentials, attempt budget and provider URL.
		modelCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
		defer cancel()
		result, err = p.gateway.node.Model(modelCtx, d.lease(), body.RequestID, body.Request)
	} else {
		if len(body.Request) != 0 || platformServerTool(body.Name) || body.Name == "read_conversation_history" {
			a.fail(w, ErrInvalid)
			return
		}
		tx, txErr := p.DB.BeginTx(ctx, nil)
		if txErr != nil {
			a.fail(w, txErr)
			return
		}
		defer tx.Rollback()
		if _, err = lockAttempt(ctx, tx, manager, run, attempt); err == nil {
			d, err = p.gatewayCallback(ctx, tx, run, attempt, manager)
			if err == nil && d != nil {
				err = p.authorizeGatewayTool(ctx, tx, d, body.RequestID, body.Name, body.Digest, false)
			}
		}
		if err == nil {
			err = tx.Commit()
		}
		result = json.RawMessage(`{"authorized":true}`)
	}
	if err != nil {
		a.fail(w, ErrHistoryUnavailable)
		return
	}
	if current, currentEpoch, ready := a.engine.credentialManager(node.ID); !ready || current != manager || currentEpoch != epoch {
		a.fail(w, ErrNotFound)
		return
	}
	if d, err = p.gatewayCallback(ctx, p.DB, run, attempt, manager); err != nil || d == nil {
		a.fail(w, ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// A local authorization callback and a later browser/account lookup each
// re-evaluate current Workspace membership. Removal closes both paths.
func (p *Postgres) gatewayCredentialAllowed(ctx context.Context, tx *sql.Tx, run, attempt, manager string) error {
	_, err := p.gatewayActiveRun(ctx, tx, run, attempt, manager)
	return err
}
