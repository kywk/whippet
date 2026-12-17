//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/whippet/whippet/services/server/internal/node"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type bridgeFlow struct {
	p     *services
	ctx   context.Context
	ws    workspacedomain.Workspace
	src   string
	svc   *bridge.Service
	super agentaccess.Actor
}

func newBridgeFlow(t *testing.T) *bridgeFlow {
	t.Helper()
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})
	ws, err := p.WorkspaceService.CreateWorkspace(ctx, "Bridge flow")
	if err != nil {
		t.Fatal(err)
	}
	return bridgeFlowOn(t, p, ctx, ws)
}

// bridgeFlowOn attaches an external Bridge source (qa-author, workspace-setup) to an existing workspace.
func bridgeFlowOn(t *testing.T, p *services, ctx context.Context, ws workspacedomain.Workspace) *bridgeFlow {
	t.Helper()
	router := agentaccess.NewService(p.DB)
	p.AgentRouter = router
	p.WithAuthor()
	super := agentaccess.Actor{ID: "fx-super", Site: core.SuperAdmin}
	src, err := router.CreateSource(ctx, super, agentaccess.CreateSourceInput{Kind: agentaccess.KindExternal, Name: "ext", Enabled: true, Roles: []agentaccess.Role{agentaccess.RoleWorkspaceSetup, agentaccess.RoleQAAuthor}})
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"workspace-setup", "qa-author"} {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,$3)`, src.ID, ws.ID, role); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"workspace-setup", "qa-author"} {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO role_assignments(workspace_id,role,source_id,state) VALUES($1,$2,$3,'assigned') ON CONFLICT (workspace_id,role) DO UPDATE SET source_id=$3,state='assigned'`, ws.ID, role, src.ID); err != nil {
			t.Fatal(err)
		}
	}
	return &bridgeFlow{p: p, ctx: ctx, ws: ws, src: src.ID, svc: p.bridgeService(), super: super}
}

