package author

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func PlatformServerTool(name string) bool {
	switch name {
	case "catalog_search", "catalog_next_page", "catalog_get", "read_module_draft", "read_usecase_draft", "read_plan", "propose_plan":
		return true
	}
	return CustomReportTool(name)
}

func CustomReportTool(name string) bool {
	return name == "propose_custom_report" || name == "request_custom_report_preview" || name == "read_custom_report_preview"
}

// Scope and authorization are checked before the persisted retry result. Run
// locking serializes proposals and cancellation, while the callback checks epoch.
func (p *Service[R]) HarnessPlatform(ctx context.Context, manager, run, attempt string, request HarnessToolRequest, registry *toolregistry.ToolRegistry, authorized func() bool) (any, error) {
	return p.harnessPlatform(ctx, run, attempt, request, registry, manager, nil, nil, authorized)
}

func (p *Service[R]) HarnessPlatformExternal(ctx context.Context, token core.AgentToken, claim ExternalClaim, request HarnessToolRequest, registry *toolregistry.ToolRegistry) (any, error) {
	return p.harnessPlatform(ctx, claim.RunID, claim.AttemptID, request, registry, "", &token, &claim, nil)
}

// Both authorities use the same platform candidate and retry transaction.
// The external path locks its Token and claim before the Run, matching submit.
func (p *Service[R]) harnessPlatform(ctx context.Context, run, attempt string, request HarnessToolRequest, registry *toolregistry.ToolRegistry, manager string, token *core.AgentToken, claim *ExternalClaim, authorized func() bool) (any, error) {
	if !PlatformServerTool(request.Name) || !core.ValidID(request.CallID) || (token == nil && authorized == nil) {
		return nil, core.ErrInvalid
	}
	tool, ok := registry.Tool(request.Name)
	if !ok || tool.Side != "server" {
		return nil, core.ErrInvalid
	}
	canonical, err := toolregistry.ValidateArguments(tool, request.Arguments)
	if err != nil {
		return nil, err
	}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var workspace, test, session, kind string
	var raw []byte
	if err = readHarnessInput(ctx, tx, run).Scan(&workspace, &test, &session, &kind, &raw); err != nil {
		return nil, ErrHistoryUnavailable
	}
	var input AuthorInput
	if kind != "author" || json.Unmarshal(raw, &input) != nil || input.EditingSessionID != session || ValidateToolSnapshot(input, registry, request.Name) != nil {
		return nil, ErrHistoryUnavailable
	}
	draft, editing, err := testcase.RequireEditingDraft(ctx, tx, test, session, testcase.ExistingWorkspaceWork)
	if err != nil {
		return nil, ErrHistoryUnavailable
	}
	if editing.WorkspaceID != workspace || editing.ConversationID != input.ConversationID || draft.Revision != input.BaseRevision || editing.ContextRevision != input.ContextRevision {
		return nil, ErrHistoryUnavailable
	}
	var testKind string
	if err = readHarnessTestKind(ctx, tx, test).Scan(&testKind); err != nil {
		return nil, err
	}
	if ValidateAuthorPlatform(input, testKind) != nil {
		return nil, ErrHistoryUnavailable
	}
	if CustomReportTool(request.Name) {
		if testKind != "test" || input.SkillID != "test-author" || input.CustomReport == nil || !input.CustomReport.BehaviorConfirmed ||
			input.CustomReport.Decision != ReportConfigure || input.CustomReport.DraftRevision != draft.Revision {
			return nil, ErrHistoryUnavailable
		}
	} else if input.SkillID != "module-authoring" && input.SkillID != "usecase-planner" {
		return nil, ErrHistoryUnavailable
	}
	if token != nil {
		current, e := p.LockExternalClaim(ctx, tx, *token, claim.RunID, claim.AttemptID, claim.LeaseID)
		if e != nil || current.WorkspaceID != workspace || p.ExternalLive(ctx, tx, current) != nil {
			return nil, ErrHistoryUnavailable
		}
	}
	var assigned, currentAttempt sql.NullString
	var status, engine string
	var released bool
	if err = lockPlatformRun(ctx, tx, run).Scan(&assigned, &currentAttempt, &status, &released, &engine); err != nil {
		return nil, err
	}
	validAuthority := token != nil && engine == "external" && !assigned.Valid && status == "running"
	if token == nil {
		validAuthority = engine == "builtin" && assigned.String == manager && authorized()
	}
	if !validAuthority || currentAttempt.String != attempt || (token == nil && released) || (status != "running" && status != "dispatched") {
		return nil, ErrHistoryUnavailable
	}
	var dispatch *corgi.Dispatch
	if token == nil {
		dispatch, err = p.gateway.Callback(ctx, tx, run, attempt, manager)
		if err != nil {
			return nil, err
		}
	}
	// Plan-owned Module runs cannot outlive or escape their exact Stage binding.
	if input.Platform != nil && input.Platform.PlanID != nil {
		if err := p.plans.CheckBinding(ctx, tx, input, test, session, run); err != nil {
			return nil, err
		}
	}
	var nextArgs []byte
	if request.Name == "catalog_next_page" {
		var args struct {
			Cursor string `json:"cursor"`
			Limit  int    `json:"limit"`
		}
		if json.Unmarshal(canonical, &args) != nil {
			return nil, core.ErrInvalid
		}
		b, e := base64.RawURLEncoding.DecodeString(args.Cursor)
		var cursor catalogToolCursor
		if e != nil || json.Unmarshal(b, &cursor) != nil || cursor.Workspace != workspace || !core.ValidID(cursor.After) {
			return nil, core.ErrInvalid
		}
		// Only catalog_search/catalog_next_page produce top-level nextCursor in this table.
		// History pages use harness_history_calls, so no migration or tool-name column is needed.
		var issued bool
		if err = platformCursorIssued(ctx, tx, run, attempt, args.Cursor).Scan(&issued); err != nil {
			return nil, err
		}
		if !issued {
			return nil, ErrHistoryUnavailable
		}
		nextArgs, _ = json.Marshal(map[string]any{"query": cursor.Query, "limit": args.Limit, "cursor": args.Cursor})
	}
	Hash := core.ScriptHash(request.Name + "\n" + string(canonical))
	var priorHash string
	var result json.RawMessage
	err = readPlatformReceipt(ctx, tx, run, attempt, request.CallID).Scan(&priorHash, &result)
	if err == nil {
		if priorHash != Hash || (token == nil && !authorized()) {
			return nil, ErrHistoryUnavailable
		}
		if err := p.gateway.AuthorizeTool(ctx, tx, dispatch, request.CallID, request.Name, core.ScriptHash(string(canonical)), true); err != nil {
			return nil, err
		}
		return result, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var calls int
	if err = countPlatformCalls(ctx, tx, run, attempt).Scan(&calls); err != nil {
		return nil, err
	}
	if calls >= input.Budget.MaxToolCalls {
		return nil, ErrHistoryUnavailable
	}
	if err := p.gateway.AuthorizeTool(ctx, tx, dispatch, request.CallID, request.Name, core.ScriptHash(string(canonical)), false); err != nil {
		return nil, err
	}
	var output any
	switch request.Name {
	case "propose_custom_report", "request_custom_report_preview", "read_custom_report_preview":
		output, err = p.reports.ApplyTool(ctx, tx, draft, input.CustomReport, run, request.Name, canonical)
		if err != nil {
			return nil, err
		}
	case "read_module_draft":
		if testKind != "module" {
			return nil, ErrHistoryUnavailable
		}
		module := draft.Module
		if module == nil {
			module = input.Platform.Module
		}
		output = map[string]any{"testId": test, "editingSessionId": session, "revision": draft.Revision, "script": draft.Script, "module": module}
	case "read_usecase_draft":
		if testKind != "usecase" {
			return nil, ErrHistoryUnavailable
		}
		stages := draft.Stages
		if stages == nil {
			stages = []testcase.Stage{}
		}
		output = map[string]any{"testId": test, "editingSessionId": session, "revision": draft.Revision, "script": draft.Script, "stages": stages}
	case "read_plan", "propose_plan":
		if testKind != "usecase" {
			return nil, ErrHistoryUnavailable
		}
		if request.Name == "read_plan" {
			output, err = p.plans.ReadForTool(ctx, tx, test, session)
			if err != nil {
				return nil, err
			}
		} else {
			// Only Catalog pages carry both keys, including successful empty searches.
			var searched bool
			if err = priorCatalogSearch(ctx, tx, run, attempt).Scan(&searched); err != nil {
				return nil, err
			}
			if !searched {
				return nil, core.ErrInvalid
			}
			output, err = p.plans.Propose(ctx, tx, input, workspace, run, attempt, session, canonical)
			if err != nil {
				return nil, err
			}
		}
	case "catalog_get":
		var args struct {
			ModuleVersionID string `json:"moduleVersionId"`
		}
		json.Unmarshal(canonical, &args)
		var id, version, script, origin string
		var module json.RawMessage
		if err = readCatalogModule(ctx, tx, args.ModuleVersionID, workspace).Scan(&id, &version, &script, &origin, &module); err != nil {
			return nil, ErrHistoryUnavailable
		}
		output = map[string]any{"testId": id, "versionId": version, "script": script, "scriptOrigin": origin, "module": module}
	case "catalog_next_page":
		output, err = SearchToolCatalog(ctx, tx, workspace, nextArgs)
		if err != nil {
			return nil, err
		}
	case "catalog_search":
		output, err = SearchToolCatalog(ctx, tx, workspace, canonical)
		if err != nil {
			return nil, err
		}
	}
	result, err = json.Marshal(output)
	if err != nil || len(result) > tool.Limits.MaxOutputBytes {
		return nil, ErrHistoryUnavailable
	}
	if _, err = insertPlatformReceipt(ctx, tx, run, attempt, request.CallID, Hash, string(result)); err != nil {
		return nil, err
	}
	if token == nil && !authorized() {
		return nil, ErrHistoryUnavailable
	}
	return result, tx.Commit()
}

type catalogToolCursor struct{ Workspace, Query, After string }

func SearchToolCatalog(ctx context.Context, tx *sql.Tx, workspace string, raw []byte) (any, error) {
	var args struct {
		Query  string  `json:"query"`
		Limit  int     `json:"limit"`
		Cursor *string `json:"cursor"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return nil, core.ErrInvalid
	}
	after := "00000000-0000-0000-0000-000000000000"
	if args.Cursor != nil {
		b, e := base64.RawURLEncoding.DecodeString(*args.Cursor)
		var c catalogToolCursor
		if e != nil || json.Unmarshal(b, &c) != nil || c.Workspace != workspace || c.Query != args.Query || !core.ValidID(c.After) {
			return nil, core.ErrInvalid
		}
		after = c.After
	}
	rows, err := queryCatalogModules(ctx, tx, workspace, after, args.Query, args.Limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	var next *string
	for rows.Next() {
		var id, version, name string
		var module json.RawMessage
		if err = rows.Scan(&id, &version, &name, &module); err != nil {
			return nil, err
		}
		if len(items) == args.Limit {
			b, _ := json.Marshal(catalogToolCursor{workspace, args.Query, after})
			c := base64.RawURLEncoding.EncodeToString(b)
			next = &c
			break
		}
		items = append(items, map[string]any{"testId": id, "versionId": version, "name": name, "module": module})
		after = id
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "nextCursor": next}, nil
}
