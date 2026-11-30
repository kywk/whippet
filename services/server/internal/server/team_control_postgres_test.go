//go:build integration

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/whippet/whippet/services/server/internal/server"
)

const teamWorkerAdminPath = "/api/admin/ai/team/workers"

type teamControlTestWorker struct {
	ID, SupervisorID  string
	AssignmentVersion int
	Accepting         bool
}

func (f teamWireFixture) controlWorker(t *testing.T, admin *http.Cookie) (teamControlTestWorker, string) {
	t.Helper()
	var enrolled struct {
		Worker teamControlTestWorker
		Access struct{ Token string }
	}
	teamDecode(t, f.call(t, "POST", teamWorkerAdminPath, map[string]any{
		"workspaceId": teamFixtureWorkspace, "name": "A3 external Worker", "requestId": server.NewID(),
	}, admin, nil, 201).body, &enrolled)
	return enrolled.Worker, enrolled.Access.Token
}

func (f teamWireFixture) controlAssign(t *testing.T, admin *http.Cookie, w teamControlTestWorker, to string) teamControlTestWorker {
	t.Helper()
	var worker teamControlTestWorker
	teamDecode(t, f.call(t, "PUT", teamWorkerAdminPath+"/"+w.ID+"/assignment", map[string]any{
		"supervisorId": to, "expectedAssignmentVersion": w.AssignmentVersion,
	}, admin, nil, 200).body, &worker)
	return worker
}

func TestTEAM3AssignmentVersionPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	admin := f.login(t, "dev-admin")
	a := f.dispatchSupervisor(t, admin, "A3 supervisor A", false, "set_accepting")
	b := f.dispatchSupervisor(t, admin, "A3 supervisor B", false, "set_accepting")
	w, token := f.controlWorker(t, admin)
	w = f.controlAssign(t, admin, w, a.id)
	old := map[string]any{"registrationId": a.registration, "workerId": w.ID, "expectedAssignmentVersion": w.AssignmentVersion, "accepting": false}
	w = f.controlAssign(t, admin, w, b.id)
	f.tool(t, a.token, "team_set_accepting", old, "not_found", nil)
	var paused struct{ Worker teamControlTestWorker }
	f.tool(t, b.token, "team_set_accepting", map[string]any{"registrationId": b.registration, "workerId": w.ID,
		"expectedAssignmentVersion": 3, "accepting": false}, "", &paused)
	if paused.Worker.Accepting || paused.Worker.AssignmentVersion != 3 || paused.Worker.SupervisorID != b.id {
		t.Fatalf("pause changed the Worker assignment: %+v", paused.Worker)
	}
	f.tool(t, token, "task_claim", map[string]any{"requestId": server.NewID()}, "claim_paused", nil)
	w = f.controlAssign(t, admin, w, a.id)
	if w.AssignmentVersion != 4 {
		t.Fatalf("A to B to A returned version %d, want 4", w.AssignmentVersion)
	}
	f.tool(t, a.token, "team_set_accepting", old, "stale_assignment", nil)
}

func (f teamWireFixture) controlRegistration(t *testing.T, token string, attempt map[string]any, want string) string {
	t.Helper()
	var reg struct {
		RegistrationID string
		Directive      *struct{ Action string }
	}
	f.tool(t, token, "team_worker_register", map[string]any{"version": 1, "requestId": server.NewID(), "attempt": attempt,
		"capabilities": map[string]any{"engine": "codex", "runKinds": []string{"author"}, "skillIds": []string{"test-author"}},
	}, "", &reg)
	if (reg.Directive == nil) != (want == "") || reg.Directive != nil && reg.Directive.Action != want {
		t.Fatalf("registration directive = %+v, want %s", reg.Directive, want)
	}
	return reg.RegistrationID
}