func (f *bridgeFlow) interview(t *testing.T, text string) string {
	t.Helper()
	w, err := f.p.WorkspaceService.Workspace(f.ctx, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.p.WorkspaceService.WorkspaceConversation(f.ctx, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := f.p.AuthorService.CreateWorkspaceAuthor(f.ctx, f.ws.ID, text, w.Revision, c.ContextRevision)
	if err != nil {
		t.Fatal(err)
	}
	return sub.Run.ID
}

func (f *bridgeFlow) pairBridge(t *testing.T) (bridge.Instance, string) {
	t.Helper()
	pr, err := f.svc.CreatePairing(f.ctx, f.super, f.src, "", "https://w.test", bridge.PairingRequest{RequestID: "rq-" + core.NewID(), Roles: []string{"workspace-setup", "qa-author"}, WorkspaceIDs: []string{f.ws.ID}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.Pair(f.ctx, "10.1.1.1", bridge.PairRequest{Code: pr.Code, InstallationID: "inst-" + core.NewID(), Version: "0.1.0", Capacity: 1, Capabilities: bridge.Capabilities{Skills: []string{"workspace-author"}, Browsers: []string{}}})
	if err != nil {
		t.Fatal(err)
	}
	in, err := f.svc.Authenticate(f.ctx, res.Credential)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.p.DB.ExecContext(f.ctx, `INSERT INTO execution_policies(id,workspace_id,instance_id,revision,stages) VALUES($1,$2,$3,1,ARRAY['explore','script_trial','validate','repair'])`, core.NewID(), f.ws.ID, in.ID); err != nil {
		t.Fatal(err)
	}
	if err = agentaccess.TestSeedValidProbe(f.ctx, f.p.DB, f.ws.ID, in.ID); err != nil {
		t.Fatal(err)
	}
	return in, res.Credential
}

func (f *bridgeFlow) runState(t *testing.T, id string) (status string) {
	t.Helper()
	if err := f.p.DB.QueryRowContext(f.ctx, `SELECT status FROM runs WHERE id=$1`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return
}

func (f *bridgeFlow) assistantMessages(t *testing.T) (n int) {
	t.Helper()
	if err := f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM messages WHERE role='assistant' AND run_id IS NOT NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return
}

// Web interview -> Bridge pair/check-in/claim -> one tool call (resend runs once)
// -> candidate submit applies through the shared completion path.
func TestBridgeFlowInterviewToSubmit(t *testing.T) {
	f := newBridgeFlow(t)
	in, _ := f.pairBridge(t)
	run := f.interview(t, "請確認設定範圍。")
	var kind, exec, inst string
	if err := f.p.DB.QueryRowContext(f.ctx, `SELECT source_kind,execution,coalesce(instance_id::text,'') FROM agent_dispatches WHERE run_id=$1`, run).Scan(&kind, &exec, &inst); err != nil {
		t.Fatal(err)
	}
	if kind != "external" || exec != "delegated" || inst != in.ID {
		t.Fatalf("route %s %s %s", kind, exec, inst)
	}
	var gw int
	f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM gateway_author_dispatches`).Scan(&gw)
	if gw != 0 || f.runState(t, run) != "queued" {
		t.Fatalf("gateway rows=%d status=%s", gw, f.runState(t, run))
	}
	if _, err := f.svc.CheckIn(f.ctx, in, bridge.CheckInRequest{InstanceID: in.ID, Version: "0.1.0", EnvironmentHash: "sha256:seed", Skills: []string{}, Browsers: []string{"chromium"}, Capacity: 1}); err != nil {
		t.Fatal(err)
	}
	cl, err := f.svc.Claim(f.ctx, in, bridge.ClaimRequest{RequestID: "claim-flow-1", AvailableSlots: 1})
	if err != nil || cl.Lease == nil || cl.Lease.RunID != run {
		t.Fatalf("%+v %v", cl, err)
	}
	var task struct {
		ContextBundle struct {
			Author struct {
				SkillID string `json:"skillId"`
			} `json:"author"`
		} `json:"contextBundle"`
	}
	if json.Unmarshal(cl.Task, &task) != nil || task.ContextBundle.Author.SkillID != "workspace-author" {
		t.Fatalf("task %s", cl.Task)
	}
	l := cl.Lease
	if len(l.AllowedTools) == 0 {
		t.Fatal("lease carries no tools")
	}
	tool := l.AllowedTools[0]
	call := bridge.ToolRequest{LeaseID: l.LeaseID, Generation: l.Generation, CallID: "call-flow-1", Tool: tool, Arguments: json.RawMessage(`{"cursor":null}`)}
	r1, err1 := f.svc.Tool(f.ctx, in, l.AttemptID, call)
	r2, err2 := f.svc.Tool(f.ctx, in, l.AttemptID, call)
	if err1 != nil && err2 != nil {
		t.Fatalf("tool %s: %v / %v", tool, err1, err2)
	}
	if err1 == nil && err2 == nil && (r1.ReceiptID != r2.ReceiptID || !r2.Replayed) {
		t.Fatalf("resend must replay: %+v %+v", r1, r2)
	}
	var receipts int
	f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM delivery_receipts WHERE action=$1`, "tool@"+l.AttemptID).Scan(&receipts)
	if receipts != 1 {
		t.Fatalf("receipts=%d", receipts)
	}
	sub, err := f.svc.Submit(f.ctx, in, l.AttemptID, bridge.SubmitRequest{SubmitID: "sub-flow-1", LeaseID: l.LeaseID, Generation: l.Generation, Kind: "candidate", Output: json.RawMessage(`{"message":"範圍已確認。"}`)})
	if err != nil || sub.State != "accepted" {
		t.Fatalf("%+v %v", sub, err)
	}
	if st := f.runState(t, run); st != "succeeded" {
		t.Fatalf("run %s", st)
	}
	if n := f.assistantMessages(t); n != 1 {
		t.Fatalf("assistant messages=%d", n)
	}
	again, err := f.svc.Submit(f.ctx, in, l.AttemptID, bridge.SubmitRequest{SubmitID: "sub-flow-1", LeaseID: l.LeaseID, Generation: l.Generation, Kind: "candidate", Output: json.RawMessage(`{"message":"範圍已確認。"}`)})
	if err != nil || !again.Replayed || f.assistantMessages(t) != 1 {
		t.Fatalf("resubmit must not apply twice: %+v %v", again, err)
	}
}

// A late submit after the Run was cancelled neither applies nor rewrites the Run.
func TestBridgeFlowCancelThenLateSubmit(t *testing.T) {
	f := newBridgeFlow(t)
	in, _ := f.pairBridge(t)
	run := f.interview(t, "請整理設定。")
	cl, err := f.svc.Claim(f.ctx, in, bridge.ClaimRequest{RequestID: "claim-flow-2", AvailableSlots: 1})
	if err != nil || cl.Lease == nil {
		t.Fatalf("%+v %v", cl, err)
	}
	l := cl.Lease
	if _, err = f.p.RunService.Cancel(f.ctx, run); err != nil {
		t.Fatal(err)
	}
	hb, err := f.svc.Heartbeat(f.ctx, in, l.AttemptID, bridge.HeartbeatRequest{LeaseID: l.LeaseID, Generation: l.Generation})
	if err != nil || !hb.CancelRequested {
		t.Fatalf("cancel must reach the Bridge: %+v %v", hb, err)
	}
	_, err = f.svc.Submit(f.ctx, in, l.AttemptID, bridge.SubmitRequest{SubmitID: "sub-flow-late", LeaseID: l.LeaseID, Generation: l.Generation, Kind: "candidate", Output: json.RawMessage(`{"message":"遲到的結果"}`)})
	if agentaccess.CodeOf(err) != "lease_stale" {
		t.Fatalf("late submit: %v", err)
	}
	if f.assistantMessages(t) != 0 {
		t.Fatal("late result reached the conversation")
	}
	if _, err = f.svc.Release(f.ctx, in, l.AttemptID, bridge.ReleaseRequest{LeaseID: l.LeaseID, Generation: l.Generation, Stopped: true, Cleanup: "clean"}); err != nil {
		t.Fatal(err)
	}
	if st := f.runState(t, run); st != "cancelled" {
		t.Fatalf("run %s", st)
	}
}

// Without a paired Bridge, the external route is pulled by an MCP token and the
// same completion path applies the candidate once.
func TestBridgeFlowMCPPullSameCompletion(t *testing.T) {
	f := newBridgeFlow(t)
	run := f.interview(t, "請確認設定範圍。")
	var exec string
	var inst sql.NullString
	f.p.DB.QueryRowContext(f.ctx, `SELECT execution,instance_id FROM agent_dispatches WHERE run_id=$1`, run).Scan(&exec, &inst)
	if exec != "managed" || inst.Valid {
		t.Fatalf("expected MCP-pull route, got %s %v", exec, inst)
	}
	token, _, err := f.p.AccessService.CreateAgentToken(f.ctx, f.ws.ID, "mcp agent")
	if err != nil {
		t.Fatal(err)
	}
	task, err := f.p.AuthorService.ClaimExternalAuthor(f.ctx, token, core.NewID())
	if err != nil || task == nil || task.RunID != run {
		t.Fatalf("%+v %v", task, err)
	}
	var gw int
	f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM gateway_author_dispatches`).Scan(&gw)
	if gw != 0 {
		t.Fatal("MCP claim created Gateway rows")
	}
	submit := core.NewID()
	if _, err = f.p.AuthorService.SubmitExternalAuthor(f.ctx, token, task.RunID, task.AttemptID, task.LeaseID, submit, []byte(`{"message":"範圍已確認。"}`)); err != nil {
		t.Fatal(err)
	}
	if f.runState(t, run) != "succeeded" || f.assistantMessages(t) != 1 {
		t.Fatalf("run %s messages %d", f.runState(t, run), f.assistantMessages(t))
	}
}

// An unclaimed external Run fails with a readable reason once the wait is over.
func TestBridgeFlowUnclaimedTimesOut(t *testing.T) {
	f := newBridgeFlow(t)
	f.pairBridge(t)
	run := f.interview(t, "請確認設定範圍。")
	f.svc.ClaimWait = 1
	if _, err := f.p.DB.ExecContext(f.ctx, `ALTER TABLE runs DISABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.DB.ExecContext(f.ctx, `UPDATE runs SET created_at=now()-interval '6 minutes' WHERE id=$1`, run); err != nil {
		t.Fatal(err)
	}
	f.p.DB.ExecContext(f.ctx, `ALTER TABLE runs ENABLE TRIGGER USER`)
	f.svc.ClaimWait = bridge.DefaultClaimWait
	if err := f.svc.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	var st, msg string
	f.p.DB.QueryRowContext(f.ctx, `SELECT status,error FROM runs WHERE id=$1`, run).Scan(&st, &msg)
	if st != "timed_out" || msg == "" {
		t.Fatalf("%s %q", st, msg)
	}
}

type seatFlow struct {
	*bridgeFlow
	engine  interface{ Tick(context.Context) error }
	peer    *browserTestPeer
	in      bridge.Instance
	lease   *bridge.Lease
	run     string
	session string
	call    bridge.ToolRequest
}

// openSeat drives one Bridge browser call end to end against a fake Manager:
// the first call leases a Manager seat, then the Manager replies.
func openSeat(t *testing.T, corgi ...bool) *seatFlow {
	t.Helper()
	withCorgi := len(corgi) == 0 || corgi[0]
	f := newBridgeFlow(t)
	p, ctx := f.p, f.ctx
	config := workspacedomain.WorkspaceConfig{Name: "Bridge flow", Targets: []workspacedomain.WorkspaceOrigin{{Name: "synthetic", Origin: "https://bridge.invalid"}}, Dependencies: []workspacedomain.WorkspaceOrigin{}, ExcludedOrigins: []string{}, LoginRoles: []workspacedomain.WorkspaceRole{}, TimeoutMS: 15000}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,canonical_config=$2 WHERE id=$1`, f.ws.ID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	if withCorgi {
		if err := configureTestAuthorTarget(t, p, ctx, f.ws.ID, "builtin"); err != nil {
			t.Fatal(err)
		}
	} else if p.Corgi.Configured() {
		t.Fatal("fixture must run without Corgi")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(p, log)
	peer := &browserTestPeer{messages: make(chan core.Envelope, 32)}
	if withCorgi {
		runFixtureBrowserLeases(t, ctx, p, "bridge-seat-mgr", engine)
	}
	session, err := engine.AttachAuthenticatedManager(node.WithPrincipal(ctx, node.Principal{DeploymentToken: true}), "bridge-seat-mgr", peer, core.ManagerHello{Capacity: 1, GatewayAuthor: true}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Detach(session) })
	if err = engine.Handle(ctx, session, core.NewEnvelope("heartbeat", "bridge-seat-mgr", "", "", map[string]any{"active": []any{}, "sessions": []any{}})); err != nil {
		t.Fatal(err)
	}
	nextBrowserMessage(t, peer, "heartbeat_ack")
	newMCPService(p, engine) // wires the shared claim-scoped tool core

	in, _ := f.pairBridge(t)
	run := f.interview(t, "請確認設定範圍。")
	cl, err := f.svc.Claim(ctx, in, bridge.ClaimRequest{RequestID: "claim-seat", AvailableSlots: 1})
	if err != nil || cl.Lease == nil {
		t.Fatalf("%+v %v", cl, err)
	}
	l := cl.Lease
	hasBrowser := false
	for _, tool := range l.AllowedTools {
		hasBrowser = hasBrowser || tool == "browser_snapshot"
	}
	if !hasBrowser {
		t.Fatalf("lease lacks browser tools: %v", l.AllowedTools)
	}
	call := bridge.ToolRequest{LeaseID: l.LeaseID, Generation: l.Generation, CallID: "seat-call-1", Tool: "browser_snapshot", Arguments: json.RawMessage(`{}`)}
	done := make(chan error, 1)
	go func() { _, err := f.svc.Tool(ctx, in, l.AttemptID, call); done <- err }()
	var open core.Envelope
	select {
	case open = <-peer.messages:
	case err := <-done:
		t.Fatalf("tool ended before opening a seat: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("no session.open")
	}
	var op struct {
		SessionID string `json:"sessionId"`
		LeaseID   string `json:"leaseId"`
	}
	if json.Unmarshal(open.Payload, &op) != nil || !core.ValidID(op.SessionID) {
		t.Fatal("open carried no lease")
	}
	if err = engine.Handle(ctx, session, core.NewEnvelope("session.ready", "bridge-seat-mgr", "", "", map[string]string{"sessionId": op.SessionID, "leaseId": op.LeaseID})); err != nil {
		t.Fatal(err)
	}
	callWire := nextBrowserMessage(t, peer, "session.call")
	var cp struct {
		CallID string `json:"callId"`
	}
	json.Unmarshal(callWire.Payload, &cp)
	if err = engine.Handle(ctx, session, core.NewEnvelope("session.reply", "bridge-seat-mgr", "", "", map[string]any{"sessionId": op.SessionID, "leaseId": op.LeaseID, "callId": cp.CallID, "result": map[string]any{"snapshot": "synthetic"}})); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatalf("browser tool: %v", err)
	}
	return &seatFlow{bridgeFlow: f, engine: engine, peer: peer, in: in, lease: l, run: run, session: op.SessionID, call: call}
}

// seatReclaimed asserts the seat lease is closing, its hidden Token revoked and
// the Manager told to close it.
func (f *seatFlow) seatReclaimed(t *testing.T) {
	t.Helper()
	var state string
	f.p.DB.QueryRowContext(f.ctx, `SELECT state FROM agent_browser_leases WHERE session_id=$1`, f.session).Scan(&state)
	var revoked bool
	f.p.DB.QueryRowContext(f.ctx, `SELECT revoked_at IS NOT NULL FROM agent_tokens WHERE seat AND workspace_id=$1`, f.ws.ID).Scan(&revoked)
	if state != "closing" || !revoked {
		t.Fatalf("seat state=%s revoked=%v", state, revoked)
	}
	if err := f.engine.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for closed := false; !closed; {
		select {
		case m := <-f.peer.messages:
			closed = m.Type == "session.close"
		case <-deadline:
			t.Fatal("Manager was never told to close the seat")
		}
	}
}

// Browser tools from a Bridge lease go through the same managed browser lease
// MCP uses: a Manager seat is leased on first use and calls dedupe on the callId.
func TestBridgeFlowBrowserSeat(t *testing.T) {
	f := openSeat(t)
	p, ctx := f.p, f.ctx
	if _, err := f.svc.Tool(ctx, f.in, f.lease.AttemptID, f.call); err != nil {
		t.Fatal(err) // resend replays the receipt
	}
	select {
	case m := <-f.peer.messages:
		t.Fatalf("resend reached the Manager: %s", m.Type)
	default:
	}
	var leases, seatTokens, listed int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_browser_leases WHERE author_run_id=$1`, f.run).Scan(&leases)
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_tokens WHERE seat AND workspace_id=$1`, f.ws.ID).Scan(&seatTokens)
	if toks, err := p.AccessService.AgentTokens(ctx, f.ws.ID); err == nil {
		listed = len(toks)
	}
	if leases != 1 || seatTokens != 1 || listed != 0 {
		t.Fatalf("leases=%d seat tokens=%d listed=%d", leases, seatTokens, listed)
	}
}

// Cancel, revoke and lease expiry each give the Manager seat back; none waits
// for the 30 minute browser deadline.
func TestBridgeFlowSeatReclaimedOnCancel(t *testing.T) {
	f := openSeat(t)
	if _, err := f.p.RunService.Cancel(f.ctx, f.run); err != nil {
		t.Fatal(err)
	}
	if hb, err := f.svc.Heartbeat(f.ctx, f.in, f.lease.AttemptID, bridge.HeartbeatRequest{LeaseID: f.lease.LeaseID, Generation: f.lease.Generation}); err != nil || !hb.CancelRequested {
		t.Fatalf("%+v %v", hb, err)
	}
	f.seatReclaimed(t)
	next := f.call
	next.CallID = "seat-call-2"
	if _, err := f.svc.Tool(f.ctx, f.in, f.lease.AttemptID, next); err == nil {
		t.Fatal("tool call accepted after cancel")
	}
}

func TestBridgeFlowSeatReclaimedOnRevoke(t *testing.T) {
	f := openSeat(t)
	if _, err := f.svc.Revoke(f.ctx, f.super, f.src, "", f.in.ID, "rv-seat-1"); err != nil {
		t.Fatal(err)
	}
	f.seatReclaimed(t)
}

func TestBridgeFlowSeatReclaimedOnExpiry(t *testing.T) {
	f := openSeat(t)
	if _, err := f.p.DB.ExecContext(f.ctx, `UPDATE dispatch_attempts SET lease_expires_at=now()-interval '1 second',deadline_at=now()-interval '1 second' WHERE attempt_id=$1`, f.lease.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Sweep(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.seatReclaimed(t)
	if st := f.runState(t, f.run); st != "timed_out" {
		t.Fatalf("run %s", st)
	}
}

// Without any Corgi configuration the managed browser still works: the seat
// comes from the local Manager and the Workspace grant, and every refusal has an
// explicit code.
func TestBridgeFlowBrowserSeatWithoutCorgi(t *testing.T) {
	f := openSeat(t, false)
	p, ctx := f.p, f.ctx
	var leases int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_browser_leases WHERE author_run_id=$1 AND manager_id='bridge-seat-mgr'`, f.run).Scan(&leases)
	var gw int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM gateway_author_dispatches`).Scan(&gw)
	if leases != 1 || gw != 0 {
		t.Fatalf("leases=%d gateway rows=%d", leases, gw)
	}
	// Cancelling still gives the seat back without Corgi.
	if _, err := p.RunService.Cancel(ctx, f.run); err != nil {
		t.Fatal(err)
	}
	if hb, err := f.svc.Heartbeat(ctx, f.in, f.lease.AttemptID, bridge.HeartbeatRequest{LeaseID: f.lease.LeaseID, Generation: f.lease.Generation}); err != nil || !hb.CancelRequested {
		t.Fatalf("%+v %v", hb, err)
	}
	f.seatReclaimed(t)
}

// With no browser-capable Manager online the Bridge gets an explicit,
// retryable code instead of an opaque tool_failed.
func TestBridgeFlowBrowserUnavailableHasExplicitCode(t *testing.T) {
	f := newBridgeFlow(t)
	p, ctx := f.p, f.ctx
	config := workspacedomain.WorkspaceConfig{Name: "Bridge flow", Targets: []workspacedomain.WorkspaceOrigin{{Name: "synthetic", Origin: "https://bridge.invalid"}}, Dependencies: []workspacedomain.WorkspaceOrigin{}, ExcludedOrigins: []string{}, LoginRoles: []workspacedomain.WorkspaceRole{}, TimeoutMS: 15000}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,canonical_config=$2 WHERE id=$1`, f.ws.ID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	if p.Corgi.Configured() {
		t.Fatal("fixture must run without Corgi")
	}
	newMCPService(p, newFixtureEngine(p, slog.New(slog.NewTextHandler(io.Discard, nil))))
	in, _ := f.pairBridge(t)
	f.interview(t, "請確認設定範圍。")
	cl, err := f.svc.Claim(ctx, in, bridge.ClaimRequest{RequestID: "claim-nomgr", AvailableSlots: 1})
	if err != nil || cl.Lease == nil {
		t.Fatalf("%+v %v", cl, err)
	}
	l := cl.Lease
	_, err = f.svc.Tool(ctx, in, l.AttemptID, bridge.ToolRequest{LeaseID: l.LeaseID, Generation: l.Generation, CallID: "nomgr-1", Tool: "browser_snapshot", Arguments: json.RawMessage(`{}`)})
	if agentaccess.CodeOf(err) != "browser_unavailable" {
		t.Fatalf("want browser_unavailable, got %v", err)
	}
	var seats int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_browser_leases WHERE author_run_id=$1`, l.RunID).Scan(&seats)
	if seats != 0 {
		t.Fatalf("a refused call left %d leases", seats)
	}
}

// test-author through a Bridge lease: interview -> candidate script submitted ->
// the draft revision advances through the shared completion path.
func TestBridgeFlowTestAuthorUpdatesDraft(t *testing.T) {
	f := newBridgeFlow(t)
	p, ctx := f.p, f.ctx
	test, err := p.TestcaseService.CreateTest(ctx, f.ws.ID, "bridge draft", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	d, err := p.TestcaseService.SaveDraft(ctx, test.ID, sess.ID, sess.Draft.Revision, "// old script")
	if err != nil {
		t.Fatal(err)
	}
	in, _ := f.pairBridge(t)
	sub, err := p.AuthorService.CreateAuthor(ctx, test.ID, sess.ID, "請把標題檢查寫進腳本。", d.Revision)
	if err != nil {
		t.Fatal(err)
	}
	var kind, exec string
	if err = p.DB.QueryRowContext(ctx, `SELECT source_kind,execution FROM agent_dispatches WHERE run_id=$1`, sub.Run.ID).Scan(&kind, &exec); err != nil || kind != "external" || exec != "delegated" {
		t.Fatalf("route %s %s %v", kind, exec, err)
	}
	cl, err := f.svc.Claim(ctx, in, bridge.ClaimRequest{RequestID: "claim-draft", AvailableSlots: 1})
	if err != nil || cl.Lease == nil || cl.Lease.RunID != sub.Run.ID {
		t.Fatalf("%+v %v", cl, err)
	}
	l := cl.Lease
	out := json.RawMessage(`{"message":"已加入標題檢查。","script":"// new script\nawait page.title();","requestValidation":false}`)
	res, err := f.svc.Submit(ctx, in, l.AttemptID, bridge.SubmitRequest{SubmitID: "sub-draft-1", LeaseID: l.LeaseID, Generation: l.Generation, Kind: "candidate", Output: out})
	if err != nil || res.State != "accepted" {
		t.Fatalf("%+v %v", res, err)
	}
	var script string
	var revision int
	if err = p.DB.QueryRowContext(ctx, `SELECT r.script,d.current_revision FROM drafts d JOIN draft_revisions r ON r.test_id=d.test_id AND r.revision=d.current_revision WHERE d.test_id=$1`, test.ID).Scan(&script, &revision); err != nil {
		t.Fatal(err)
	}
	if revision <= d.Revision || script != "// new script\nawait page.title();" {
		t.Fatalf("draft revision %d (was %d) script %q", revision, d.Revision, script)
	}
	if st := f.runState(t, sub.Run.ID); st != "succeeded" {
		t.Fatalf("run %s", st)
	}
	// Re-submitting the same candidate does not move the draft again.
	if again, err := f.svc.Submit(ctx, in, l.AttemptID, bridge.SubmitRequest{SubmitID: "sub-draft-1", LeaseID: l.LeaseID, Generation: l.Generation, Kind: "candidate", Output: out}); err != nil || !again.Replayed {
		t.Fatalf("%+v %v", again, err)
	}
	var after int
	p.DB.QueryRowContext(ctx, `SELECT current_revision FROM drafts WHERE test_id=$1`, test.ID).Scan(&after)
	if after != revision {
		t.Fatalf("replay moved the draft: %d -> %d", revision, after)
	}
}
