//go:build integration

package assembly

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/access"
	authordomain "github.com/whippet/whippet/services/server/internal/author"
	browserdomain "github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestWLAWorkspaceLoginPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})

	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	vault, err := workspacedomain.NewSecretVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{39}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	p.WithWorkspace(workspacedomain.Config{Secrets: vault, WorkspaceLoginEnabled: true, CredentialTLS: true})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(p, log)
	defer engine.Close()
	peer := &browserTestPeer{messages: make(chan core.Envelope, 20)}
	caps := &node.Capabilities{Version: 1, Engines: []string{"builtin"}, Skills: []string{"test-author"}, WorkerRevision: strings.Repeat("a", 64)}
	session, err := engine.AttachAuthenticatedManager(node.WithPrincipal(ctx, node.Principal{DeploymentToken: true}), "m7-test", peer, core.ManagerHello{Capacity: 2, ManagedBrowser: true}, caps, true)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Detach(session)
	heartbeat := func() {
		t.Helper()
		payload := map[string]any{
			"active": []core.ActiveAttempt{},
			"admin":  map[string]any{"freeSlots": 2},
		}
		if err := engine.Handle(ctx, session, core.NewEnvelope("heartbeat", "m7-test", "", "", payload)); err != nil {
			t.Fatal(err)
		}
		nextBrowserMessage(t, peer, "heartbeat_ack")
	}
	heartbeat()
	h := m7DBHarness{t, p, ctx, files}
	handler := newFixtureAPI(p, files, engine, "fixture-manager", log).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil)
	call := func(method, path string, value any, want int) []byte {
		t.Helper()
		request := httptest.NewRequest(method, fixtureOrigin+path, strings.NewReader(core.JSONText(value)))
		request.Header.Set("Origin", fixtureOrigin)
		if strings.HasPrefix(path, "/api/manager/") {
			request.Header.Set("Authorization", "Bearer fixture-manager")
		} else {
			request.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != want {
			if strings.HasPrefix(path, "/api/manager/") {
				t.Fatalf("Manager request returned %d, want %d", response.Code, want)
			}
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, response.Code, want, response.Body)
		}
		return response.Body.Bytes()
	}
	read := func(raw []byte, dst any) {
		t.Helper()
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatal(err)
		}
	}
	w, err := managedAuthorTestWorkspace(t, ctx, p, "登入驗證")
	if err != nil {
		t.Fatal(err)
	}
	const orders, support = "https://orders.example", "https://support.example"
	loginSite := func(target string) workspacedomain.SiteLogin {
		return workspacedomain.SiteLogin{TargetOrigin: target, LoginMethod: core.StringPointer("form"), EntryURL: core.StringPointer("https://auth.example/login"),
			Form:    &workspacedomain.FormSelectors{UsernameSelector: "#user", PasswordSelector: "#password", SubmitSelector: "#login"},
			Success: &workspacedomain.SuccessCheck{URL: target + "/protected", VisibleSelector: "#account"}}
	}
	config := workspacedomain.WorkspaceConfig{
		Name: w.Name, Purpose: "檢查登入後頁面", BackgroundSummary: "兩站共用登入服務", TimeoutMS: 60000,
		Targets: []workspacedomain.WorkspaceOrigin{{Name: "訂單", Origin: orders, TestScope: workspacedomain.TestScopeAuthenticated},
			{Name: "客服", Origin: support, TestScope: workspacedomain.TestScopeBoth}},
		Dependencies: []workspacedomain.WorkspaceOrigin{{Name: "共用登入", Origin: "https://auth.example", Purpose: "login"}},
		TestAccounts: []workspacedomain.TestAccount{{Name: "會員 A", Role: "會員", Sites: []workspacedomain.SiteLogin{loginSite(orders), loginSite(support)}},
			{Name: "會員 B", Role: "會員", Sites: []workspacedomain.SiteLogin{loginSite(orders)}}},
	}
	submission, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "設定測試帳號", w.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	author := h.claim(submission.Run.ID)
	h.upload(author, "author.json", core.JSONText(workspaceAuthorOutput{Message: "測試帳號提案", Proposal: &config}))
	h.complete(author, "succeeded")
	h.release()
	w, err = p.WorkspaceService.Workspace(ctx, w.ID)
	if err != nil || w.CurrentProposal == nil {
		t.Fatal("missing login proposal", err)
	}
	path := "/api/workspaces/" + w.ID
	proposal := *w.CurrentProposal
	proposalPath := path + "/proposals/" + proposal.ID
	selection := map[string]any{"baseRevision": w.Revision, "confirmed": true}
	call("POST", proposalPath+"/confirm-scope", selection, 200)
	for _, account := range proposal.Content.TestAccounts {
		id := core.StringValue(account.AccountID)
		body := map[string]any{"baseRevision": w.Revision, "expectedSecretVersion": 0, "username": "synthetic-user", "password": "synthetic-password"}
		var status workspacedomain.AccountCredentialStatus
		read(call("PUT", proposalPath+"/test-accounts/"+id+"/credentials", body, 200), &status)
		if !status.Configured || workspacedomain.SecretVersion(status.SecretVersion) != 1 {
			t.Fatal("draft credential version was not saved")
		}
	}
	first, second := core.StringValue(proposal.Content.TestAccounts[0].AccountID), core.StringValue(proposal.Content.TestAccounts[1].AccountID)
	queue := func(account, target, requestID string) rundomain.Run {
		t.Helper()
		var response struct{ Run rundomain.Run }
		read(call("POST", proposalPath+"/verify-login", workspacedomain.WorkspaceLoginRequest{BaseRevision: w.Revision, RequestID: requestID, AccountID: account, TargetOrigin: target}, 202), &response)
		return response.Run
	}
	dispatch := func(run rundomain.Run) (core.Envelope, workspacedomain.LoginBinding) {
		t.Helper()
		if err := engine.Tick(ctx); err != nil {
			t.Fatal("verification was not dispatched", err)
		}
		wire := nextBrowserMessage(t, peer, "dispatch")
		var payload struct {
			Kind              string
			TestID            *string
			Script            string
			WorkspaceContext  *workspacedomain.WorkspaceContext
			LoginVerification *workspacedomain.LoginVerification
		}
		read(wire.Payload, &payload)
		if wire.Type != "dispatch" || wire.RunID != run.ID || payload.Kind != workspacedomain.WorkspaceLoginVerificationKind || payload.TestID != nil || payload.Script != "" ||
			payload.LoginVerification == nil || payload.WorkspaceContext.SchemaVersion != "1" || len(payload.WorkspaceContext.RoleRefs) != 0 ||
			strings.Contains(string(wire.Payload), "synthetic-password") {
			t.Fatal("invalid dedicated login verification dispatch")
		}
		return wire, payload.LoginVerification.Binding
	}
	resolve := func(wire core.Envelope, binding workspacedomain.LoginBinding, target string, want int) {
		t.Helper()
		body := workspacedomain.AccountCredentialRequest{AccountID: binding.AccountID, TargetOrigin: target, SecretRef: binding.SecretRef, SecretVersion: binding.SecretVersion}
		raw := call("POST", "/api/manager/runs/"+wire.RunID+"/attempts/"+wire.AttemptID+"/credentials/resolve", body, want)
		if want == 200 {
			var response workspacedomain.AccountCredentialResolution
			read(raw, &response)
			if response.AccountID != binding.AccountID || response.TargetOrigin != target || response.Password != "synthetic-password" {
				t.Fatal("resolver returned a different binding")
			}
		}
	}
	finish := func(wire core.Envelope, result rundomain.Result) {
		t.Helper()
		frame := core.NewEnvelope("result", "m7-test", wire.RunID, wire.AttemptID, result)
		if err := engine.Handle(ctx, session, frame); err != nil {
			t.Fatal(err)
		}
		if err := engine.Handle(ctx, session, frame); err != nil {
			t.Fatal("exact result replay failed", err)
		}
		h.release()
	}
	verified := func(target string) rundomain.Result {
		return rundomain.Result{Status: "succeeded", LoginVerification: json.RawMessage(core.JSONText(map[string]any{
			"observedOrigin": target, "guest": "denied", "submitted": true, "authenticated": "selector_visible",
		}))}
	}
	requestID := core.NewID()
	orderRun := queue(first, orders, requestID)
	if queue(first, orders, requestID).ID != orderRun.ID {
		t.Fatal("verification retry created a second Run")
	}
	call("POST", proposalPath+"/verify-login", workspacedomain.WorkspaceLoginRequest{BaseRevision: w.Revision, RequestID: requestID, AccountID: first, TargetOrigin: support}, 409)
	wire, binding := dispatch(orderRun)
	resolve(wire, binding, support, 409)
	resolve(wire, binding, orders, 200)
	finish(wire, verified(orders))
	if response := call("POST", proposalPath+"/confirm", selection, 409); !strings.Contains(string(response), "workspace_setup_incomplete") {
		t.Fatal("shared service incorrectly satisfied both sites")
	}
	wire, binding = dispatch(queue(first, support, core.NewID()))
	resolve(wire, binding, support, 200)
	finish(wire, rundomain.Result{Status: "succeeded", LoginVerification: json.RawMessage(`{"submitted":true}`)})
	var pending workspacedomain.WorkspaceProposal
	read(call("GET", proposalPath, nil, 200), &pending)
	if !pending.SiteReadiness[0].Ready || pending.SiteReadiness[1].Ready ||
		core.StringValue(pending.SiteReadiness[1].Accounts[0].Reason) != "invalid_evidence" {
		t.Fatal("form submission was accepted as site evidence")
	}
	wire, binding = dispatch(queue(first, support, core.NewID()))
	resolve(wire, binding, support, 200)
	if err := engine.Handle(ctx, session, core.NewEnvelope("ack", "m7-test", wire.RunID, wire.AttemptID, struct{}{})); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/runs/"+wire.RunID+"/cancel", nil, 200)
	// The Node has no active process for the old attempt, but its success frame
	// is still in flight. Keep the old slot reserved and use the spare slot.
	heartbeat()
	replacement := queue(second, orders, core.NewID())
	if err := engine.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if cancelled := nextBrowserMessage(t, peer, "cancel"); cancelled.RunID != wire.RunID || cancelled.AttemptID != wire.AttemptID {
		t.Fatal("legacy cancellation changed the original attempt")
	}
	var replacementState rundomain.Run
	read(call("GET", "/api/runs/"+replacement.ID, nil, 200), &replacementState)
	if replacementState.Status != "dispatched" {
		t.Fatalf("replacement login Run should use the spare legacy seat, got %s", replacementState.Status)
	}
	if occupied, err := p.Nodes.Occupancy(ctx, p.DB, "m7-test"); err != nil || occupied != 2 {
		t.Fatalf("both legacy attempts must retain their seats, occupied=%d: %v", occupied, err)
	}
	replacedWire, replacedBinding := dispatch(replacement)
	finish(wire, verified(support))
	var cancelled rundomain.Run
	read(call("GET", "/api/runs/"+wire.RunID, nil, 200), &cancelled)
	read(call("GET", proposalPath, nil, 200), &pending)
	if cancelled.Status != "cancelled" || pending.SiteReadiness[1].Ready || core.StringValue(pending.SiteReadiness[1].Accounts[0].Reason) != "cancelled" {
		t.Fatal("late success after cancellation became evidence")
	}
	resolve(replacedWire, replacedBinding, orders, 200)
	finish(replacedWire, verified(orders))
	wire, binding = dispatch(queue(first, support, core.NewID()))
	resolve(wire, binding, support, 200)
	finish(wire, verified(support))
	call("POST", proposalPath+"/confirm", selection, 200)
	w, err = p.WorkspaceService.Workspace(ctx, w.ID)
	if err != nil || !w.SiteReadiness[0].Ready || !w.SiteReadiness[1].Ready || len(workspacedomain.ScopeContext(w).AccountBindings) != 3 {
		t.Fatal("could not apply qualifying evidence", err)
	}
	snapshot := workspacedomain.ScopeContext(w)
	if snapshot.SchemaVersion != "2" || len(snapshot.TestAccounts) != 2 || snapshot.TestAccounts[0].Role != snapshot.TestAccounts[1].Role ||
		snapshot.TestAccounts[0].AccountID == snapshot.TestAccounts[1].AccountID || workspacedomain.SnapshotAccountBinding(snapshot, w.ID, second, support) != nil {
		t.Fatal("same-role accounts or their site grants were conflated")
	}
	var patched workspacedomain.Workspace
	read(call("PATCH", path+"/test-accounts/"+first, workspacedomain.TestAccountPatch{Revision: w.Revision, Name: "會員 A", Role: "會員", Purpose: "查詢既有訂單"}, 200), &patched)
	if patched.Revision != w.Revision+1 || !patched.SiteReadiness[0].Ready || !patched.SiteReadiness[1].Ready {
		t.Fatal("description update invalidated verification")
	}
	conversation, err := p.WorkspaceService.WorkspaceConversation(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	followup, err := p.AuthorService.CreateWorkspaceAuthor(ctx, w.ID, "輪替會員 A 的測試帳密", patched.Revision, conversation.ContextRevision)
	if err != nil {
		t.Fatal(err)
	}
	author = h.claim(followup.Run.ID)
	h.upload(author, "author.json", core.JSONText(workspaceAuthorOutput{Message: "保留逐站設定", Proposal: patched.Settings}))
	h.complete(author, "succeeded")
	h.release()
	w, err = p.WorkspaceService.Workspace(ctx, w.ID)
	if err != nil || w.CurrentProposal == nil || !w.CurrentProposal.SiteReadiness[1].Ready {
		t.Fatal("unchanged formal evidence did not carry into the new proposal", err)
	}
	draftPath := path + "/proposals/" + w.CurrentProposal.ID
	call("PUT", draftPath+"/test-accounts/"+first+"/credentials",
		map[string]any{"baseRevision": w.Revision, "expectedSecretVersion": 1, "username": "synthetic-user", "password": "synthetic-new"}, 200)
	read(call("GET", draftPath, nil, 200), &pending)
	var official workspacedomain.Workspace
	read(call("GET", path, nil, 200), &official)
	if !pending.SiteReadiness[0].Ready || pending.SiteReadiness[1].Ready || !official.SiteReadiness[1].Ready {
		t.Fatal("draft rotation affected formal or unrelated account evidence")
	}
	var listed struct{ Items []workspacedomain.Workspace }
	read(call("GET", "/api/workspaces", nil, 200), &listed)
	index := slices.IndexFunc(listed.Items, func(item workspacedomain.Workspace) bool { return item.ID == w.ID })
	if index < 0 || core.JSONText(listed.Items[index]) != core.JSONText(official) {
		t.Fatal("workspace list did not preserve separate draft and formal credential state")
	}
	call("POST", draftPath+"/cancel", map[string]any{"baseRevision": w.Revision, "confirmed": true}, 200)

	test, err := p.TestcaseService.CreateTest(ctx, w.ID, "驗證登入帳號", "")
	if err != nil {
		t.Fatal(err)
	}
	edit, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.TestcaseService.SaveDraft(ctx, test.ID, edit.ID, edit.Draft.Revision, "import { test } from '@playwright/test'; test('fixture', async () => {});")
	if err != nil {
		t.Fatal(err)
	}
	validation, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, test.ID, edit.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	assigned := h.claim(validation.ID)
	bound := workspacedomain.SnapshotAccountBinding(assigned.WorkspaceContext, w.ID, second, orders)
	if bound == nil {
		t.Fatal("normal validation Run did not pin the authorized account")
	}
	ordinary := core.Envelope{RunID: assigned.ID, AttemptID: assigned.AttemptID}
	resolve(ordinary, *bound, support, 409)
	resolve(ordinary, *bound, orders, 200)
	h.complete(assigned, "cancelled")
	h.release()

	verifyWorkspaceAccountMCP(t, ctx, p, engine, session, peer, handler, patched, first, second, orders, support)
}

