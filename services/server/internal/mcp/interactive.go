package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (s *Service) interactiveDraftCreate(ctx context.Context, token core.AgentToken, canonical []byte) (any, error) {
	var args struct {
		RequestID, Kind, Name, Description string
		Slug                               *string
	}
	if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.RequestID) {
		return nil, core.ErrInvalid
	}
	if args.Kind != "module" && args.Kind != "usecase" {
		return nil, core.ErrInvalid
	}
	if (args.Kind == "module" && (args.Slug == nil || !testcase.ValidModuleSlug(*args.Slug))) || (args.Kind == "usecase" && args.Slug != nil) {
		return nil, core.ErrInvalid
	}
	args.Name = strings.TrimSpace(args.Name)
	if args.Name == "" || len(args.Name) > 200 || len(args.Description) > 16384 {
		return nil, core.ErrInvalid
	}
	op := interactiveOp("draft_create", args.RequestID, canonical)
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	status, err := s.deps.Workspaces.LockWorkStatus(ctx, tx, token.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if err = s.deps.Tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
		return nil, err
	}
	if prior, e := s.store.priorInteractiveOperation(ctx, tx, token, op); e != nil {
		return nil, e
	} else if prior != nil {
		return prior, tx.Commit()
	}
	if err := status.WorkError(); err != nil {
		return nil, err
	}
	if err = s.deps.Workspaces.RequireConfirmedScope(ctx, tx, token.WorkspaceID); err != nil {
		return nil, err
	}
	test, err := s.deps.Tests.InsertPlatformTest(ctx, tx, token.WorkspaceID, args.Name, args.Description, args.Kind, args.Slug)
	if err != nil {
		return nil, err
	}
	testID := test.ID
	session, _, err := s.deps.Tests.StartEditingSessionInTx(ctx, tx, testID, "ai")
	if err != nil {
		return nil, err
	}
	if err = s.store.recordDraftSource(ctx, tx, token, testID); err != nil {
		return nil, err
	}
	result := map[string]any{"testId": testID, "editingSessionId": session.ID, "revision": session.Draft.Revision, "contextRevision": session.ContextRevision}
	if err = s.store.saveInteractiveOperation(ctx, tx, token, op, result); err != nil {
		return nil, err
	}
	return result, tx.Commit()
}

func (s *Service) interactiveAuthorStart(ctx context.Context, token core.AgentToken, canonical []byte) (any, error) {
	var args struct {
		RequestID, TestID, EditingSessionID, Instruction string
		Revision                                         int
		ContextRevision                                  int64
	}
	if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.RequestID) || !core.ValidID(args.TestID) || !core.ValidID(args.EditingSessionID) || args.Revision < 1 || args.ContextRevision < 0 || author.ValidateUserMessage(args.Instruction) != nil {
		return nil, core.ErrInvalid
	}
	op := interactiveOp("author_start", args.RequestID, canonical)
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := s.deps.Workspaces.LockWorkStatus(ctx, tx, token.WorkspaceID); err != nil {
		return nil, err
	}
	// A committed replay needs no draft lock. New work follows the established
	// Workspace/Test/Draft -> Token -> Claim order used by submit and platform tools.
	if prior, e := s.store.priorInteractiveOperation(ctx, tx, token, op); e != nil {
		return nil, e
	} else if prior != nil {
		if err = s.deps.Tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
			return nil, err
		}
		result, e := s.replayInteractiveAuthorStart(ctx, tx, token, prior)
		if e != nil {
			return nil, e
		}
		return s.finishInteractiveAuthorStart(ctx, tx, token, args.RequestID, result)
	}
	if err := s.deps.Tests.RequireTestOwner(ctx, tx, args.TestID, token.WorkspaceID); err != nil {
		return nil, err
	}
	d, session, err := s.deps.Tests.RequireEditingDraft(ctx, tx, args.TestID, args.EditingSessionID)
	if err != nil {
		return nil, err
	}
	if err = s.deps.Tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
		return nil, err
	}
	if prior, e := s.store.priorInteractiveOperation(ctx, tx, token, op); e != nil {
		return nil, e
	} else if prior != nil {
		result, e := s.replayInteractiveAuthorStart(ctx, tx, token, prior)
		if e != nil {
			return nil, e
		}
		return s.finishInteractiveAuthorStart(ctx, tx, token, args.RequestID, result)
	}
	if err = s.deps.Workspaces.RequireConfirmedScope(ctx, tx, token.WorkspaceID); err != nil {
		return nil, err
	}
	active, err := s.deps.Author.HasActiveExternalClaim(ctx, tx, token.ID)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, core.ErrConflict
	}
	if pending, err := s.deps.Gateway.ExternalClaimPending(ctx, tx, token.ID); err != nil || pending {
		if err != nil {
			return nil, err
		}
		return nil, core.ErrConflict
	}
	if session.WorkspaceID != token.WorkspaceID || d.ScriptOrigin != "ai" || args.Revision != d.Revision || args.ContextRevision != session.ContextRevision {
		return nil, core.ErrConflict
	}
	kind, err := s.deps.Tests.TestKind(ctx, tx, args.TestID)
	if err != nil {
		return nil, err
	}
	if kind == "test" {
		report, err := s.deps.Reports.ReadSession(ctx, tx, d)
		if err != nil {
			return nil, err
		}
		if !report.BehaviorConfirmed || report.Decision != customreport.Configure {
			return nil, core.ErrConflict
		}
	} else if kind != "module" && kind != "usecase" {
		return nil, core.ErrConflict
	}
	authorCtx := core.WithAgentToken(ctx, token)
	runID, err := s.deps.Author.StartExternalAuthor(authorCtx, tx, d, session, args.Instruction)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Gateway.ReserveExternal(ctx, tx, runID, token.ID, args.RequestID); err != nil {
		return nil, err
	}
	result := pendingInteractiveAuthor{runID}
	authorizationRevision, err := s.deps.Workspaces.AuthorizationRevision(ctx, tx, token.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if err = s.store.saveInteractiveOperation(ctx, tx, token, op, map[string]any{"runId": runID, "authorizationRevision": authorizationRevision}); err != nil {
		return nil, err
	}
	return s.finishInteractiveAuthorStart(ctx, tx, token, args.RequestID, result)
}

