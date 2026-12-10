//go:build integration

package server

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

	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestWLAWorkspaceLoginPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)})

	files, err := NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.Artifacts = files
	vault, err := NewSecretVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{39}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	p.WithWorkspace(workspacedomain.Config{Secrets: vault, WorkspaceLoginEnabled: true, CredentialTLS: true})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := NewEngine(p, log)
	defer engine.Close()
	peer := &browserTestPeer{messages: make(chan Envelope, 20)}
	caps := &NodeCapabilities{Version: 1, Engines: []string{"builtin"}, Skills: []string{"test-author"}, WorkerRevision: strings.Repeat("a", 64)}
	session, err := engine.AttachAuthenticatedManager(node.WithPrincipal(ctx, nodePrincipal{DeploymentToken: true}), "m7-test", peer, ManagerHello{Capacity: 2, GatewayAuthor: true}, caps, true)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Detach(session)
	heartbeat := func() {
		t.Helper()
		payload := map[string]any{
			"active": []ActiveAttempt{},
			"admin":  map[string]any{"freeSlots": 2},
		}
		if err := engine.Handle(ctx, session, NewEnvelope("heartbeat", "m7-test", "", "", payload)); err != nil {
			t.Fatal(err)
		}
		nextBrowserMessage(t, peer, "heartbeat_ack")
	}
	heartbeat()
	h := m7DBHarness{t, p, ctx, files}
	handler := NewAPI(p, files, engine, "fixture-manager", log).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil)
	call := func(method, path string, value any, want int) []byte {
		t.Helper()
		request := httptest.NewRequest(method, fixtureOrigin+path, strings.NewReader(jsonText(value)))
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
	loginSite := func(target string) SiteLogin {
		return SiteLogin{target, stringPointer("form"), stringPointer("https://auth.example/login"),
			&FormSelectors{UsernameSelector: "#user", PasswordSelector: "#password", SubmitSelector: "#login"},
			&SuccessCheck{target + "/protected", "#account"}}
	}
	config := WorkspaceConfig{
		Name: w.Name, Purpose: "檢查登入後頁面", BackgroundSummary: "兩站共用登入服務", TimeoutMS: 60000,
		Targets: []WorkspaceOrigin{{Name: "訂單", Origin: orders, TestScope: testScopeAuthenticated},
			{Name: "客服", Origin: support, TestScope: testScopeBoth}},
		Dependencies: []WorkspaceOrigin{{Name: "共用登入", Origin: "https://auth.example", Purpose: "login"}},
		TestAccounts: []TestAccount{{Name: "會員 A", Role: "會員", Sites: []SiteLogin{loginSite(orders), loginSite(support)}},
			{Name: "會員 B", Role: "會員", Sites: []SiteLogin{loginSite(orders)}}},
	}
	submission, err := p.CreateWorkspaceAuthor(ctx, w.ID, "設定測試帳號", w.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	author := h.claim(submission.Run.ID)
	h.upload(author, "author.json", jsonText(workspaceAuthorOutput{Message: "測試帳號提案", Proposal: &config}))
	h.complete(author, "succeeded")
	h.release()
	w, err = p.Workspace(ctx, w.ID)
	if err != nil || w.CurrentProposal == nil {
		t.Fatal("missing login proposal", err)
	}
	path := "/api/workspaces/" + w.ID
	proposal := *w.CurrentProposal
	proposalPath := path + "/proposals/" + proposal.ID
	selection := map[string]any{"baseRevision": w.Revision, "confirmed": true}
	call("POST", proposalPath+"/confirm-scope", selection, 200)
	for _, account := range proposal.Content.TestAccounts {
		id := stringValue(account.AccountID)
		body := map[string]any{"baseRevision": w.Revision, "expectedSecretVersion": 0, "username": "synthetic-user", "password": "synthetic-password"}
		var status AccountCredentialStatus
		read(call("PUT", proposalPath+"/test-accounts/"+id+"/credentials", body, 200), &status)
		if !status.Configured || workspacedomain.SecretVersion(status.SecretVersion) != 1 {
			t.Fatal("draft credential version was not saved")
		}
	}
	first, second := stringValue(proposal.Content.TestAccounts[0].AccountID), stringValue(proposal.Content.TestAccounts[1].AccountID)
	queue := func(account, target, requestID string) Run {
		t.Helper()
		var response struct{ Run Run }
		read(call("POST", proposalPath+"/verify-login", workspaceLoginRequest{w.Revision, requestID, account, target}, 202), &response)
		return response.Run
	}
	dispatch := func(run Run) (Envelope, LoginBinding) {
		t.Helper()
		if err := engine.Tick(ctx); err != nil {
			t.Fatal("verification was not dispatched", err)
		}
		wire := nextBrowserMessage(t, peer, "dispatch")
		var payload struct {
			Kind              string
			TestID            *string
			Script            string
			WorkspaceContext  *WorkspaceContext
			LoginVerification *LoginVerification
		}
		read(wire.Payload, &payload)
		if wire.Type != "dispatch" || wire.RunID != run.ID || payload.Kind != workspaceLoginVerificationKind || payload.TestID != nil || payload.Script != "" ||
			payload.LoginVerification == nil || payload.WorkspaceContext.SchemaVersion != "1" || len(payload.WorkspaceContext.RoleRefs) != 0 ||
			strings.Contains(string(wire.Payload), "synthetic-password") {
			t.Fatal("invalid dedicated login verification dispatch")
		}
		return wire, payload.LoginVerification.Binding
	}
	resolve := func(wire Envelope, binding LoginBinding, target string, want int) {
		t.Helper()
		body := AccountCredentialRequest{AccountID: binding.AccountID, TargetOrigin: target, SecretRef: binding.SecretRef, SecretVersion: binding.SecretVersion}
		raw := call("POST", "/api/manager/runs/"+wire.RunID+"/attempts/"+wire.AttemptID+"/credentials/resolve", body, want)
		if want == 200 {
			var response AccountCredentialResolution
			read(raw, &response)
			if response.AccountID != binding.AccountID || response.TargetOrigin != target || response.Password != "synthetic-password" {
				t.Fatal("resolver returned a different binding")
			}
		}
	}
	finish := func(wire Envelope, result Result) {
		t.Helper()
		frame := NewEnvelope("result", "m7-test", wire.RunID, wire.AttemptID, result)
		if err := engine.Handle(ctx, session, frame); err != nil {
			t.Fatal(err)
		}
		if err := engine.Handle(ctx, session, frame); err != nil {
			t.Fatal("exact result replay failed", err)
		}
		h.release()
	}
	verified := func(target string) Result {
		return Result{Status: "succeeded", LoginVerification: json.RawMessage(jsonText(map[string]any{
			"observedOrigin": target, "guest": "denied", "submitted": true, "authenticated": "selector_visible",
		}))}
	}
	requestID := NewID()
	orderRun := queue(first, orders, requestID)
	if queue(first, orders, requestID).ID != orderRun.ID {
		t.Fatal("verification retry created a second Run")
	}
	call("POST", proposalPath+"/verify-login", workspaceLoginRequest{w.Revision, requestID, first, support}, 409)
	wire, binding := dispatch(orderRun)
	resolve(wire, binding, support, 409)
	resolve(wire, binding, orders, 200)
	finish(wire, verified(orders))
	if response := call("POST", proposalPath+"/confirm", selection, 409); !strings.Contains(string(response), "workspace_setup_incomplete") {
		t.Fatal("shared service incorrectly satisfied both sites")
	}
	wire, binding = dispatch(queue(first, support, NewID()))
	resolve(wire, binding, support, 200)
	finish(wire, Result{Status: "succeeded", LoginVerification: json.RawMessage(`{"submitted":true}`)})
	var pending WorkspaceProposal
	read(call("GET", proposalPath, nil, 200), &pending)
	if !pending.SiteReadiness[0].Ready || pending.SiteReadiness[1].Ready ||
		stringValue(pending.SiteReadiness[1].Accounts[0].Reason) != "invalid_evidence" {
		t.Fatal("form submission was accepted as site evidence")
	}
	wire, binding = dispatch(queue(first, support, NewID()))
	resolve(wire, binding, support, 200)
	if err := engine.Handle(ctx, session, NewEnvelope("ack", "m7-test", wire.RunID, wire.AttemptID, struct{}{})); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/runs/"+wire.RunID+"/cancel", nil, 200)
	// The Node has no active process for the old attempt, but its success frame
	// is still in flight. Keep the old slot reserved and use the spare slot.
	heartbeat()
	replacement := queue(second, orders, NewID())
	if err := engine.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if cancelled := nextBrowserMessage(t, peer, "cancel"); cancelled.RunID != wire.RunID || cancelled.AttemptID != wire.AttemptID {
		t.Fatal("legacy cancellation changed the original attempt")
	}
	var replacementState Run
	read(call("GET", "/api/runs/"+replacement.ID, nil, 200), &replacementState)
	if replacementState.Status != "dispatched" {
		t.Fatalf("replacement login Run should use the spare legacy seat, got %s", replacementState.Status)
	}
	if occupied, err := p.Nodes.Occupancy(ctx, p.DB, "m7-test"); err != nil || occupied != 2 {
		t.Fatalf("both legacy attempts must retain their seats, occupied=%d: %v", occupied, err)
	}
	replacedWire, replacedBinding := dispatch(replacement)
	finish(wire, verified(support))
	var cancelled Run
	read(call("GET", "/api/runs/"+wire.RunID, nil, 200), &cancelled)
	read(call("GET", proposalPath, nil, 200), &pending)
	if cancelled.Status != "cancelled" || pending.SiteReadiness[1].Ready || stringValue(pending.SiteReadiness[1].Accounts[0].Reason) != "cancelled" {
		t.Fatal("late success after cancellation became evidence")
	}
	resolve(replacedWire, replacedBinding, orders, 200)
	finish(replacedWire, verified(orders))
	wire, binding = dispatch(queue(first, support, NewID()))
	resolve(wire, binding, support, 200)
	finish(wire, verified(support))
	call("POST", proposalPath+"/confirm", selection, 200)
	w, err = p.Workspace(ctx, w.ID)
	if err != nil || !w.SiteReadiness[0].Ready || !w.SiteReadiness[1].Ready || len(workspacedomain.ScopeContext(w).AccountBindings) != 3 {
		t.Fatal("could not apply qualifying evidence", err)
	}
	snapshot := workspacedomain.ScopeContext(w)
	if snapshot.SchemaVersion != "2" || len(snapshot.TestAccounts) != 2 || snapshot.TestAccounts[0].Role != snapshot.TestAccounts[1].Role ||
		snapshot.TestAccounts[0].AccountID == snapshot.TestAccounts[1].AccountID || workspacedomain.SnapshotAccountBinding(snapshot, w.ID, second, support) != nil {
		t.Fatal("same-role accounts or their site grants were conflated")
	}
	var patched Workspace
	read(call("PATCH", path+"/test-accounts/"+first, testAccountPatch{w.Revision, "會員 A", "會員", "查詢既有訂單"}, 200), &patched)
	if patched.Revision != w.Revision+1 || !patched.SiteReadiness[0].Ready || !patched.SiteReadiness[1].Ready {
		t.Fatal("description update invalidated verification")
	}
	conversation, err := p.WorkspaceConversation(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	followup, err := p.CreateWorkspaceAuthor(ctx, w.ID, "輪替會員 A 的測試帳密", patched.Revision, conversation.ContextRevision)
	if err != nil {
		t.Fatal(err)
	}
	author = h.claim(followup.Run.ID)
	h.upload(author, "author.json", jsonText(workspaceAuthorOutput{Message: "保留逐站設定", Proposal: patched.Settings}))
	h.complete(author, "succeeded")
	h.release()
	w, err = p.Workspace(ctx, w.ID)
	if err != nil || w.CurrentProposal == nil || !w.CurrentProposal.SiteReadiness[1].Ready {
		t.Fatal("unchanged formal evidence did not carry into the new proposal", err)
	}
	draftPath := path + "/proposals/" + w.CurrentProposal.ID
	call("PUT", draftPath+"/test-accounts/"+first+"/credentials",
		map[string]any{"baseRevision": w.Revision, "expectedSecretVersion": 1, "username": "synthetic-user", "password": "synthetic-new"}, 200)
	read(call("GET", draftPath, nil, 200), &pending)
	var official Workspace
	read(call("GET", path, nil, 200), &official)
	if !pending.SiteReadiness[0].Ready || pending.SiteReadiness[1].Ready || !official.SiteReadiness[1].Ready {
		t.Fatal("draft rotation affected formal or unrelated account evidence")
	}
	var listed struct{ Items []Workspace }
	read(call("GET", "/api/workspaces", nil, 200), &listed)
	index := slices.IndexFunc(listed.Items, func(item Workspace) bool { return item.ID == w.ID })
	if index < 0 || jsonText(listed.Items[index]) != jsonText(official) {
		t.Fatal("workspace list did not preserve separate draft and formal credential state")
	}
	call("POST", draftPath+"/cancel", map[string]any{"baseRevision": w.Revision, "confirmed": true}, 200)

	test, err := p.CreateTest(ctx, w.ID, "驗證登入帳號", "")
	if err != nil {
		t.Fatal(err)
	}
	edit, _, err := p.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.SaveDraft(ctx, test.ID, edit.ID, edit.Draft.Revision, "import { test } from '@playwright/test'; test('fixture', async () => {});")
	if err != nil {
		t.Fatal(err)
	}
	validation, err := p.ValidateDraft(ctx, test.ID, edit.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	assigned := h.claim(validation.ID)
	bound := workspacedomain.SnapshotAccountBinding(assigned.WorkspaceContext, w.ID, second, orders)
	if bound == nil {
		t.Fatal("normal validation Run did not pin the authorized account")
	}
	ordinary := Envelope{RunID: assigned.ID, AttemptID: assigned.AttemptID}
	resolve(ordinary, *bound, support, 409)
	resolve(ordinary, *bound, orders, 200)
	h.complete(assigned, "cancelled")
	h.release()

	verifyWorkspaceAccountMCP(t, ctx, p, engine, session, peer, handler, patched, first, second, orders, support)
}

func verifyWorkspaceAccountMCP(t *testing.T, ctx context.Context, p *Postgres, engine *Engine, session *Session, peer *browserTestPeer, handler http.Handler,
	w Workspace, first, second, orders, support string) {
	t.Helper()
	registry, err := loadToolRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Tool(browserLoginAccountTool); !ok {
		t.Log("set WHIPPET_TOOL_REGISTRY_PATH to registry 17.0 for account tool coverage")
		return
	}
	runFixtureBrowserLeases(t, ctx, p, "m7-test", engine)
	_, token, err := p.CreateAgentToken(ctx, w.ID, "synthetic interactive agent")
	if err != nil {
		t.Fatal(err)
	}
	mcp := func(token, name string, args, meta map[string]any) []byte {
		params := map[string]any{"name": name, "arguments": args}
		if meta != nil {
			params["_meta"] = map[string]any{"whippet": meta}
		}
		body := jsonText(map[string]any{"jsonrpc": "2.0", "method": "tools/call", "id": 1, "params": params})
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
		if err := engine.Handle(ctx, session, NewEnvelope(kind, session.ManagerID(), "", "", payload)); err != nil {
			t.Fatal(err)
		}
	}
	open := func() BrowserLease {
		t.Helper()
		wire := nextBrowserMessage(t, peer, "session.open")
		var payload struct {
			SessionID    string
			LeaseID      string
			AllowedTools []string
		}
		if json.Unmarshal(wire.Payload, &payload) != nil || !slices.Contains(payload.AllowedTools, browserLoginAccountTool) {
			t.Fatal("trusted session omitted pinned login tool")
		}
		manager("session.ready", map[string]string{"sessionId": payload.SessionID, "leaseId": payload.LeaseID})
		return BrowserLease{SessionID: payload.SessionID, LeaseID: payload.LeaseID}
	}
	resolve := func(lease BrowserLease, account, target, callID string, want int) {
		t.Helper()
		body := jsonText(map[string]string{"accountId": account, "targetOrigin": target, "callId": callID})
		url := fixtureOrigin + "/api/manager/browser-sessions/" + lease.SessionID + "/leases/" + lease.LeaseID + "/credentials/resolve"
		request := httptest.NewRequest("POST", url, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer fixture-manager")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("session broker returned %d, want %d", response.Code, want)
		}
		if want == 200 {
			var value BrowserSessionAccountCredentials
			if json.Unmarshal(response.Body.Bytes(), &value) != nil || value.CallID != callID || value.AccountID != account ||
				value.TargetOrigin != target || value.Password != "synthetic-password" {
				t.Fatal("session broker returned a different binding")
			}
		}
	}
	respond := func(lease BrowserLease, account, target, callID string) {
		t.Helper()
		wire := nextBrowserMessage(t, peer, "session.call")
		var payload struct {
			SessionID string
			LeaseID   string
			CallID    string
			Name      string
		}
		if json.Unmarshal(wire.Payload, &payload) != nil || payload.Name != browserLoginAccountTool || payload.CallID != callID ||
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
	go func() { opened <- mcp(token, "browser_session_open", map[string]any{"requestId": NewID()}, nil) }()
	lease := open()
	if raw := <-opened; !bytes.Contains(raw, []byte(`"testAccounts":[`)) || !bytes.Contains(raw, []byte(`"查詢既有訂單"`)) ||
		bytes.Contains(raw, []byte("secretRef")) || bytes.Contains(raw, []byte("accountBindings")) {
		t.Fatal("interactive MCP exposed an incorrect account directory")
	}
	meta := map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID, "callId": NewID()}
	denied("interactive wrong site", mcp(token, browserLoginAccountTool, map[string]any{"accountId": second, "targetOrigin": support}, meta))
	meta["callId"] = NewID()
	denied("interactive unknown account", mcp(token, browserLoginAccountTool, map[string]any{"accountId": NewID(), "targetOrigin": orders}, meta))
	callID := NewID()
	meta["callId"] = callID
	called := make(chan []byte, 1)
	loginArgs := map[string]any{"accountId": first, "targetOrigin": orders}
	go func() {
		called <- mcp(token, browserLoginAccountTool, loginArgs, meta)
	}()
	respond(lease, first, orders, callID)
	reply(<-called)
	// Invalidate one site's proof after opening the lease, keeping the pinned binding intact.
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET login_state=login_state #- ARRAY['sites',$2,$3,'proof']::text[] WHERE id=$1`, w.ID, first, orders); err != nil {
		t.Fatal(err)
	}
	denied("interactive revoked binding", mcp(token, browserLoginAccountTool, loginArgs, meta))
	args := map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID}
	if raw := mcp(token, "browser_session_close", args, nil); bytes.Contains(raw, []byte(`"isError":true`)) {
		t.Fatal("interactive MCP could not close")
	}
	manager("session.closed", map[string]any{"sessionId": lease.SessionID, "leaseId": lease.LeaseID, "reason": "closed", "reclaimed": true})
	meta["callId"] = NewID()
	denied("interactive closed lease", mcp(token, browserLoginAccountTool, loginArgs, meta))

	enableWorkspaceLoginTestSkill(t)
	claim := func(workspace Workspace, token string) ExternalTask {
		t.Helper()
		if err := configureTestAuthorTarget(t, p, ctx, workspace.ID, "external"); err != nil {
			t.Fatal(err)
		}
		test, err := p.CreateTest(ctx, workspace.ID, "訂單頁驗證", "")
		if err != nil {
			t.Fatal(err)
		}
		edit, _, err := p.StartEditingSession(ctx, test.ID)
		if err != nil {
			t.Fatal(err)
		}
		author, err := p.CreateAuthor(ctx, test.ID, edit.ID, "驗證這組帳號可以看到自己的訂單", edit.Draft.Revision)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Result struct {
				Structured struct{ Task ExternalTask } `json:"structuredContent"`
			} `json:"result"`
		}
		raw := mcp(token, "task_claim", map[string]any{"requestId": NewID()}, nil)
		if json.Unmarshal(raw, &wire) != nil || wire.Result.Structured.Task.RunID != author.Run.ID || !ValidID(author.Run.ID) ||
			bytes.Contains(raw, []byte("secretRef")) || bytes.Contains(raw, []byte("accountBindings")) {
			t.Fatal("external claim did not return the queued task with redacted bindings")
		}
		return wire.Result.Structured.Task
	}
	_, claimToken, err := p.CreateAgentToken(ctx, w.ID, "synthetic claim agent")
	if err != nil {
		t.Fatal(err)
	}
	task := claim(w, claimToken)
	if task.ContextBundle.WorkspaceContext == nil ||
		len(task.ContextBundle.WorkspaceContext.TestAccounts) != 2 || !slices.Contains(task.ContextBundle.Author.AllowedTools, browserLoginAccountTool) {
		t.Fatal("external claim did not retain its pinned account directory and tool")
	}
	callID = NewID()
	taskArgs := map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID, "callId": callID, "name": browserLoginAccountTool,
		"arguments": map[string]any{"accountId": second, "targetOrigin": support}}
	denied("claimed wrong site", mcp(claimToken, "task_tool_call", taskArgs, nil))
	taskArgs["arguments"] = map[string]any{"accountId": second, "targetOrigin": orders}
	go func() { called <- mcp(claimToken, "task_tool_call", taskArgs, nil) }()
	lease = open()
	respond(lease, second, orders, callID)
	reply(<-called)
	successfulCallID := callID
	callID = NewID()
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
	guestConfig := WorkspaceConfig{Name: guest.Name, TimeoutMS: 60000,
		Targets: []WorkspaceOrigin{{Name: "訂單", Origin: orders, TestScope: testScopeGuest}}, TestAccounts: []TestAccount{}}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,canonical_config=$2 WHERE id=$1`,
		guest.ID, jsonText(guestConfig)); err != nil {
		t.Fatal(err)
	}
	_, guestToken, err := p.CreateAgentToken(ctx, guest.ID, "synthetic guest agent")
	if err != nil {
		t.Fatal(err)
	}
	guestTask := claim(guest, guestToken)
	if slices.Contains(guestTask.ContextBundle.Author.AllowedTools, browserLoginAccountTool) {
		t.Fatal("guest task was offered the account login tool")
	}
	taskArgs["runId"], taskArgs["attemptId"], taskArgs["leaseId"], taskArgs["callId"] = guestTask.RunID, guestTask.AttemptID, guestTask.LeaseID, NewID()
	denied("guest claim without tool grant", mcp(guestToken, "task_tool_call", taskArgs, nil))
}

func enableWorkspaceLoginTestSkill(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	source := repositoryFile("runtimes", "worker", "skills")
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
	var manifest SkillManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(manifest.DefaultTools, browserLoginAccountTool) {
		manifest.DefaultTools = append(manifest.DefaultTools, browserLoginAccountTool)
		if err := os.WriteFile(path, []byte(jsonText(manifest)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WHIPPET_SKILLS_PATH", root)
}
