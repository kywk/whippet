//go:build integration

package assembly

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	authordomain "github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/customreport"
	"github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const (
	reportUndecided = customreport.Undecided
	reportSkip      = customreport.Skip
)

const (
	cr2ManagerID    = "cr2-manager"
	cr2ManagerToken = "cr2-test-node-token"
	cr2Script       = `import { reportStep } from 'whippet/report';
test("order", async ({page}) => {
  /* await reportStep(page, "hidden", async () => {}); */
  await reportStep(page, "prepare", async () => {});
  await reportStep(page, 'submit', async () => {});
});`
)

type cr2Fixture struct {
	ctx     context.Context
	store   *services
	handler http.Handler
	engine  *server.Engine
	session *node.Session
	peer    *recordPeer
	owner   testcase.EditingSession
	draft   testcase.DraftState
}

func cr2Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newCR2Fixture(t *testing.T) cr2Fixture {
	t.Helper()
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	cr2Must(t, err)
	p.WithRun(files)
	workspace, err := managedAuthorTestWorkspace(t, ctx, p, "Report QA workspace")
	cr2Must(t, err)
	config := workspacedomain.WorkspaceConfig{
		Name: workspace.Name, DefaultTestURL: "https://report.invalid",
		Targets:      []workspacedomain.WorkspaceOrigin{{Name: "Report fixture", Origin: "https://report.invalid"}},
		Dependencies: []workspacedomain.WorkspaceOrigin{}, ExcludedOrigins: []string{}, LoginRoles: []workspacedomain.WorkspaceRole{}, TimeoutMS: 15000,
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',
 authorization_revision=1,canonical_config=$2 WHERE id=$1`, workspace.ID, core.JSONText(config))
	cr2Must(t, err)
	test, err := p.TestcaseService.CreateTest(ctx, workspace.ID, "Confirm order total", "")
	cr2Must(t, err)
	owner, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	cr2Must(t, err)
	tx, err := p.DB.BeginTx(ctx, nil)
	cr2Must(t, err)
	defer tx.Rollback()
	draft, _, err := testcase.RequireEditingDraft(ctx, tx, test.ID, owner.ID)
	cr2Must(t, err)
	draft, err = testcase.SaveDraftScript(ctx, tx, draft, cr2Script, "ai")
	cr2Must(t, err)
	cr2Must(t, tx.Commit())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	peer := &recordPeer{}
	engine := newFixtureEngine(p, log)
	t.Cleanup(engine.Close)
	node := node.WithPrincipal(ctx, node.Principal{DeploymentToken: true})
	session, err := engine.AttachAuthenticatedManager(node, cr2ManagerID, peer, core.ManagerHello{
		Capacity: 8, GatewayAuthor: true, CustomReportSchemaVersion: 1,
	}, nil, true)
	cr2Must(t, err)
	cr2Must(t, engine.Handle(ctx, session, core.NewEnvelope("heartbeat", cr2ManagerID, "", "", map[string]any{"active": []core.ActiveAttempt{}})))
	return cr2Fixture{ctx, p, newFixtureAPI(p, files, engine, cr2ManagerToken, log).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil),
		engine, session, peer, owner, draft}
}

func (f cr2Fixture) api() string {
	return "/api/tests/" + f.draft.TestID + "/editing-sessions/" + f.draft.EditingSessionID + "/custom-report"
}

func (f cr2Fixture) request(t *testing.T, method, path string, data []byte, headers map[string]string, status int) []byte {
	t.Helper()
	req := httptest.NewRequest(method, fixtureOrigin+path, bytes.NewReader(data))
	req.Header.Set("Origin", fixtureOrigin)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	out := httptest.NewRecorder()
	f.handler.ServeHTTP(out, req)
	if out.Code != status {
		t.Fatalf("%s %s: HTTP %d, expected %d: %s", method, path, out.Code, status, out.Body.String())
	}
	return out.Body.Bytes()
}

func (f cr2Fixture) qa(t *testing.T, method, path string, body any, status int) []byte {
	t.Helper()
	return f.request(t, method, path, []byte(core.JSONText(body)), map[string]string{"X-Whippet-Admin-Token": fixtureAdminKey}, status)
}

func (f cr2Fixture) state(t *testing.T) customreport.SessionState {
	t.Helper()
	var state customreport.SessionState
	cr2Must(t, json.Unmarshal(f.qa(t, "GET", f.api(), nil, 200), &state))
	return state
}

func (f cr2Fixture) decision(t *testing.T, state customreport.SessionState, action string, requestID *string, status int) customreport.SessionState {
	t.Helper()
	var next customreport.SessionState
	args := customreport.Decision{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, Action: action, RequestID: requestID}
	raw := f.qa(t, "POST", f.api()+"/decision", args, status)
	if status == 200 {
		cr2Must(t, json.Unmarshal(raw, &next))
	}
	return next
}

func (f cr2Fixture) proposal(t *testing.T, state customreport.SessionState, settings rundomain.CustomReportSettings, status int) customreport.SessionState {
	t.Helper()
	var next customreport.SessionState
	args := customreport.Proposal{ExpectedRevision: customreport.ExpectedRevision{Revision: state.DraftRevision, StateRevision: state.StateRevision}, Settings: []byte(core.JSONText(settings))}
	raw := f.qa(t, "PUT", f.api(), args, status)
	if status == 200 {
		cr2Must(t, json.Unmarshal(raw, &next))
	}
	return next
}

func (f cr2Fixture) dispatch(t *testing.T, runID string) core.Envelope {
	t.Helper()
	var routed bool
	cr2Must(t, f.store.DB.QueryRowContext(f.ctx, `SELECT EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=$1)`, runID).Scan(&routed))
	if routed {
		_, err := claimFixtureAssignment(f.ctx, f.store, cr2ManagerID, 8)
		cr2Must(t, err)
	}
	cr2Must(t, f.engine.Tick(f.ctx))
	for _, frame := range f.peer.messages {
		if frame.RunID == runID && frame.Type == "dispatch" {
			return frame
		}
	}
	t.Fatal("Run did not dispatch", runID)
	return core.Envelope{}
}

func (f cr2Fixture) upload(t *testing.T, frame core.Envelope, name string, contents []byte) {
	t.Helper()
	f.request(t, "POST", "/api/manager/runs/"+frame.RunID+"/artifacts/"+name, contents, map[string]string{
		"Authorization": "Bearer " + cr2ManagerToken, "X-Attempt-Id": frame.AttemptID,
	}, 200)
}

func (f cr2Fixture) succeed(t *testing.T, frame core.Envelope) {
	t.Helper()
	f.upload(t, frame, "report.html", []byte("<!doctype html><h1>Validation passed</h1>"))
	f.upload(t, frame, "results.json", []byte(`{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":10},"errors":[]}`))
	f.finish(t, frame)
}

func (f cr2Fixture) finish(t *testing.T, frame core.Envelope) {
	t.Helper()
	cr2Must(t, f.engine.Handle(f.ctx, f.session, core.NewEnvelope("result", cr2ManagerID, frame.RunID, frame.AttemptID, rundomain.Result{Status: "succeeded"})))
	d, err := readFixtureDispatch(f.ctx, f.store.DB, frame.RunID, false)
	if err == nil {
		cr2Must(t, f.store.settleGatewayDispatch(f.ctx, d, "succeeded"))
	} else if !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
	cr2Must(t, f.engine.Handle(f.ctx, f.session, core.NewEnvelope("heartbeat", cr2ManagerID, "", "", map[string]any{"active": []core.ActiveAttempt{}})))
}

func reportFixturePNG(t *testing.T) (string, []byte) {
	t.Helper()
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a8g4AAAAASUVORK5CYII=")
	cr2Must(t, err)
	return fmt.Sprintf("data/%x.png", sha1.Sum(png)), png
}

func (f cr2Fixture) validate(t *testing.T) string {
	t.Helper()
	var run rundomain.Run
	path := "/api/tests/" + f.draft.TestID + "/draft/validate"
	args := map[string]any{"editingSessionId": f.draft.EditingSessionID, "revision": f.draft.Revision}
	cr2Must(t, json.Unmarshal(f.qa(t, "POST", path, args, 202), &run))
	f.succeed(t, f.dispatch(t, run.ID))
	return run.ID
}

func cr2Settings() rundomain.CustomReportSettings {
	return rundomain.CustomReportSettings{SchemaVersion: 1, Items: []rundomain.CustomReportItem{
		{ID: "before", StepID: "prepare", Timing: "before", Title: "送出前摘要"},
		{ID: "total", StepID: "submit", Timing: "after", Title: "訂單金額", Capture: "page", Highlight: "#total"},
	}}
}

func TestCustomReportPreviewPostgres(t *testing.T) {
	f := newCR2Fixture(t)
	before := f.state(t)
	if before.StateRevision != 0 || before.ValidationReady || before.BehaviorConfirmed || before.Decision != reportUndecided {
		t.Fatal("unvalidated draft asks about reporting", before)
	}
	f.decision(t, before, "confirm_behavior", nil, 409)
	validationID := f.validate(t)
	validated := f.state(t)
	if !validated.ValidationReady || validated.BehaviorConfirmed {
		t.Fatal("validation was confused with QA confirmation", validated)
	}
	f.decision(t, validated, "configure", nil, 409)
	confirmed := f.decision(t, validated, "confirm_behavior", nil, 200)
	skipped := f.decision(t, confirmed, "skip", nil, 200)
	if reopened := f.state(t); reopened.Decision != reportSkip || reopened.StateRevision != skipped.StateRevision {
		t.Fatal("reopening lost the skip choice", reopened)
	}
	configured := f.decision(t, skipped, "configure", nil, 200)
	settings := cr2Settings()
	unknown := cr2Settings()
	unknown.Items[0].StepID = "hidden"
	f.proposal(t, configured, unknown, 400)
	f.proposal(t, skipped, settings, 409)
	proposed := f.proposal(t, configured, settings, 200)
	if proposed.Candidate == nil || proposed.StateRevision != configured.StateRevision+1 {
		t.Fatal("proposal did not become current", proposed)
	}
	makePreview := func(args customreport.PreviewRequest, status int) customreport.Preview {
		t.Helper()
		var preview customreport.Preview
		raw := f.qa(t, "POST", f.api()+"/previews", args, status)
		if status == 202 {
			cr2Must(t, json.Unmarshal(raw, &preview))
		}
		return preview
	}
	firstRequest := customreport.PreviewRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: proposed.DraftRevision, StateRevision: proposed.StateRevision}, RequestID: core.NewID(), SourcePreviewID: nil}
	first := makePreview(firstRequest, 202)
	if replay := makePreview(firstRequest, 202); replay.ID != first.ID || replay.EvidenceRunID != first.EvidenceRunID {
		t.Fatal("request replay executed another preview")
	}
	changedRequest := firstRequest
	changedRequest.StateRevision++
	makePreview(changedRequest, 409)
	if first.Status != "pending" || first.EvidenceRunID == validationID {
		t.Fatal("preview was not queued as independent new execution", first)
	}
	dispatch := f.dispatch(t, first.EvidenceRunID)
	var payload struct {
		Kind         string
		Revision     int
		VersionID    *string
		CustomReport *rundomain.CustomReportSettings
	}
	cr2Must(t, json.Unmarshal(dispatch.Payload, &payload))
	if payload.Kind != "run" || payload.Revision != f.draft.Revision || payload.VersionID != nil || payload.CustomReport == nil {
		t.Fatal("draft preview dispatch lost its Worker input", string(dispatch.Payload))
	}
	pngName, png := reportFixturePNG(t)
	index := map[string]any{"schemaVersion": 1, "status": "complete", "runId": dispatch.RunID, "attemptId": dispatch.AttemptID,
		"items": []map[string]any{{"id": "before", "status": "complete"}, {"id": "total", "status": "complete", "artifact": pngName}},
		"steps": []map[string]any{{"stepId": "submit", "status": "succeeded", "assertion": map[string]any{"expected": "42", "actual": "42"}}}}
	f.upload(t, dispatch, pngName, png)
	f.upload(t, dispatch, rundomain.CustomReportIndex, []byte(core.JSONText(index)))
	f.upload(t, dispatch, rundomain.CustomReportHTML, []byte("<!doctype html><h1>Original report</h1>"))
	f.succeed(t, dispatch)
	cr2Must(t, json.Unmarshal(f.qa(t, "GET", f.api()+"/previews/"+first.ID, nil, 200), &first))
	if first.Status != "ready" || first.RunStatus != "succeeded" || first.IndexURL == "" {
		t.Fatal("ready preview missing", first)
	}
	settings.Items[0], settings.Items[1] = settings.Items[1], settings.Items[0]
	settings.Items[0].Title = "<重排後總額>"
	proposed = f.proposal(t, f.state(t), settings, 200)
	second := makePreview(customreport.PreviewRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: proposed.DraftRevision, StateRevision: proposed.StateRevision}, RequestID: core.NewID(), SourcePreviewID: &first.ID}, 202)
	if second.ID == first.ID || second.EvidenceRunID != first.EvidenceRunID || second.IndexURL != first.IndexURL || second.Status != "ready" {
		t.Fatal("regeneration did not reuse the original evidence", second)
	}
	html := string(f.qa(t, "GET", second.ReportURL, nil, 200))
	total, summary := strings.Index(html, "&lt;重排後總額&gt;"), strings.Index(html, "送出前摘要")
	if total < 0 || summary < total || !strings.Contains(html, pngName) ||
		!strings.Contains(html, "預期值</dt><dd>42") || !strings.Contains(html, "實際值</dt><dd>42") {
		t.Fatal("regenerated report omitted the display changes or original evidence", html)
	}
	settings.Items[0].Timing = "before"
	proposed = f.proposal(t, f.state(t), settings, 200)
	makePreview(customreport.PreviewRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: proposed.DraftRevision, StateRevision: proposed.StateRevision}, RequestID: core.NewID(), SourcePreviewID: &second.ID}, 409)
	third := makePreview(customreport.PreviewRequest{ExpectedRevision: customreport.ExpectedRevision{Revision: proposed.DraftRevision, StateRevision: proposed.StateRevision}, RequestID: core.NewID(), SourcePreviewID: nil}, 202)
	if third.EvidenceRunID == first.EvidenceRunID {
		t.Fatal("changed capture reused incompatible evidence")
	}
	draft, err := f.store.TestcaseService.Draft(f.ctx, f.draft.TestID)
	cr2Must(t, err)
	if core.StringValue(draft.ValidationRunID) != validationID {
		t.Fatal("preview replaced the draft's validation receipt", draft.ValidationRunID)
	}
	if discarded := f.decision(t, f.state(t), "discard", nil, 200); discarded.Decision != reportSkip || discarded.Candidate != nil {
		t.Fatal("discard left reporting selected", discarded)
	}
	_, err = f.store.TestcaseService.SaveDraft(f.ctx, f.draft.TestID, f.draft.EditingSessionID, f.draft.Revision, cr2Script+"\n// changed")
	cr2Must(t, err)
	if changed := f.state(t); changed.DraftRevision == draft.Revision || changed.BehaviorConfirmed || changed.ValidationReady {
		t.Fatal("previous confirmation applied to a new draft", changed)
	}
}