func (f teamWireFixture) controlExternalAuthor(t *testing.T, admin *http.Cookie) string {
	t.Helper()
	f.store.AuthorIntent = func(context.Context, string, []server.ChatMessage) error { return nil }
	config := server.WorkspaceConfig{Name: "TEAM-3 fixture", Purpose: "驗收", BackgroundSummary: "合成網站", TimeoutMS: 60000,
		Targets:      []server.WorkspaceOrigin{{Name: "Fixture", Origin: "https://example.test", Purpose: "測試", TestScope: "guest"}},
		Dependencies: []server.WorkspaceOrigin{}, ExcludedOrigins: []string{}, LoginRoles: []server.WorkspaceRole{}, DefaultTestURL: "https://example.test/"}
	raw, err := json.Marshal(config)
	teamMust(t, err)
	_, err = f.store.DB.ExecContext(f.ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',
 canonical_config=$2,author_engine='external' WHERE id=$1`, teamFixtureWorkspace, string(raw))
	teamMust(t, err)
	f.call(t, "PUT", "/api/admin/ai/team/workspaces/"+teamFixtureWorkspace+"/routing", map[string]any{
		"revision": 1, "runKinds": []string{"author"},
	}, admin, nil, 200)
	const path = "/api/tests/10000000-0000-4000-8000-000000000001"
	var session struct{ Session server.EditingSession }
	teamDecode(t, f.call(t, "POST", path+"/editing-session", map[string]any{}, admin, nil, 201).body, &session)
	var author server.AuthorSubmission
	teamDecode(t, f.call(t, "POST", path+"/messages", map[string]any{"content": "調整現有測試的頁面標題斷言",
		"editingSessionId": session.Session.ID, "revision": session.Session.Draft.Revision}, admin, nil, 202).body, &author)
	return author.Run.ID
}

func (f teamWireFixture) controlOffer(t *testing.T, s teamDispatchTestSupervisor, w teamControlTestWorker, run string) map[string]any {
	t.Helper()
	var probe struct{ Probe struct{ ID string } }
	f.tool(t, s.token, "team_probe_start", map[string]any{"registrationId": s.registration, "configVersion": 2, "requestId": server.NewID()}, "", &probe)
	f.tool(t, s.token, "team_probe_report", map[string]any{"registrationId": s.registration, "configVersion": 2, "probeId": probe.Probe.ID, "status": "passed"}, "", nil)
	request := map[string]any{"registrationId": s.registration, "requestId": server.NewID(),
		"workerId": w.ID, "runId": run, "expectedAssignmentVersion": w.AssignmentVersion}
	f.tool(t, s.token, "team_dispatch", request, "", nil)
	return request
}

func TestTEAM3ExternalHandoffPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	admin := f.login(t, "dev-admin")
	a := f.dispatchSupervisor(t, admin, "Handoff A", false, "cancel", "set_accepting")
	b := f.dispatchSupervisor(t, admin, "Handoff B", false, "cancel", "set_accepting", "stop")
	w, token := f.controlWorker(t, admin)
	w = f.controlAssign(t, admin, w, a.id)
	reg := f.controlRegistration(t, token, nil, "")
	f.tool(t, token, "team_worker_heartbeat", map[string]any{"registrationId": reg, "sequence": 1, "attempt": nil, "stopped": false}, "", nil)
	run := f.controlExternalAuthor(t, admin)
	args := f.controlOffer(t, a, w, run)
	path := teamWorkerAdminPath + "/" + w.ID + "/actions/"
	f.call(t, "POST", path+"set_accepting", map[string]any{"expectedAssignmentVersion": 2, "accepting": false}, admin, nil, 200)
	var withdrawn struct {
		Status string
		Team   struct {
			DispatchID     *string
			OfferExpiresAt *time.Time
		}
	}
	f.tool(t, a.token, "team_dispatch", args, "", &withdrawn)
	if withdrawn.Status != "queued" || withdrawn.Team.DispatchID == nil || withdrawn.Team.OfferExpiresAt != nil {
		t.Fatalf("withdrawn offer did not replay its original receipt: %+v", withdrawn)
	}
	args["requestId"] = server.NewID()
	f.tool(t, a.token, "team_dispatch", args, "claim_paused", nil)
	claimArgs := map[string]string{"requestId": server.NewID()}
	f.tool(t, token, "task_claim", claimArgs, "claim_paused", nil)
	f.call(t, "POST", path+"set_accepting", map[string]any{"expectedAssignmentVersion": 2, "accepting": true}, admin, nil, 200)
	f.tool(t, a.token, "team_dispatch", args, "", nil)
	var claimed struct{ Task *server.ExternalTask }
	f.tool(t, token, "task_claim", claimArgs, "", &claimed)
	if claimed.Task == nil {
		t.Fatal("expected the external Worker to claim after resuming")
	}
	task := claimed.Task
	w = f.controlAssign(t, admin, w, b.id)
	f.tool(t, a.token, "team_cancel", map[string]any{"registrationId": a.registration, "workerId": w.ID, "runId": run,
		"attemptId": task.AttemptID, "expectedAssignmentVersion": 2, "requestId": server.NewID()}, "not_found", nil)
	f.tool(t, b.token, "team_set_accepting", map[string]any{"registrationId": b.registration,
		"workerId": w.ID, "expectedAssignmentVersion": 3, "accepting": false}, "", nil)
	f.tool(t, b.token, "team_stop", map[string]any{"registrationId": b.registration,
		"workerId": w.ID, "expectedAssignmentVersion": 3, "requestId": server.NewID()}, "action_unavailable", nil)
	f.tool(t, token, "task_claim", claimArgs, "", &claimed)
	if claimed.Task == nil || claimed.Task.AttemptID != task.AttemptID || claimed.Task.LeaseID != task.LeaseID {
		t.Fatal("pause and handoff changed an active claim receipt")
	}
	teamMust(t, f.store.RecoverExternalClaims(f.ctx))
	key := map[string]any{"runId": run, "attemptId": task.AttemptID, "leaseId": task.LeaseID}
	reg = f.controlRegistration(t, token, key, "continue")
	f.tool(t, token, "team_worker_heartbeat", map[string]any{"registrationId": reg, "sequence": 1, "attempt": key, "stopped": false}, "", nil)
	key["submitId"] = server.NewID()
	key["output"] = map[string]any{"message": "已確認標題斷言。", "requestValidation": false}
	first := f.tool(t, token, "task_submit", key, "", nil)
	if replay := f.tool(t, token, "task_submit", key, "", nil); string(replay) != string(first) {
		t.Fatal("repeated submit changed the original receipt")
	}
	teamMust(t, f.engine.Tick(f.ctx))
	var done server.Run
	teamDecode(t, f.call(t, "GET", "/api/runs/"+run, nil, admin, nil, 200).body, &done)
	if done.Status != "succeeded" || done.Team.Attempt.SupervisorID != a.id || done.Team.Attempt.AssignmentVersion != 2 {
		t.Fatalf("late submit changed the frozen attempt: %+v", done.Team)
	}
	var terminal struct {
		Status string
		Team   struct{ Cancellation *json.RawMessage }
	}
	f.tool(t, b.token, "team_cancel", map[string]any{"registrationId": b.registration, "workerId": w.ID, "runId": run,
		"attemptId": task.AttemptID, "expectedAssignmentVersion": 3, "requestId": server.NewID()}, "", &terminal)
	if terminal.Status != "succeeded" || terminal.Team.Cancellation != nil {
		t.Fatal("cancel after submit changed the committed terminal result")
	}

	var audit struct {
		Items []struct {
			Action, Outcome, Code, SupervisorID, WorkerID, AttemptID string
			AssignmentVersion                                        int
			At                                                       time.Time
		}
	}
	raw := f.call(t, "GET", "/api/admin/ai/team/audit?workspaceId="+teamFixtureWorkspace, nil, admin, nil, 200).body
	teamDecode(t, raw, &audit)
	if strings.Contains(string(raw), token) || strings.Contains(string(raw), a.token) || strings.Contains(string(raw), b.token) {
		t.Fatal("audit exposed a bearer")
	}
	var assigned, denied bool
	submissions := 0
	for _, entry := range audit.Items {
		if entry.WorkerID != w.ID || entry.At.IsZero() {
			continue
		}
		assigned = assigned || (entry.Action == "assign" && entry.SupervisorID == b.id && entry.AssignmentVersion == 3 && entry.Outcome == "succeeded")
		denied = denied || (entry.Action == "team_cancel" && entry.SupervisorID == a.id && entry.AttemptID == task.AttemptID &&
			entry.Code == "not_found" && entry.Outcome == "denied")
		if entry.Action == "task_submit" && entry.SupervisorID == a.id && entry.AttemptID == task.AttemptID && entry.AssignmentVersion == 2 && entry.Outcome == "succeeded" {
			submissions++
		}
	}
	if !assigned || !denied || submissions != 1 {
		t.Fatalf("audit did not record the handoff, denial and single settlement: assigned=%t denied=%t submissions=%d", assigned, denied, submissions)
	}
}

func TestTEAM3ExpiredExternalCancellationPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	admin := f.login(t, "dev-admin")
	s := f.dispatchSupervisor(t, admin, "Lease expiry supervisor", false, "cancel")
	w, token := f.controlWorker(t, admin)
	w = f.controlAssign(t, admin, w, s.id)
	reg := f.controlRegistration(t, token, nil, "")
	f.tool(t, token, "team_worker_heartbeat", map[string]any{"registrationId": reg, "sequence": 1, "attempt": nil, "stopped": false}, "", nil)
	run := f.controlExternalAuthor(t, admin)
	f.controlOffer(t, s, w, run)
	var claim struct{ Task *server.ExternalTask }
	f.tool(t, token, "task_claim", map[string]string{"requestId": server.NewID()}, "", &claim)
	if claim.Task == nil {
		t.Fatal("expected an active claim before expiry")
	}
	requestID := server.NewID()
	f.tool(t, s.token, "team_cancel", map[string]any{"registrationId": s.registration, "workerId": w.ID, "runId": run,
		"attemptId": claim.Task.AttemptID, "expectedAssignmentVersion": 2, "requestId": requestID}, "", nil)
	_, err := f.store.DB.ExecContext(f.ctx, `UPDATE external_author_claims SET expires_at=now()-interval '1 second' WHERE run_id=$1`, run)
	teamMust(t, err)
	teamMust(t, f.engine.Tick(f.ctx))
	var expired server.Run
	teamDecode(t, f.call(t, "GET", "/api/runs/"+run, nil, admin, nil, 200).body, &expired)
	if expired.Status != "interrupted" || expired.Team == nil || expired.Team.Reason == nil || *expired.Team.Reason != "outcome_unknown" ||
		expired.Team.Cancellation == nil || expired.Team.Cancellation.State != "resolved" || expired.Team.Cancellation.RequestID != requestID {
		t.Fatalf("lease expiry fabricated a terminal result: %+v", expired.Team)
	}
	f.controlRegistration(t, token, map[string]any{"runId": run, "attemptId": claim.Task.AttemptID, "leaseId": claim.Task.LeaseID}, "discard")
}

func TestTEAM3ExternalCancellationPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	admin := f.login(t, "dev-admin")
	a := f.dispatchSupervisor(t, admin, "A4 supervisor A", false, "cancel")
	b := f.dispatchSupervisor(t, admin, "A4 supervisor B", false, "cancel")
	w, token := f.controlWorker(t, admin)
	w = f.controlAssign(t, admin, w, a.id)
	reg := f.controlRegistration(t, token, nil, "")
	f.tool(t, token, "team_worker_heartbeat", map[string]any{"registrationId": reg, "sequence": 1, "attempt": nil, "stopped": false}, "", nil)
	run := f.controlExternalAuthor(t, admin)
	f.controlOffer(t, a, w, run)
	var claim struct{ Task *server.ExternalTask }
	f.tool(t, token, "task_claim", map[string]string{"requestId": server.NewID()}, "", &claim)
	if claim.Task == nil {
		t.Fatal("expected an active external claim")
	}
	key := map[string]any{"runId": run, "attemptId": claim.Task.AttemptID, "leaseId": claim.Task.LeaseID}
	node := f.dispatchNode(t, admin, "team3-browser-node")
	callID := server.NewID()
	toolArgs := map[string]any{"runId": run, "attemptId": claim.Task.AttemptID, "leaseId": claim.Task.LeaseID,
		"callId": callID, "name": "browser_snapshot", "arguments": map[string]any{}}
	called := make(chan []byte, 1)
	go func() {
		defer close(called)
		called <- f.mcp(t, token, "tools/call", map[string]any{"name": "task_tool_call", "arguments": toolArgs}, 200)
	}()
	var browser struct{ SessionID, LeaseID string }
	teamDecode(t, node.receive(t, "session.open").Payload, &browser)
	node.send(t, "session.ready", "", "", map[string]any{"sessionId": browser.SessionID, "leaseId": browser.LeaseID})
	node.receive(t, "session.call")
	node.send(t, "session.reply", "", "", map[string]any{"sessionId": browser.SessionID, "leaseId": browser.LeaseID,
		"callId": callID, "result": map[string]any{"snapshot": "synthetic"}})
	if raw := <-called; !strings.Contains(string(raw), "synthetic") {
		t.Fatal("normal MCP task browser call did not bind its lease")
	}
	w = f.controlAssign(t, admin, w, b.id)
	request := server.NewID()
	path := teamWorkerAdminPath + "/" + w.ID + "/actions/cancel"
	command := map[string]any{"runId": run, "attemptId": claim.Task.AttemptID, "requestId": request,
		"expectedAssignmentVersion": w.AssignmentVersion, "workerId": w.ID, "registrationId": b.registration}
	f.tool(t, b.token, "team_cancel", command, "", nil)
	f.tool(t, b.token, "team_cancel", command, "", nil)
	f.call(t, "POST", path, map[string]any{"runId": run, "attemptId": claim.Task.AttemptID, "requestId": server.NewID(),
		"expectedAssignmentVersion": w.AssignmentVersion}, admin, nil, 202)
	teamMust(t, f.store.RecoverExternalClaims(f.ctx))
	var pending server.Run
	teamDecode(t, f.call(t, "GET", "/api/runs/"+run, nil, admin, nil, 200).body, &pending)
	if pending.Status != "cancelling" || pending.Team == nil || pending.Team.Attempt.SupervisorID != a.id || pending.Team.Attempt.AssignmentVersion != 2 ||
		pending.Team.Cancellation.RequestID != request || pending.Team.Cancellation.State != "requested" {
		t.Fatalf("cancellation lost the original attempt: %+v", pending.Team)
	}
	reg = f.controlRegistration(t, token, nil, "cancel")
	f.tool(t, token, "task_heartbeat", key, "cancel_requested", nil)
	f.tool(t, token, "task_submit", map[string]any{"runId": run, "attemptId": claim.Task.AttemptID, "leaseId": claim.Task.LeaseID,
		"submitId": server.NewID(), "output": map[string]any{"message": "晚到結果", "requestValidation": false}}, "cancel_requested", nil)
	f.tool(t, token, "task_tool_call", toolArgs, "cancel_requested", nil)
	var receipt struct{ Directive *json.RawMessage }
	f.tool(t, token, "team_worker_heartbeat", map[string]any{"registrationId": reg, "sequence": 1, "attempt": key, "stopped": true}, "", &receipt)
	if receipt.Directive != nil {
		t.Fatal("acknowledged cancellation still returned a directive")
	}
	f.tool(t, token, "task_heartbeat", key, "stale_attempt", nil)
	teamMust(t, f.engine.Tick(f.ctx))
	var closing struct{ SessionID, LeaseID string }
	teamDecode(t, node.receive(t, "session.close").Payload, &closing)
	if closing != browser {
		t.Fatal("cancellation closed a different browser lease")
	}
	var final server.Run
	teamDecode(t, f.call(t, "GET", "/api/runs/"+run, nil, admin, nil, 200).body, &final)
	if final.Status != "cancelled" || final.Team.Reclaimed == nil || *final.Team.Reclaimed {
		t.Fatal("Worker capacity was released before browser reclaim")
	}
	node.send(t, "session.closed", "", "", map[string]any{"sessionId": browser.SessionID, "leaseId": browser.LeaseID,
		"reason": "cancelled", "reclaimed": true})
	node.heartbeat(t, 1, nil)
	teamMust(t, f.engine.Tick(f.ctx))
	teamDecode(t, f.call(t, "GET", "/api/runs/"+run, nil, admin, nil, 200).body, &final)
	if final.Status != "cancelled" || final.Team == nil || final.Team.Reclaimed == nil || !*final.Team.Reclaimed ||
		final.Team.Cancellation.State != "resolved" || final.Team.Cancellation.RequestID != request {
		t.Fatalf("expected cancelled Run and reclaimed capacity: %+v", final.Team)
	}
}

func TestTEAM3ManagedCancellationPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	admin := f.login(t, "dev-admin")
	a := f.dispatchSupervisor(t, admin, "A4 managed team", false, "cancel", "stop")
	n := f.dispatchNode(t, admin, "team3-managed-node")
	var launch struct{ Worker teamControlTestWorker }
	f.tool(t, a.token, "team_launch", map[string]any{"registrationId": a.registration, "requestId": server.NewID(),
		"nodeId": n.id, "name": "A4 managed Worker", "engine": "builtin"}, "", &launch)
	teamMust(t, f.engine.Tick(f.ctx))
	var launched struct{ WorkerID, LaunchID string }
	teamDecode(t, n.receive(t, "team.worker_start").Payload, &launched)
	inventory := []map[string]string{{"workerId": launched.WorkerID, "launchId": launched.LaunchID, "state": "ready"}}
	n.send(t, "team.worker_state", "", "", map[string]any{"workerId": launched.WorkerID, "launchId": launched.LaunchID,
		"state": "ready", "code": nil, "reclaimed": false})
	first := n.inventory(t, 0, inventory, nil)
	if !first.Team.Reconciled {
		t.Fatal("new managed Worker did not reconcile")
	}
	const testID = "10000000-0000-4000-8000-000000000002"
	f.seedTeamManualVersion(t, testID)
	workspacePath := "/api/workspaces/" + teamFixtureWorkspace
	var workspace server.Workspace
	teamDecode(t, f.call(t, "GET", workspacePath, nil, admin, nil, 200).body, &workspace)
	f.call(t, "PATCH", workspacePath+"/author-engine", map[string]any{"revision": workspace.Revision, "authorEngine": "external"}, admin, nil, 200)
	f.call(t, "PUT", "/api/admin/ai/team/workspaces/"+teamFixtureWorkspace+"/routing", map[string]any{
		"revision": 1, "runKinds": []string{"author", "run"},
	}, admin, nil, 200)
	var run server.Run
	teamDecode(t, f.call(t, "POST", "/api/tests/"+testID+"/runs", map[string]any{}, admin, nil, 202).body, &run)
	var queued server.Run
	teamDecode(t, f.call(t, "GET", "/api/runs/"+run.ID, nil, admin, nil, 200).body, &queued)
	for _, observed := range []server.Run{run, queued} {
		if observed.Status != "queued" || observed.Kind != "run" || observed.AuthorEngine != "builtin" || observed.Team == nil || observed.Team.Mode != "managed" {
			t.Fatalf("published Run should stay queued for managed dispatch in an external-author Workspace: %+v", observed.Team)
		}
	}
	var dispatched struct {
		Team *struct{ Attempt struct{ AttemptID string } }
	}
	f.tool(t, a.token, "team_dispatch", map[string]any{"registrationId": a.registration, "requestId": server.NewID(),
		"runId": run.ID, "workerId": launched.WorkerID, "expectedAssignmentVersion": 1}, "", &dispatched)
	attempt := dispatched.Team.Attempt.AttemptID
	stopPath := teamWorkerAdminPath + "/" + launched.WorkerID + "/actions/stop"
	stopRequest := map[string]any{"expectedAssignmentVersion": 1, "requestId": server.NewID()}
	teamHTTPCode(t, f.call(t, "POST", stopPath, stopRequest, admin, nil, 409).body, "resource_busy")
	var pending server.Run
	teamDecode(t, f.call(t, "POST", "/api/runs/"+run.ID+"/cancel", nil, admin, nil, 200).body, &pending)
	if pending.Status != "cancelling" || pending.Team.Cancellation == nil || pending.Team.Cancellation.State != "requested" {
		t.Fatal("existing Run cancel did not persist the team cancellation")
	}
	teamMust(t, f.engine.Tick(f.ctx))
	if sent := n.receive(t, "cancel"); sent.RunID != run.ID || sent.AttemptID != attempt {
		t.Fatal("cancel did not target the original attempt")
	}
	current := f.connectTeamDispatchNode(t, n.id, n.bearer)
	reconnected := current.inventory(t, 0, inventory, nil)
	if reconnected.Team.Reconciled || reconnected.Team.ConnectionID == first.Team.ConnectionID {
		t.Fatalf("invalid acknowledgement for a new socket with a pending cancellation: %+v", reconnected.Team)
	}
	teamMust(t, n.conn.SetReadDeadline(time.Now().Add(3*time.Second)))
	var old server.Envelope
	if err := n.conn.ReadJSON(&old); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) || !strings.Contains(err.Error(), "stale_connection") {
		t.Fatalf("expected stale_connection for the old socket: %v", err)
	}
	teamMust(t, f.engine.Tick(f.ctx))
	if sent := current.receive(t, "cancel"); sent.AttemptID != attempt {
		t.Fatal("reconnect changed the pending attempt")
	}
	current.send(t, "result", run.ID, attempt, map[string]any{"status": "succeeded"})
	if current.inventory(t, 0, inventory, nil).Team.Reconciled {
		t.Fatal("late success settled a pending cancellation")
	}
	current.send(t, "result", run.ID, attempt, map[string]any{"status": "cancelled"})
	current.heartbeat(t, 0, inventory)
	teamMust(t, f.engine.Tick(f.ctx))
	var cancelled server.Run
	teamDecode(t, f.call(t, "GET", "/api/runs/"+run.ID, nil, admin, nil, 200).body, &cancelled)
	if cancelled.Status != "cancelled" || cancelled.Team.Cancellation.State != "resolved" || !*cancelled.Team.Reclaimed {
		t.Fatalf("incorrect managed cancellation: %+v", cancelled.Team)
	}
	var lost server.Run
	teamDecode(t, f.call(t, "POST", "/api/tests/"+testID+"/runs", map[string]any{}, admin, nil, 202).body, &lost)
	f.tool(t, a.token, "team_dispatch", map[string]any{"registrationId": a.registration, "requestId": server.NewID(),
		"runId": lost.ID, "workerId": launched.WorkerID, "expectedAssignmentVersion": 1}, "", nil)
	teamMust(t, f.engine.Tick(f.ctx))
	unknown := current.receive(t, "dispatch")
	current.send(t, "team.attempt_reconciled", lost.ID, unknown.AttemptID, map[string]any{"state": "outcome_unknown", "reclaimed": false})
	if current.inventory(t, 0, inventory, nil).Team.Reconciled {
		t.Fatal("inventory absence released an unknown child without reclaim proof")
	}
	teamMust(t, f.engine.Tick(f.ctx))
	teamDecode(t, f.call(t, "GET", "/api/runs/"+lost.ID, nil, admin, nil, 200).body, &lost)
	if lost.Status != "interrupted" || *lost.Team.Reason != "outcome_unknown" || *lost.Team.Reclaimed {
		t.Fatalf("lost result lost its unreclaimed state: %+v", lost.Team)
	}
	current.send(t, "team.attempt_reconciled", lost.ID, unknown.AttemptID, map[string]any{"state": "outcome_unknown", "reclaimed": true})
	current.heartbeat(t, 0, inventory)
	teamMust(t, f.engine.Tick(f.ctx))

	f.call(t, "POST", stopPath, stopRequest, admin, nil, 202)
	teamMust(t, f.engine.Tick(f.ctx))
	var stop struct{ WorkerID, LaunchID string }
	teamDecode(t, current.receive(t, "team.worker_stop").Payload, &stop)
	if stop != launched {
		t.Fatal("stop changed the launch identity")
	}
	current.send(t, "team.worker_state", "", "", map[string]any{"workerId": launched.WorkerID, "launchId": launched.LaunchID,
		"state": "stopped", "code": "cleanup_pending", "reclaimed": false})
	current.inventory(t, 0, []map[string]string{{"workerId": launched.WorkerID, "launchId": launched.LaunchID, "state": "stopping"}}, nil)
	f.call(t, "POST", stopPath, stopRequest, admin, nil, 202)
	current.send(t, "team.worker_state", "", "", map[string]any{"workerId": launched.WorkerID, "launchId": launched.LaunchID,
		"state": "stopped", "code": nil, "reclaimed": true})
	current.heartbeat(t, 1, nil)
	f.call(t, "POST", stopPath, stopRequest, admin, nil, 200)

	nodePath := "/api/admin/ai/team/nodes/" + current.id
	var access struct{ AccessTokenID string }
	teamDecode(t, f.call(t, "GET", nodePath, nil, admin, nil, 200).body, &access)
	f.call(t, "DELETE", nodePath+"/access", map[string]string{"expectedTokenId": access.AccessTokenID}, admin, nil, 204)
	teamMust(t, current.conn.SetReadDeadline(time.Now().Add(3*time.Second)))
	var afterRevocation server.Envelope
	if err := current.conn.ReadJSON(&afterRevocation); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("expected forbidden for the revoked socket: %v", err)
	}
}