type pendingInteractiveAuthor struct{ run string }

func (s *Service) finishInteractiveAuthorStart(ctx context.Context, tx *sql.Tx, token core.AgentToken, request string, result any) (any, error) {
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if pending, ok := result.(pendingInteractiveAuthor); ok {
		task, err := s.deps.Author.ClaimExternalGateway(ctx, token, request, pending.run)
		if err != nil {
			return nil, err
		}
		return map[string]any{"task": task}, nil
	}
	return result, nil
}

func (s *Service) replayInteractiveAuthorStart(ctx context.Context, tx *sql.Tx, token core.AgentToken, prior json.RawMessage) (any, error) {
	var saved struct {
		RunID                 string `json:"runId"`
		AuthorizationRevision int64  `json:"authorizationRevision"`
	}
	if json.Unmarshal(prior, &saved) != nil || !core.ValidID(saved.RunID) {
		return nil, core.ErrInvalid
	}
	if err := s.deps.Workspaces.RequireConfirmedScope(ctx, tx, token.WorkspaceID); err != nil {
		return nil, err
	}
	currentRevision, err := s.deps.Gateway.ExternalRunAuthorizationRevision(ctx, tx, saved.RunID, token.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if saved.AuthorizationRevision != currentRevision {
		return nil, core.ErrConflict
	}
	c, err := s.deps.Author.ReadScopedExternalClaim(ctx, tx, saved.RunID, token.ID, token.WorkspaceID)
	if errors.Is(err, core.ErrNotFound) {
		exists, err := s.deps.Gateway.HasActiveExternalReservation(ctx, tx, saved.RunID, token.ID)
		if err != nil {
			return nil, err
		}
		if exists {
			return pendingInteractiveAuthor{saved.RunID}, nil
		}
	}
	if err != nil {
		return nil, err
	}
	if c.State == "active" {
		if err = s.deps.Author.RenewExternalClaim(ctx, tx, c); err != nil {
			return nil, err
		}
	}
	task, err := s.deps.Author.ExternalTask(ctx, tx, c)
	if err != nil {
		return nil, err
	}
	return map[string]any{"task": task}, nil
}

func (s *Service) interactiveDraftGet(ctx context.Context, token core.AgentToken, canonical []byte) (any, error) {
	var args struct {
		TestID string `json:"testId"`
	}
	if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.TestID) {
		return nil, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	test, err := s.deps.Tests.ReadWorkspaceTest(ctx, tx, args.TestID, token.WorkspaceID)
	if err != nil {
		return nil, err
	}
	d, err := s.deps.Tests.ReadDraftState(ctx, tx, args.TestID)
	if err != nil {
		return nil, err
	}
	sessionStatus, contextRevision, err := s.deps.Tests.ReadEditingStatus(ctx, tx, args.TestID, d.EditingSessionID)
	if err != nil {
		return nil, err
	}
	var plan any
	if test.Kind == "usecase" {
		item, e := s.deps.Plans.ReadPlan(ctx, tx, args.TestID, d.EditingSessionID, false)
		if e != nil && !errors.Is(e, core.ErrNotFound) {
			return nil, e
		}
		if e == nil {
			plan = map[string]any{"id": item.ID, "revision": item.Revision, "baseRevision": item.BaseRevision, "contextRevision": item.ContextRevision, "status": item.Status, "stages": item.Stages, "validationRunId": item.ValidationRunID}
		}
	}
	var validation any
	if d.ValidationRunID != nil {
		status, err := s.deps.Runs.DraftValidationStatus(ctx, tx, *d.ValidationRunID, args.TestID, d.Revision)
		if err != nil {
			return nil, err
		}
		validation = map[string]any{"runId": *d.ValidationRunID, "status": status}
	}
	result := map[string]any{
		"test":           map[string]any{"id": test.ID, "kind": test.Kind, "slug": test.Slug, "name": test.Name, "description": test.Description},
		"draft":          map[string]any{"revision": d.Revision, "script": d.Script, "scriptOrigin": d.ScriptOrigin, "module": d.Module, "stages": d.Stages},
		"editingSession": map[string]any{"id": d.EditingSessionID, "status": sessionStatus, "contextRevision": contextRevision},
		"plan":           plan, "validation": validation,
	}
	return result, tx.Commit()
}

func (s *Service) interactiveValidationRequest(ctx context.Context, token core.AgentToken, canonical []byte) (any, error) {
	var args struct {
		RequestID, TestID, EditingSessionID string
		Revision                            int
	}
	if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.RequestID) || !core.ValidID(args.TestID) || !core.ValidID(args.EditingSessionID) || args.Revision < 1 {
		return nil, core.ErrInvalid
	}
	op := interactiveOp("validation_request", args.RequestID, canonical)
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := s.deps.Workspaces.LockWorkStatus(ctx, tx, token.WorkspaceID); err != nil {
		return nil, err
	}
	if prior, e := s.store.priorInteractiveOperation(ctx, tx, token, op); e != nil {
		return nil, e
	} else if prior != nil {
		if err = s.deps.Tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
			return nil, err
		}
		if err = s.deps.Workspaces.RequireConfirmedScope(ctx, tx, token.WorkspaceID); err != nil {
			return nil, err
		}
		if err = s.checkInteractiveValidationReplay(ctx, tx, token, prior); err != nil {
			return nil, err
		}
		return prior, tx.Commit()
	}
	if err := s.deps.Tests.RequireTestOwner(ctx, tx, args.TestID, token.WorkspaceID); err != nil {
		return nil, err
	}
	d, session, err := s.deps.Tests.RequireEditingDraft(ctx, tx, args.TestID, args.EditingSessionID)
	if err != nil {
		return nil, err
	}
	if err = s.deps.Tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
		return nil, err
	}
	if prior, e := s.store.priorInteractiveOperation(ctx, tx, token, op); e != nil {
		return nil, e
	} else if prior != nil {
		if err = s.deps.Workspaces.RequireConfirmedScope(ctx, tx, token.WorkspaceID); err != nil {
			return nil, err
		}
		if err = s.checkInteractiveValidationReplay(ctx, tx, token, prior); err != nil {
			return nil, err
		}
		return prior, tx.Commit()
	}
	if err = s.deps.Workspaces.RequireConfirmedScope(ctx, tx, token.WorkspaceID); err != nil {
		return nil, err
	}
	if session.WorkspaceID != token.WorkspaceID || d.Revision != args.Revision || d.ScriptOrigin != "ai" {
		return nil, core.ErrConflict
	}
	kind, err := s.deps.Tests.TestKind(ctx, tx, args.TestID)
	if err != nil {
		return nil, err
	}
	if kind != "module" && kind != "usecase" {
		return nil, core.ErrConflict
	}
	if kind == "usecase" {
		plan, e := s.deps.Plans.ReadPlan(ctx, tx, args.TestID, args.EditingSessionID, true)
		if errors.Is(e, core.ErrNotFound) || (e == nil && (plan.Status == "draft" || plan.Status == "stopped")) {
			return map[string]any{"state": "awaiting_human_plan_confirmation", "runId": nil}, tx.Commit()
		}
		if e != nil {
			return nil, e
		}
		if plan.ValidationRunID == nil {
			return map[string]any{"state": "awaiting_compose", "runId": nil}, tx.Commit()
		}
		if plan.BaseRevision != d.Revision {
			return nil, core.ErrConflict
		}
		result := map[string]any{"state": "queued", "runId": *plan.ValidationRunID}
		if err = s.store.saveInteractiveOperation(ctx, tx, token, op, result); err != nil {
			return nil, err
		}
		return result, tx.Commit()
	}
	if strings.TrimSpace(d.Script) == "" || d.Module == nil {
		return nil, core.ErrConflict
	}
	if d.ValidationRunID == nil {
		pending, err := s.deps.Plans.ModuleValidationPending(ctx, tx, args.TestID, args.Revision)
		if err != nil {
			return nil, err
		}
		if pending {
			return map[string]any{"state": "awaiting_reclaim", "runId": nil}, tx.Commit()
		}
		runID, e := s.deps.Runs.EnqueueValidation(core.WithAgentToken(ctx, token), tx, d)
		if e != nil {
			return nil, e
		}
		d.ValidationRunID = &runID
		if err = s.deps.Plans.ResolveModuleValidation(ctx, tx, args.TestID, args.Revision, runID); err != nil {
			return nil, err
		}
	}
	result := map[string]any{"state": "queued", "runId": *d.ValidationRunID}
	if err = s.store.saveInteractiveOperation(ctx, tx, token, op, result); err != nil {
		return nil, err
	}
	return result, tx.Commit()
}

