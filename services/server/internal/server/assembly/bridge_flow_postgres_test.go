//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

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
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO role_assignments(workspace_id,role,source_id,state) VALUES($1,'workspace-setup',$2,'assigned') ON CONFLICT (workspace_id,role) DO UPDATE SET source_id=$2,state='assigned'`, ws.ID, src.ID); err != nil {
		t.Fatal(err)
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
	pr, err := f.svc.CreatePairing(f.ctx, f.super, f.src, "", "https://w.test", bridge.PairingRequest{RequestID: "rq-" + core.NewID(), Roles: []string{"workspace-setup"}, WorkspaceIDs: []string{f.ws.ID}})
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
	if _, err = f.p.DB.ExecContext(f.ctx, `INSERT INTO execution_policies(id,workspace_id,instance_id,revision,stages) VALUES($1,$2,$3,1,ARRAY['explore'])`, core.NewID(), f.ws.ID, in.ID); err != nil {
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
