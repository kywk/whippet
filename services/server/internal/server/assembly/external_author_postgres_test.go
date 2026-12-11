//go:build integration

package assembly

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestGatewayExternalClaimRecoversReservationWithNewRequestID(t *testing.T) {
	for _, crash := range []string{"after_reservation", "after_remote_claim", "after_heartbeat_recovery"} {
		t.Run(crash, func(t *testing.T) {
			p, ctx := workspaceTestDB(t)
			ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

			const project, node, taskID = "whippet-fixture", "external", "task-external-fixture"
			assignment := agentgateway.Assignment{
				ModelRoute: "external", ExpiresAt: time.Now().Add(time.Minute),
				Lease: agentgateway.Lease{AttemptID: "attempt-external-fixture", Version: 1}, TaskID: taskID, ProjectID: project,
			}
			customized := crash == "after_heartbeat_recovery"
			if customized {
				assignment.Harness = "Use the synthetic QA workflow."
				assignment.DomainInstructions = "Use fixture terminology."
				assignment.Skills = []string{"test-author", "playwright-authoring", "usecase-healer"}
				assignment.Tools = []string{"read_draft", "catalog_get"}
			}
			var mu sync.Mutex
			var claimKeys []string
			var grant agentgateway.ToolGrant
			submits := 0
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				var inventory []agentgateway.Assignment
				if len(claimKeys) > 1 || len(claimKeys) > 0 && crash != "after_remote_claim" {
					inventory = []agentgateway.Assignment{assignment}
				}
				if gatewayFixtureSession(t, w, r, node, "worker", "external", inventory, nil) {
					return
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/targets":
					gatewayFixtureTargets(w, fixtureExternalAgent)
				case "POST /v1/tasks":
					var in agentgateway.Submission
					if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					submits++
					assignment.WorkspaceID, assignment.AgentID, assignment.Capability, assignment.Input = fixtureCorgiWorkspace, in.Target.ID, corgi.ExternalCapability, in.Input
					assignment.UserID = r.Header.Get("X-Gateway-User-ID")
					writeJSON(w, http.StatusAccepted, map[string]string{"task_id": taskID})
				case "POST /v1/nodes/" + node + "/claim":
					var in map[string]string
					if json.NewDecoder(r.Body).Decode(&in) != nil || in["task_id"] != taskID {
						t.Error("expected a directed claim for the reserved task")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					claimKeys = append(claimKeys, in["request_id"])
					if crash != "after_reservation" && len(claimKeys) == 1 {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					writeJSON(w, http.StatusOK, map[string]any{"assignment": assignment})
				case "POST /v1/nodes/" + node + "/attempts/attempt-external-fixture/tool-grants":
					var in struct {
						ToolID string `json:"tool_id"`
					}
					if json.NewDecoder(r.Body).Decode(&in) != nil || in.ToolID != "read_draft" {
						t.Error("the company approval and Whippet tool policy were not intersected")
					}
					grant = agentgateway.ToolGrant{ID: "grant-fixture", ProjectID: project, WorkspaceID: assignment.WorkspaceID, UserID: assignment.UserID,
						TaskID: taskID, AttemptID: assignment.AttemptID, ToolID: in.ToolID, ExpiresAt: time.Now().Add(time.Minute)}
					writeJSON(w, http.StatusOK, grant)
				case "POST /v1/tool-grants/grant-fixture/consume":
					writeJSON(w, http.StatusOK, grant)
				default:
					t.Errorf("unexpected Gateway path %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(gateway.Close)
			config := corgi.AgentGatewayConfig{
				URL: gateway.URL, NodeID: "managed", NodeToken: "managed-fixture",
				ManagerID: "managed", ModelIDs: []string{"test-model"}, ExternalNodeID: node, ExternalNodeToken: "external-fixture", ExternalProviderID: "fixture-provider", ExternalModelID: "fixture-external-model",
			}
			if err := p.Corgi.Configure(config); err != nil {
				t.Fatal(err)
			}
			var run rundomain.Run
			if customized {
				workspace, userCtx := gatewayFixtureAuthorWorkspace(t, p, ctx, "external")
				item, err := p.TestcaseService.CreateTest(ctx, workspace.ID, "Company test", "")
				if err != nil {
					t.Fatal(err)
				}
				session, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
				if err != nil {
					t.Fatal(err)
				}
				submission, err := p.AuthorService.CreateAuthor(userCtx, item.ID, session.ID, "請驗證合成測試頁的標題。", session.Draft.Revision)
				if err != nil {
					t.Fatal(err)
				}
				run = submission.Run
			} else {
				run = queueGatewayFixtureAuthor(t, p, ctx, "external")
			}
			token, secret, err := p.AccessService.CreateAgentToken(ctx, run.WorkspaceID, "external agent")
			if err != nil {
				t.Fatal(err)
			}
			_, otherSecret, err := p.AccessService.CreateAgentToken(ctx, run.WorkspaceID, "other agent")
			if err != nil {
				t.Fatal(err)
			}
			call := func(store *services, bearer, tool string, args any, wantError bool) json.RawMessage {
				t.Helper()
				log := slog.New(slog.NewTextHandler(io.Discard, nil))
				handler := newFixtureAPI(store, nil, nil, core.NewID(), log).WithAdminAccess(core.NewID(), "https://whippet.test").Handler(nil)
				body := core.JSONText(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
					"params": map[string]any{"name": tool, "arguments": args}})
				req := httptest.NewRequest(http.MethodPost, "https://whippet.test/mcp", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				req.Header.Set("Authorization", "Bearer "+bearer)
				out := httptest.NewRecorder()
				handler.ServeHTTP(out, req)
				var response struct {
					Result *struct {
						IsError bool            `json:"isError"`
						Data    json.RawMessage `json:"structuredContent"`
					} `json:"result"`
				}
				if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &response) != nil || response.Result == nil || response.Result.IsError != wantError {
					t.Fatalf("unexpected MCP %s response: HTTP %d %s", tool, out.Code, out.Body)
				}
				return response.Result.Data
			}
			claim := func(store *services, bearer, requestID string, wantError bool) *author.ExternalTask {
				t.Helper()
				raw := call(store, bearer, "task_claim", map[string]string{"requestId": requestID}, wantError)
				var data struct{ Task *author.ExternalTask }
				if !wantError && json.Unmarshal(raw, &data) != nil {
					t.Fatal("invalid claim result")
				}
				return data.Task
			}

			originalID := core.NewID()
			if crash != "after_reservation" {
				claim(p, secret, originalID, true)
			} else {
				// Stop at the transaction boundary before Whippet can call Gateway.
				tx, err := p.DB.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if err := corgi.ReserveExternal(ctx, tx, run.ID, token.ID, originalID); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			restarted := (&services{DB: p.DB, Nodes: newFixtureNodeService(p), AuthorIntent: p.AuthorIntent}).WithRun(nil).WithTestcase().WithAccess(p.AccessService, p.accessRoles, p.accessTokens, p.accessAudits).WithWorkspace(workspacedomain.Config{Secrets: p.WorkspaceService.SecretVault()}).WithCorgi().WithBrowser().WithPlan().WithAuthor()
			if err := restarted.Corgi.Configure(config); err != nil {
				t.Fatal(err)
			}
			if err := restarted.AuthorService.RecoverExternalClaims(ctx); err != nil {
				t.Fatal(err)
			}
			startGatewayFixtureSession(t, restarted, ctx, true)
			if crash == "after_heartbeat_recovery" {
				waitGatewayFixture(t, func() bool {
					current, err := p.RunService.Run(ctx, run.ID)
					return err == nil && current.Status == "running"
				})
			}
			if claim(restarted, otherSecret, originalID, false) != nil {
				t.Fatal("another token recovered the reservation")
			}
			retryID := core.NewID()
			task := claim(restarted, secret, retryID, false)
			if task == nil || task.RunID != run.ID || task.AttemptID == "" || task.LeaseID == "" || task.State != "active" {
				t.Fatal("fresh request ID did not recover the reserved task")
			}
			for _, requestID := range []string{originalID, retryID} {
				if replay := claim(restarted, secret, requestID, false); replay == nil || replay.RunID != task.RunID || replay.AttemptID != task.AttemptID ||
					replay.LeaseID != task.LeaseID || !reflect.DeepEqual(replay.ContextBundle, task.ContextBundle) {
					t.Fatal("claim replay returned a different Run, attempt, lease or snapshot")
				}
			}
			claim(restarted, secret, core.NewID(), true)
			if customized {
				bundle := task.ContextBundle
				pins, company := bundle.Author.Skills, bundle.Author.CompanyAgent
				if company == nil || company.ID != fixtureExternalAgent || company.Harness != assignment.Harness || company.DomainInstructions != assignment.DomainInstructions ||
					len(pins) != 3 || pins[2].ID != "usecase-healer" || core.ScriptHash(bundle.SkillContents["usecase-healer"].Main) != pins[2].SHA256 ||
					bundle.Author.SkillFiles != nil || !slices.Equal(bundle.Author.AllowedTools, []string{"read_draft"}) || len(bundle.ToolDefinitions) != 1 {
					t.Fatal("MCP did not return the effective company snapshot and tool subset")
				}
				args := map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID}
				call(restarted, secret, "task_heartbeat", args, false)
				call(restarted, otherSecret, "task_heartbeat", args, true)
				args["callId"], args["name"], args["arguments"] = core.NewID(), "read_draft", map[string]any{}
				call(restarted, secret, "task_tool_call", args, false)
				args["callId"], args["name"] = core.NewID(), "read_author_snapshot"
				call(restarted, secret, "task_tool_call", args, true)
				mu.Lock()
				assignment.DomainInstructions = "Unexpected changed source."
				mu.Unlock()
				waitGatewayFixture(t, func() bool {
					current, err := p.RunService.Run(ctx, run.ID)
					return err == nil && current.Status == "cancelling" && current.Error == "gateway_assignment_changed"
				})
				claim(restarted, secret, retryID, true)
			} else if task.ContextBundle.Author.CompanyAgent != nil || task.ContextBundle.SkillContents != nil {
				t.Fatal("legacy assignment unexpectedly has company settings")
			}
			var localClaims int
			if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM external_author_claims WHERE token_id=$1`, token.ID).Scan(&localClaims); err != nil || localClaims != 1 {
				t.Fatalf("want one local claim, got %d (%v)", localClaims, err)
			}
			mu.Lock()
			defer mu.Unlock()
			wantCalls := 1
			if crash == "after_remote_claim" {
				wantCalls++
			}
			if submits != 1 || len(claimKeys) != wantCalls {
				t.Fatalf("unexpected Gateway submissions/claims: %d/%d", submits, len(claimKeys))
			}
			wantKey := core.ScriptHash(token.ID + "\n" + originalID + "\n" + taskID)
			for _, key := range claimKeys {
				if key != wantKey {
					t.Fatal("Gateway claim changed the reserved request key")
				}
			}
		})
	}
}

func TestM11ExternalSummaryTagSuggestions(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	manualSeedVersions(t, p, ctx)
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	h := m7DBHarness{t, p, ctx, files}
	const testID = "10000000-0000-4000-8000-000000000001"
	item, err := p.TestcaseService.Test(ctx, testID)
	if err != nil {
		t.Fatal(err)
	}
	w, err := p.WorkspaceService.Workspace(ctx, item.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if err = configureTestAuthorTarget(t, p, ctx, w.ID, "external"); err != nil {
		t.Fatal(err)
	}
	s, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "m7-test", 1); err != nil {
		t.Fatal(err)
	}
	v, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, item.ID, s.ID, s.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	validation := h.claim(v.ID)
	h.upload(validation, "report.html", "<!doctype html><h1>passed</h1>")
	h.upload(validation, "results.json", `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":12},"errors":[]}`)
	h.complete(validation, "succeeded")
	h.release()
	run, err := p.AuthorService.CreateSummary(ctx, item.ID, s.ID, s.Draft.Revision, v.ID)
	if err != nil || run.AuthorEngine != "external" {
		t.Fatalf("external summary not queued: %+v %v", run, err)
	}
	_, secret, err := p.AccessService.CreateAgentToken(ctx, w.ID, "summary agent")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := newFixtureAPI(p, files, nil, core.NewID(), log).WithAdminAccess(core.NewID(), "https://whippet.test").Handler(nil)
	call := func(name string, args any, rejected bool) json.RawMessage {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "https://whippet.test/mcp",
			strings.NewReader(core.JSONText(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+secret)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		var response struct {
			Result struct {
				IsError bool            `json:"isError"`
				Data    json.RawMessage `json:"structuredContent"`
			} `json:"result"`
		}
		if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &response) != nil || response.Result.IsError != rejected {
			t.Fatalf("unexpected MCP %s response: HTTP %d %s", name, out.Code, out.Body)
		}
		return response.Result.Data
	}
	var claim struct{ Task author.ExternalTask }
	if err = json.Unmarshal(call("task_claim", map[string]string{"requestId": core.NewID()}, false), &claim); err != nil ||
		claim.Task.RunID != run.ID || len(claim.Task.ContextBundle.Author.AllowedTools) != 0 ||
		!strings.Contains(claim.Task.ContextBundle.Instructions, "suggestedTags") {
		t.Fatalf("wrong summary claim context: %v", err)
	}
	task := claim.Task
	output := map[string]any{"message": "完成", "description": "驗證頁面", "backgroundSummary": "本機頁面", "suggestedTags": []string{"兩 個"}}
	args := map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID, "submitId": core.NewID(), "output": output}
	call("task_submit", args, true)
	output["suggestedTags"] = []string{"介面", "回歸"}
	args["submitId"] = core.NewID()
	result := call("task_submit", args, false)
	if !bytes.Contains(result, []byte(`"state":"submitted"`)) {
		t.Fatalf("summary not submitted: %s", result)
	}
	view, err := p.TestcaseService.EditingSession(ctx, item.ID, s.ID)
	if err != nil || view == nil || view.Summary == nil || !view.Summary.ValidForCurrentDraft ||
		strings.Join(view.Summary.SuggestedTags, ",") != "介面,回歸" {
		t.Fatalf("external tag suggestions not saved: %+v %v", view, err)
	}
}

func TestM11ExternalAuthorClaimAndImmutableSnapshot(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "external author")
	if err != nil {
		t.Fatal(err)
	}
	if err = configureTestAuthorTarget(t, p, ctx, w.ID, "external"); err != nil {
		t.Fatal(err)
	}
	test, err := p.TestcaseService.CreateTest(ctx, w.ID, "external test", "")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := p.AuthorService.CreateAuthor(ctx, test.ID, session.ID, "寫一個測試", session.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if sub.Run.AuthorEngine != "external" {
		t.Fatalf("author engine was not snapshotted: %q", sub.Run.AuthorEngine)
	}
	if err = p.Nodes.RegisterManager(ctx, "m11-external-manager", 1); err != nil {
		t.Fatal(err)
	}
	managerTask, err := claimFixtureAssignment(ctx, p, "m11-external-manager", 1)
	if err != nil || managerTask != nil {
		t.Fatalf("Manager stole external Run: %+v %v", managerTask, err)
	}
	token, _, err := p.AccessService.CreateAgentToken(ctx, w.ID, "external")
	if err != nil {
		t.Fatal(err)
	}
	task, err := p.AuthorService.ClaimExternalAuthor(ctx, token, core.NewID())
	if err != nil || task == nil || task.RunID != sub.Run.ID || task.ContextBundle.Author.SkillID != "test-author" {
		t.Fatalf("external claim: %+v %v", task, err)
	}
	var hasPacket bool
	if err := p.DB.QueryRowContext(ctx, `SELECT author_payload ? 'skillFiles' FROM runs WHERE id=$1`, sub.Run.ID).Scan(&hasPacket); err != nil || !hasPacket {
		t.Fatal("persisted author skill packet missing", err)
	}
	if task.ContextBundle.Author.SkillFiles != nil || strings.Contains(core.JSONText(task), `"skillFiles":`) {
		t.Fatal("raw skill packet disclosed to external task")
	}
	assertExternalTaskTestID(t, *task, &test.ID)
	assertExternalTaskToolDefinitions(t, *task)
	for _, name := range task.ContextBundle.Author.AllowedTools {
		if name == "update_draft" || name == "request_validation" {
			t.Fatalf("unwired tool disclosed: %s", name)
		}
	}
	other, _, err := p.AccessService.CreateAgentToken(ctx, w.ID, "other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.AuthorService.HeartbeatExternalAuthor(ctx, other, task.RunID, task.AttemptID, task.LeaseID); err == nil {
		t.Fatal("other token heartbeat accepted")
	}
	if _, err = p.AuthorService.HeartbeatExternalAuthor(ctx, token, task.RunID, task.AttemptID, task.LeaseID); err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE external_author_claims SET expires_at=now()-interval '1 second' WHERE run_id=$1`, task.RunID); err != nil {
		t.Fatal(err)
	}
	if err = p.AuthorService.ExpireExternalClaims(ctx); err != nil {
		t.Fatal(err)
	}
	if err := fixtureCorgiController(p, false).reconcile(ctx, task.RunID); err != nil {
		t.Fatal(err)
	}
	run, err := p.RunService.Run(ctx, task.RunID)
	if err != nil || run.Status != "timed_out" {
		t.Fatalf("expired run: %+v %v", run, err)
	}
	if _, err = p.AuthorService.HeartbeatExternalAuthor(ctx, token, task.RunID, task.AttemptID, task.LeaseID); err == nil {
		t.Fatal("expired heartbeat accepted")
	}
	for _, column := range []string{"editing_session_id", "workspace_id", "workspace_context"} {
		var query string
		switch column {
		case "editing_session_id":
			query = `UPDATE runs SET editing_session_id=NULL WHERE id=$1`
		case "workspace_id":
			query = `UPDATE runs SET workspace_id=$2 WHERE id=$1`
		case "workspace_context":
			query = `UPDATE runs SET workspace_context='{}'::jsonb WHERE id=$1`
		}
		var e error
		if column == "workspace_id" {
			otherWorkspace, ce := managedAuthorTestWorkspace(t, ctx, p, "other")
			if ce != nil {
				t.Fatal(ce)
			}
			_, e = p.DB.ExecContext(ctx, query, task.RunID, otherWorkspace.ID)
		} else {
			_, e = p.DB.ExecContext(ctx, query, task.RunID)
		}
		if e == nil || !strings.Contains(e.Error(), "run snapshot cannot be changed") {
			t.Fatalf("immutable %s was not guarded: %v", column, e)
		}
	}
}

func TestM11ExternalWorkspaceTaskHasNullTestID(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "external workspace author")
	if err != nil {
		t.Fatal(err)
	}
	err = configureTestAuthorTarget(t, p, ctx, w.ID, "external")
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.WorkspaceService.WorkspaceConversation(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "請整理設定", w.Revision, c.ContextRevision); err != nil {
		t.Fatal(err)
	}
	token, _, err := p.AccessService.CreateAgentToken(ctx, w.ID, "workspace author")
	if err != nil {
		t.Fatal(err)
	}
	task, err := p.AuthorService.ClaimExternalAuthor(ctx, token, core.NewID())
	if err != nil || task == nil || task.ContextBundle.Author.SkillID != "workspace-author" {
		t.Fatalf("workspace claim: %+v %v", task, err)
	}
	assertExternalTaskTestID(t, *task, nil)
	assertExternalTaskToolDefinitions(t, *task)
	if !strings.Contains(core.JSONText(task.ContextBundle.Author), `"workspaceProposal":null`) {
		t.Fatal("first Workspace claim omitted the prior proposal field")
	}
	config := workspaceConfigFixture()
	config.LoginRoles = nil
	config.Targets[0].TestScope = workspacedomain.TestScopeGuest
	output := core.JSONText(workspaceAuthorOutput{Message: "候選設定", Proposal: &config})
	if _, err := p.AuthorService.SubmitExternalAuthor(ctx, token, task.RunID, task.AttemptID, task.LeaseID, core.NewID(), []byte(output)); err != nil {
		t.Fatal(err)
	}
	w, err = p.WorkspaceService.Workspace(ctx, w.ID)
	if err != nil || w.CurrentProposal == nil || len(w.CurrentProposal.SiteReadiness) != 1 || !w.CurrentProposal.SiteReadiness[0].Ready {
		t.Fatal("external author did not save a ready guest proposal", err)
	}
}

func assertExternalTaskToolDefinitions(t *testing.T, task author.ExternalTask) {
	t.Helper()
	registry, err := toolregistry.Load()
	if err != nil {
		t.Fatal(err)
	}
	if task.ContextBundle.Author.ToolRegistryVersion != registry.Version || task.ContextBundle.Author.ToolRegistrySHA256 != registry.SHA256 {
		t.Fatal("task registry pin differs from the packaged registry")
	}
	definitions := task.ContextBundle.ToolDefinitions
	if len(definitions) != len(task.ContextBundle.Author.AllowedTools) {
		t.Fatalf("task has %d definitions for %d allowed tools", len(definitions), len(task.ContextBundle.Author.AllowedTools))
	}
	for i, name := range task.ContextBundle.Author.AllowedTools {
		original, found := registry.Tool(name)
		if !found || !reflect.DeepEqual(definitions[i], original) {
			t.Fatalf("task definition %d differs from pinned registry tool %s", i, name)
		}
	}
}

func assertExternalTaskTestID(t *testing.T, task author.ExternalTask, expected *string) {
	t.Helper()
	raw, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		t.Fatal("invalid external task JSON")
	}
	gotRaw, ok := fields["testId"]
	if !ok {
		t.Fatal("external task omitted testId")
	}
	if expected == nil {
		if !bytes.Equal(gotRaw, []byte("null")) {
			t.Fatal("Workspace task must have null testId")
		}
		return
	}
	var got string
	if json.Unmarshal(gotRaw, &got) != nil || got != *expected {
		t.Fatalf("external task testId = %q; want authoritative Test ID", got)
	}
}

func TestM11ExternalBrowserBusyRetrySameCallIDMCP(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	w, err := managedAuthorTestWorkspace(t, ctx, p, "external browser")
	if err != nil {
		t.Fatal(err)
	}
	config := workspacedomain.WorkspaceConfig{Name: "external browser", Targets: []workspacedomain.WorkspaceOrigin{{Name: "synthetic", Origin: "https://m11.invalid"}}, Dependencies: []workspacedomain.WorkspaceOrigin{}, ExcludedOrigins: []string{}, LoginRoles: []workspacedomain.WorkspaceRole{}, TimeoutMS: 15000}
	if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,canonical_config=$2 WHERE id=$1`, w.ID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	err = configureTestAuthorTarget(t, p, ctx, w.ID, "external")
	if err != nil {
		t.Fatal(err)
	}
	test, err := p.TestcaseService.CreateTest(ctx, w.ID, "browser task", "")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.AuthorService.CreateAuthor(ctx, test.ID, session.ID, "探索頁面", session.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	token, secret, err := p.AccessService.CreateAgentToken(ctx, w.ID, "browser agent")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(p, log)
	handler := newFixtureAPI(p, nil, engine, core.NewID(), log).WithAdminAccess(core.NewID(), "https://whippet.example").Handler(nil)
	post := func(name string, args any, meta ...map[string]string) *httptest.ResponseRecorder {
		params := map[string]any{"name": name, "arguments": args}
		if len(meta) > 0 {
			params["_meta"] = map[string]any{"whippet": meta[0]}
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params})
		r := httptest.NewRequest(http.MethodPost, "https://whippet.example/mcp", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	claimed := post("task_claim", map[string]any{"requestId": core.NewID()})
	var claim struct {
		Result struct {
			Structured struct {
				Task author.ExternalTask `json:"task"`
			} `json:"structuredContent"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if claimed.Code != 200 || json.Unmarshal(claimed.Body.Bytes(), &claim) != nil || claim.Result.IsError || !core.ValidID(claim.Result.Structured.Task.LeaseID) {
		t.Fatal("MCP task_claim failed")
	}
	task := claim.Result.Structured.Task
	assertExternalTaskTestID(t, task, &test.ID)
	config.Targets = append(config.Targets, workspacedomain.WorkspaceOrigin{Name: "approved after enqueue", Origin: "https://new-target.invalid"})
	if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET canonical_config=$2,authorization_revision=2 WHERE id=$1`, w.ID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	allowed := false
	for _, name := range task.ContextBundle.Author.AllowedTools {
		if name == "browser_snapshot" {
			allowed = true
		}
	}
	if !allowed {
		t.Fatal("confirmed scope omitted browser_snapshot")
	}
	callID := core.NewID()
	args := map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID, "callId": callID, "name": "browser_snapshot", "arguments": map[string]any{}}
	if first := post("task_tool_call", args); first.Code != 200 || !bytes.Contains(first.Body.Bytes(), []byte(`"error":"busy"`)) {
		t.Fatal("missing Manager did not return retryable busy")
	}
	var state string
	if err = p.DB.QueryRowContext(ctx, `SELECT state FROM external_author_tool_calls WHERE run_id=$1 AND call_id=$2`, task.RunID, callID).Scan(&state); err != nil || state != "pending" {
		t.Fatalf("undispatched busy was not pending: %s %v", state, err)
	}
	peer := &browserTestPeer{messages: make(chan core.Envelope, 16)}
	manager, err := engine.AttachAuthenticatedManager(node.WithPrincipal(ctx, node.Principal{DeploymentToken: true}), "m11-task-browser", peer, core.ManagerHello{Capacity: 1, GatewayAuthor: true}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Detach(manager) })
	if err = engine.Handle(ctx, manager, core.NewEnvelope("heartbeat", "m11-task-browser", "", "", map[string]any{"active": []any{}, "sessions": []any{}})); err != nil {
		t.Fatal(err)
	}
	nextBrowserMessage(t, peer, "heartbeat_ack")
	runFixtureBrowserLeases(t, ctx, p, "m11-task-browser", engine)
	retried := make(chan *httptest.ResponseRecorder, 1)
	go func() { retried <- post("task_tool_call", args) }()
	opened := nextBrowserMessage(t, peer, "session.open")
	var lease struct {
		SessionID        string                           `json:"sessionId"`
		LeaseID          string                           `json:"leaseId"`
		WorkspaceContext workspacedomain.WorkspaceContext `json:"workspaceContext"`
	}
	if json.Unmarshal(opened.Payload, &lease) != nil || !core.ValidID(lease.SessionID) {
		t.Fatal("task browser open did not reach Manager")
	}
	if scoped := lease.WorkspaceContext.Config; scoped == nil || len(scoped.Targets) != 1 || scoped.Targets[0].Origin != "https://m11.invalid" {
		t.Fatal("external browser inherited an expanded Workspace")
	}
	if err = engine.Handle(ctx, manager, core.NewEnvelope("session.ready", "m11-task-browser", "", "", map[string]string{"sessionId": lease.SessionID, "leaseId": lease.LeaseID})); err != nil {
		t.Fatal(err)
	}
	bound, err := p.BrowserService.BrowserLeaseOwned(ctx, token, lease.SessionID, lease.LeaseID)
	if err != nil || core.StringValue(bound.AuthorRunID) != task.RunID {
		t.Fatal("external browser is missing its Run binding", err)
	}
	if _, err = p.BrowserService.BrowserSessionLiveTarget(ctx, lease.SessionID, lease.LeaseID); err != nil {
		t.Fatal("the bounded session could not be watched", err)
	}
	standalone := post("browser_snapshot", map[string]any{}, map[string]string{"sessionId": lease.SessionID, "leaseId": lease.LeaseID, "callId": core.NewID()})
	if standalone.Code != 200 || !bytes.Contains(standalone.Body.Bytes(), []byte(`"isError":true`)) {
		t.Fatal("a task browser accepted a call outside its Run and tool quota")
	}
	called := nextBrowserMessage(t, peer, "session.call")
	var call struct {
		CallID string `json:"callId"`
		Name   string `json:"name"`
	}
	if json.Unmarshal(called.Payload, &call) != nil || call.CallID != callID || call.Name != "browser_snapshot" {
		t.Fatal("retry dispatched a different call")
	}
	if err = engine.Handle(ctx, manager, core.NewEnvelope("session.reply", "m11-task-browser", "", "", map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID, "callId": callID, "result": map[string]any{"snapshot": "synthetic"}})); err != nil {
		t.Fatal(err)
	}
	if result := <-retried; result.Code != 200 || !bytes.Contains(result.Body.Bytes(), []byte("synthetic")) {
		t.Fatal("same callId did not recover after Manager ready")
	}
	if replay := post("task_tool_call", args); replay.Code != 200 || !bytes.Contains(replay.Body.Bytes(), []byte("synthetic")) {
		t.Fatal("completed call did not replay result")
	}
	changed := map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID, "callId": callID, "name": "browser_navigate", "arguments": map[string]any{"url": "https://m11.invalid"}}
	if mismatch := post("task_tool_call", changed); mismatch.Code != 200 || !bytes.Contains(mismatch.Body.Bytes(), []byte(`"isError":true`)) {
		t.Fatal("same callId with different body was accepted")
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE external_author_tool_calls SET state='unknown',result=NULL WHERE run_id=$1 AND call_id=$2`, task.RunID, callID); err != nil {
		t.Fatal(err)
	}
	if unknown := post("task_tool_call", args); unknown.Code != 200 || !bytes.Contains(unknown.Body.Bytes(), []byte(`"error":"unknown_result"`)) {
		t.Fatal("unknown result replay was not tombstoned")
	}
	select {
	case m := <-peer.messages:
		t.Fatalf("unknown call resent %s", m.Type)
	default:
	}
}