func (f cr2Fixture) mcpCall(t *testing.T, bearer, tool string, args any) (json.RawMessage, bool) {
	t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}}
	raw := f.request(t, "POST", "/mcp", []byte(core.JSONText(body)), map[string]string{
		"Authorization": "Bearer " + bearer, "Content-Type": "application/json", "Accept": "application/json, text/event-stream",
	}, 200)
	var reply struct {
		Result struct {
			IsError           bool
			StructuredContent json.RawMessage
		}
		Error json.RawMessage
	}
	cr2Must(t, json.Unmarshal(raw, &reply))
	return reply.Result.StructuredContent, reply.Result.IsError || len(reply.Error) != 0
}

func TestCustomReportToolsPostgres(t *testing.T) {
	t.Setenv("WHIPPET_AI_RUNTIME_PROFILES_JSON", `[
 {"id":"fixture-builtin","engine":"builtin","provider":"openai-responses","baseURL":"https://provider.invalid/v1","model":"test-author","reasoningEffort":"low","contextWindowTokens":131072,"contextInputTokens":32768},
 {"id":"fixture-vercel","engine":"vercel","provider":"openai-responses","baseURL":"https://provider.invalid/v1","model":"test-author","reasoningEffort":"low","contextWindowTokens":131072,"contextInputTokens":32768},
 {"id":"fixture-pi","engine":"pi","provider":"openai-responses","baseURL":"https://provider.invalid/v1","model":"test-author","reasoningEffort":"low","contextWindowTokens":131072,"contextInputTokens":32768}]`)
	for _, entrance := range []string{"builtin", "vercel", "pi", "mcp_interactive", "mcp_claim"} {
		t.Run(entrance, func(t *testing.T) {
			f := newCR2Fixture(t)
			f.validate(t)
			workspace, err := f.store.WorkspaceService.Workspace(f.ctx, f.owner.WorkspaceID)
			cr2Must(t, err)
			_, secret, err := f.store.AccessService.CreateAgentToken(f.ctx, workspace.ID, "Report fixture")
			cr2Must(t, err)
			_, foreign, err := f.store.AccessService.CreateAgentToken(f.ctx, "00000000-0000-4000-8000-000000000001", "Outside report Workspace")
			cr2Must(t, err)
			f.request(t, "POST", f.api()+"/decision", []byte("{}"), map[string]string{"Authorization": "Bearer " + secret}, 403)
			start := map[string]any{"requestId": core.NewID(), "testId": f.draft.TestID, "editingSessionId": f.draft.EditingSessionID,
				"revision": f.draft.Revision, "contextRevision": f.owner.ContextRevision, "instruction": "請試跑已設定的客製報告"}
			if entrance == "mcp_interactive" {
				if _, denied := f.mcpCall(t, secret, "author_start", start); !denied {
					t.Fatal("interactive author bypassed QA confirmation")
				}
			}
			confirmed := f.decision(t, f.state(t), "confirm_behavior", nil, 200)
			configured := f.decision(t, confirmed, "configure", nil, 200)
			proposed := f.proposal(t, configured, cr2Settings(), 200)
			requestID := core.NewID()
			approved := f.decision(t, proposed, "authorize_preview", &requestID, 200)
			if core.StringValue(approved.PreviewRequestID) != requestID {
				t.Fatal("QA preview authorization was not persisted", approved)
			}
			author := func() authordomain.AuthorSubmission[rundomain.Run] {
				t.Helper()
				var submission authordomain.AuthorSubmission[rundomain.Run]
				args := map[string]any{"revision": f.draft.Revision, "editingSessionId": f.draft.EditingSessionID, "content": start["instruction"]}
				path := "/api/tests/" + f.draft.TestID + "/messages"
				key := core.NewID()
				f.request(t, "POST", path, []byte(core.JSONText(args)), map[string]string{"X-Whippet-Admin-Token": fixtureAdminKey, "Idempotency-Key": key}, 202)
				_, err := f.store.AuthorService.ProcessMessage(f.ctx)
				cr2Must(t, err)
				var receipt authordomain.MessageReceipt
				cr2Must(t, json.Unmarshal(f.qa(t, "GET", "/api/workspaces/"+workspace.ID+"/message-requests/"+key, nil, 200), &receipt))
				if receipt.RunID == nil {
					t.Fatal(receipt)
				}
				submission.Run, err = f.store.RunService.Run(f.ctx, *receipt.RunID)
				cr2Must(t, err)
				submission.ConversationID = *receipt.ConversationID
				return submission
			}
			var invoke func(string, any, bool) json.RawMessage
			if strings.HasPrefix(entrance, "mcp_") {
				cr2Must(t, configureTestAuthorTarget(t, f.store, f.ctx, workspace.ID, "external"))
				var result json.RawMessage
				var denied bool
				if entrance == "mcp_interactive" {
					result, denied = f.mcpCall(t, secret, "author_start", start)
				} else {
					author()
					result, denied = f.mcpCall(t, secret, "task_claim", map[string]string{"requestId": core.NewID()})
				}
				var claimed struct{ Task *authordomain.ExternalTask }
				cr2Must(t, json.Unmarshal(result, &claimed))
				if denied || claimed.Task == nil {
					t.Fatal("MCP did not offer the report author attempt", string(result))
				}
				if state := claimed.Task.ContextBundle.Author.CustomReport; state == nil || core.StringValue(state.PreviewRequestID) != requestID {
					t.Fatal("MCP did not freeze QA approval", state)
				}
				arguments := func(tool string, args any) map[string]any {
					return map[string]any{"runId": claimed.Task.RunID, "attemptId": claimed.Task.AttemptID, "leaseId": claimed.Task.LeaseID,
						"callId": core.NewID(), "name": tool, "arguments": args}
				}
				if _, denied = f.mcpCall(t, foreign, "task_tool_call", arguments("request_custom_report_preview",
					map[string]any{"stateRevision": approved.StateRevision, "requestId": requestID})); !denied {
					t.Fatal("another Workspace invoked the author attempt")
				}
				invoke = func(tool string, args any, allowed bool) json.RawMessage {
					t.Helper()
					body, denied := f.mcpCall(t, secret, "task_tool_call", arguments(tool, args))
					if allowed == denied {
						t.Fatalf("MCP %s: allowed=%t, result=%s", tool, !denied, body)
					}
					return body
				}
			} else {
				_, err := f.store.AuthorService.SetAgentRuntime(f.ctx, workspace.ID, workspace.Revision, authordomain.RuntimeSelection{ProfileID: "fixture-" + entrance, SkillProfiles: map[string]string{}})
				cr2Must(t, err)
				submission := author()
				assignment, err := claimFixtureHarness(f.ctx, f.store, cr2ManagerID, 8, entrance)
				cr2Must(t, err)
				if assignment == nil || assignment.ID != submission.Run.ID {
					t.Fatal("author assignment missing")
				}
				frame := f.dispatch(t, submission.Run.ID)
				var payload struct{ Author *authordomain.AuthorInput }
				cr2Must(t, json.Unmarshal(frame.Payload, &payload))
				if payload.Author == nil || payload.Author.Runtime == nil || payload.Author.Runtime.Engine != entrance ||
					payload.Author.CustomReport == nil || core.StringValue(payload.Author.CustomReport.PreviewRequestID) != requestID {
					t.Fatal("managed dispatch did not freeze engine and approval", string(frame.Payload))
				}
				invoke = func(tool string, args any, allowed bool) json.RawMessage {
					t.Helper()
					status := 200
					if !allowed {
						status = 409
					}
					path := "/api/manager/runs/" + frame.RunID + "/attempts/" + frame.AttemptID + "/tools"
					body := map[string]any{"callId": core.NewID(), "name": tool, "arguments": args}
					raw := f.request(t, "POST", path, []byte(core.JSONText(body)), map[string]string{
						"Authorization": "Bearer " + cr2ManagerToken,
					}, status)
					var reply struct{ Result json.RawMessage }
					cr2Must(t, json.Unmarshal(raw, &reply))
					return reply.Result
				}
			}
			invoke("request_custom_report_preview", map[string]any{"stateRevision": approved.StateRevision, "requestId": core.NewID()}, false)
			params := map[string]any{"stateRevision": approved.StateRevision, "requestId": requestID}
			var first, replay, read customreport.Preview
			cr2Must(t, json.Unmarshal(invoke("request_custom_report_preview", params, true), &first))
			cr2Must(t, json.Unmarshal(invoke("request_custom_report_preview", params, true), &replay))
			cr2Must(t, json.Unmarshal(invoke("read_custom_report_preview", map[string]string{"previewId": first.ID}, true), &read))
			if !core.ValidID(first.EvidenceRunID) || first.ID != replay.ID || first.EvidenceRunID != replay.EvidenceRunID || read.ID != first.ID {
				t.Fatal("tool did not persist or deduplicate the requested preview", first, replay, read)
			}
			if state := f.state(t); core.StringValue(state.LatestPreviewID) != first.ID || state.PreviewRequestID != nil {
				t.Fatal("preview did not consume QA authorization", state)
			}
		})
	}
}