func (s *Service) checkInteractiveValidationReplay(ctx context.Context, tx *sql.Tx, token core.AgentToken, prior json.RawMessage) error {
	var saved struct {
		RunID string `json:"runId"`
	}
	if json.Unmarshal(prior, &saved) != nil || !core.ValidID(saved.RunID) {
		return core.ErrInvalid
	}
	return s.deps.Runs.CheckValidationReplay(ctx, tx, saved.RunID, token.WorkspaceID)
}

func (s *Service) interactiveValidationReport(ctx context.Context, token core.AgentToken, canonical []byte) (any, error) {
	var args struct {
		TestID   string `json:"testId"`
		Revision int    `json:"revision"`
		RunID    string `json:"runId"`
	}
	if json.Unmarshal(canonical, &args) != nil || !core.ValidID(args.TestID) || !core.ValidID(args.RunID) || args.Revision < 1 {
		return nil, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	status, attempt, err := s.deps.Runs.CurrentDraftValidation(ctx, tx, args.RunID, args.TestID, args.Revision, token.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var report any
	if core.Terminal(status) && attempt != "" {
		data, e := s.deps.Runs.ReadArtifactBytes(ctx, tx, args.RunID, attempt, "results.json", 1<<20)
		if e == nil {
			var body struct {
				Stats  *author.ValidationStats `json:"stats"`
				Errors []json.RawMessage       `json:"errors"`
			}
			if json.Unmarshal(data, &body) == nil && body.Stats != nil {
				report = map[string]any{"stats": body.Stats, "errorCount": len(body.Errors), "reportsReady": true}
			}
		}
	}
	result := map[string]any{"runId": args.RunID, "revision": args.Revision, "status": status, "report": report}
	return result, tx.Commit()
}

func (s *Service) callMCPInteractive(ctx context.Context, tool toolregistry.ToolDefinition, token core.AgentToken, canonical []byte) *sdk.CallToolResult {
	var result any
	var err error
	switch tool.Name {
	case "draft_create":
		result, err = s.interactiveDraftCreate(ctx, token, canonical)
	case "draft_get":
		result, err = s.interactiveDraftGet(ctx, token, canonical)
	case "author_start":
		result, err = s.interactiveAuthorStart(ctx, token, canonical)
	case "validation_request":
		result, err = s.interactiveValidationRequest(ctx, token, canonical)
	case "validation_report":
		result, err = s.interactiveValidationReport(ctx, token, canonical)
	default:
		return mcpToolError()
	}
	if err != nil {
		if tool.Name == "author_start" && errors.Is(err, core.ErrSkillUnavailable) {
			return mcpErrorCode("skill_unavailable")
		}
		if code := workspacedomain.ErrorCode(err); code != "" {
			return mcpErrorCode(code)
		}
		if code := author.AuthorIntentErrorCode(err); code != "" {
			if state, ok := ctx.Value(mcpAuditStateKey{}).(*mcpAuditState); ok {
				state.failed = true
			}
			return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: code}}}
		}
		return mcpToolError()
	}
	if (tool.Name == "author_start" || tool.Name == "validation_request") && s.deps.Runtime != nil {
		s.deps.Runtime.Wake()
	}
	return mcpBrowserResult(result, tool.Limits.MaxOutputBytes)
}