func verifyWorkspaceAccountMCP(t *testing.T, ctx context.Context, p *services, engine *server.Engine, session *node.Session, peer *browserTestPeer, handler http.Handler,
	w workspacedomain.Workspace, first, second, orders, support string) {
	t.Helper()
	registry, err := toolregistry.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Tool(core.BrowserLoginAccountTool); !ok {
		t.Log("set WHIPPET_TOOL_REGISTRY_PATH to registry 17.0 for account tool coverage")
		return
	}
	runFixtureBrowserLeases(t, ctx, p, "m7-test", engine)
	_, token, err := p.AccessService.CreateAgentToken(ctx, w.ID, "synthetic interactive agent")
	if err != nil {
		t.Fatal(err)
	}
	mcp := func(token, name string, args, meta map[string]any) []byte {
		params := map[string]any{"name": name, "arguments": args}
		if meta != nil {
			params["_meta"] = map[string]any{"whippet": meta}
		}
		body := core.JSONText(map[string]any{"jsonrpc": "2.0", "method": "tools/call", "id": 1, "params": params})
		request := httptest.NewRequest("POST", fixtureOrigin+"/mcp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Errorf("MCP %s returned HTTP %d", name, response.Code)
		}
		return response.Body.Bytes()
	}
	manager := func(kind string, payload any) {
		t.Helper()
		if err := engine.Handle(ctx, session, core.NewEnvelope(kind, session.ManagerID(), "", "", payload)); err != nil {
			t.Fatal(err)
		}
	}
	open := func() browserdomain.BrowserLease {
		t.Helper()
		wire := nextBrowserMessage(t, peer, "session.open")
		var payload struct {
			SessionID    string
			LeaseID      string
			AllowedTools []string
		}
		if json.Unmarshal(wire.Payload, &payload) != nil || !slices.Contains(payload.AllowedTools, core.BrowserLoginAccountTool) {
			t.Fatal("trusted session omitted pinned login tool")
		}
		manager("session.ready", map[string]string{"sessionId": payload.SessionID, "leaseId": payload.LeaseID})
		return browserdomain.BrowserLease{SessionID: payload.SessionID, LeaseID: payload.LeaseID}
	}
	resolve := func(lease browserdomain.BrowserLease, account, target, callID string, want int) {
		t.Helper()
		body := core.JSONText(map[string]string{"accountId": account, "targetOrigin": target, "callId": callID})
		url := fixtureOrigin + "/api/manager/browser-sessions/" + lease.SessionID + "/leases/" + lease.LeaseID + "/credentials/resolve"
		request := httptest.NewRequest("POST", url, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer fixture-manager")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("session broker returned %d, want %d", response.Code, want)
		}
		if want == 200 {
			var value browserdomain.BrowserSessionAccountCredentials
			if json.Unmarshal(response.Body.Bytes(), &value) != nil || value.CallID != callID || value.AccountID != account ||
				value.TargetOrigin != target || value.Password != "synthetic-password" {
				t.Fatal("session broker returned a different binding")
			}
		}
	}
	respond := func(lease browserdomain.BrowserLease, account, target, callID string) {
		t.Helper()
		wire := nextBrowserMessage(t, peer, "session.call")
		var payload struct {
			SessionID string
			LeaseID   string
			CallID    string
			Name      string
		}
		if json.Unmarshal(wire.Payload, &payload) != nil || payload.Name != core.BrowserLoginAccountTool || payload.CallID != callID ||
			payload.SessionID != lease.SessionID || payload.LeaseID != lease.LeaseID {
			t.Fatal("tool call not bound to the leased session")
		}
		resolve(lease, account, "https://outside.example", callID, 409)
		resolve(lease, account, target, callID, 200)
		manager("session.reply", map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID,
			"callId": callID, "result": map[string]bool{"submitted": true}})
	}
	reply := func(raw []byte) {
		t.Helper()
		if !bytes.Contains(raw, []byte(`"submitted":true`)) || bytes.Contains(raw, []byte("synthetic-password")) {
			t.Fatal("MCP did not return only the approved submission result")
		}
	}
	denied := func(scenario string, raw []byte) {
		t.Helper()
		var wire struct {
			Result struct {
				IsError    bool              `json:"isError"`
				Structured map[string]string `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Errorf("%s did not return an MCP tool result: %v", scenario, err)
			return
		}
		if !wire.Result.IsError || len(wire.Result.Structured) != 1 || wire.Result.Structured["error"] != "tool_unavailable" {
			t.Errorf("%s: isError = %t, structured error = %q; want true and tool_unavailable", scenario, wire.Result.IsError, wire.Result.Structured["error"])
		}
	}
	opened := make(chan []byte, 1)
	go func() { opened <- mcp(token, "browser_session_open", map[string]any{"requestId": core.NewID()}, nil) }()
	lease := open()
	if raw := <-opened; !bytes.Contains(raw, []byte(`"testAccounts":[`)) || !bytes.Contains(raw, []byte(`"查詢既有訂單"`)) ||
		bytes.Contains(raw, []byte("secretRef")) || bytes.Contains(raw, []byte("accountBindings")) {
		t.Fatal("interactive MCP exposed an incorrect account directory")
	}
	meta := map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID, "callId": core.NewID()}
	denied("interactive wrong site", mcp(token, core.BrowserLoginAccountTool, map[string]any{"accountId": second, "targetOrigin": support}, meta))
	meta["callId"] = core.NewID()
	denied("interactive unknown account", mcp(token, core.BrowserLoginAccountTool, map[string]any{"accountId": core.NewID(), "targetOrigin": orders}, meta))
	callID := core.NewID()
	meta["callId"] = callID
	called := make(chan []byte, 1)
	loginArgs := map[string]any{"accountId": first, "targetOrigin": orders}
	go func() {
		called <- mcp(token, core.BrowserLoginAccountTool, loginArgs, meta)
	}()
	respond(lease, first, orders, callID)
	reply(<-called)
	// Invalidate one site's proof after opening the lease, keeping the pinned binding intact.
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET login_state=login_state #- ARRAY['sites',$2,$3,'proof']::text[] WHERE id=$1`, w.ID, first, orders); err != nil {
		t.Fatal(err)
	}
	denied("interactive revoked binding", mcp(token, core.BrowserLoginAccountTool, loginArgs, meta))
	args := map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID}
	if raw := mcp(token, "browser_session_close", args, nil); bytes.Contains(raw, []byte(`"isError":true`)) {
		t.Fatal("interactive MCP could not close")
	}
	manager("session.closed", map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID, "reason": "closed", "reclaimed": true})
	meta["callId"] = core.NewID()
	denied("interactive closed lease", mcp(token, core.BrowserLoginAccountTool, loginArgs, meta))

	enableWorkspaceLoginTestSkill(t)
	claim := func(workspace workspacedomain.Workspace, token string) authordomain.ExternalTask {
		t.Helper()
		if err := configureTestAuthorTarget(t, p, ctx, workspace.ID, "external"); err != nil {
			t.Fatal(err)
		}
		test, err := p.TestcaseService.CreateTest(ctx, workspace.ID, "訂單頁驗證", "")
		if err != nil {
			t.Fatal(err)
		}
		edit, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
		if err != nil {
			t.Fatal(err)
		}
		author, err := p.AuthorService.CreateAuthor(ctx, test.ID, edit.ID, "驗證這組帳號可以看到自己的訂單", edit.Draft.Revision)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Result struct {
				Structured struct{ Task authordomain.ExternalTask } `json:"structuredContent"`
			} `json:"result"`
		}
		raw := mcp(token, "task_claim", map[string]any{"requestId": core.NewID()}, nil)
		if json.Unmarshal(raw, &wire) != nil || wire.Result.Structured.Task.RunID != author.Run.ID || !core.ValidID(author.Run.ID) ||
			bytes.Contains(raw, []byte("secretRef")) || bytes.Contains(raw, []byte("accountBindings")) {
			t.Fatal("external claim did not return the queued task with redacted bindings")
		}
		return wire.Result.Structured.Task
	}
	_, claimToken, err := p.AccessService.CreateAgentToken(ctx, w.ID, "synthetic claim agent")
	if err != nil {
		t.Fatal(err)
	}
	task := claim(w, claimToken)
	if task.ContextBundle.WorkspaceContext == nil ||
		len(task.ContextBundle.WorkspaceContext.TestAccounts) != 2 || !slices.Contains(task.ContextBundle.Author.AllowedTools, core.BrowserLoginAccountTool) {
		t.Fatal("external claim did not retain its pinned account directory and tool")
	}
	callID = core.NewID()
	taskArgs := map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID, "callId": callID, "name": core.BrowserLoginAccountTool,
		"arguments": map[string]any{"accountId": second, "targetOrigin": support}}
	denied("claimed wrong site", mcp(claimToken, "task_tool_call", taskArgs, nil))
	taskArgs["arguments"] = map[string]any{"accountId": second, "targetOrigin": orders}
	go func() { called <- mcp(claimToken, "task_tool_call", taskArgs, nil) }()
	lease = open()
	respond(lease, second, orders, callID)
	reply(<-called)
	successfulCallID := callID
	callID = core.NewID()
	taskArgs["callId"] = callID
	go func() { called <- mcp(claimToken, "task_tool_call", taskArgs, nil) }()
	nextBrowserMessage(t, peer, "session.call")
	manager("session.reply", map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID,
		"callId": callID, "error": "tool_unavailable"})
	denied("claimed browser denial", <-called)
	denied("claimed browser denial replay", mcp(claimToken, "task_tool_call", taskArgs, nil))
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspace_secrets SET revoked_at=now() WHERE workspace_id=$1 AND role_id=$2`, w.ID, second); err != nil {
		t.Fatal(err)
	}
	taskArgs["callId"] = successfulCallID
	denied("claimed revoked account", mcp(claimToken, "task_tool_call", taskArgs, nil))

	guest, err := managedAuthorTestWorkspace(t, ctx, p, "訪客訂單")
	if err != nil {
		t.Fatal(err)
	}
	guestConfig := workspacedomain.WorkspaceConfig{Name: guest.Name, TimeoutMS: 60000,
		Targets: []workspacedomain.WorkspaceOrigin{{Name: "訂單", Origin: orders, TestScope: workspacedomain.TestScopeGuest}}, TestAccounts: []workspacedomain.TestAccount{}}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,canonical_config=$2 WHERE id=$1`,
		guest.ID, core.JSONText(guestConfig)); err != nil {
		t.Fatal(err)
	}
	_, guestToken, err := p.AccessService.CreateAgentToken(ctx, guest.ID, "synthetic guest agent")
	if err != nil {
		t.Fatal(err)
	}
	guestTask := claim(guest, guestToken)
	if slices.Contains(guestTask.ContextBundle.Author.AllowedTools, core.BrowserLoginAccountTool) {
		t.Fatal("guest task was offered the account login tool")
	}
	taskArgs["runId"], taskArgs["attemptId"], taskArgs["leaseId"], taskArgs["callId"] = guestTask.RunID, guestTask.AttemptID, guestTask.LeaseID, core.NewID()
	denied("guest claim without tool grant", mcp(guestToken, "task_tool_call", taskArgs, nil))
}

func enableWorkspaceLoginTestSkill(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	source := toolregistry.RepositoryFile("runtimes", "worker", "skills")
	if path := os.Getenv("WHIPPET_SKILLS_PATH"); path != "" {
		source = path
	}
	for _, skill := range []string{"test-author", "playwright-authoring"} {
		if err := os.CopyFS(filepath.Join(root, skill), os.DirFS(filepath.Join(source, skill))); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, "test-author", "manifest.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var manifest authordomain.SkillManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(manifest.DefaultTools, core.BrowserLoginAccountTool) {
		manifest.DefaultTools = append(manifest.DefaultTools, core.BrowserLoginAccountTool)
		if err := os.WriteFile(path, []byte(core.JSONText(manifest)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WHIPPET_SKILLS_PATH", root)
}
