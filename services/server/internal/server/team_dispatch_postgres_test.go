//go:build integration

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/whippet/whippet/services/server/internal/server"
)

type teamDispatchTestNode struct {
	id, bearer string
	conn       *websocket.Conn
}

func (f teamWireFixture) dispatchNode(t *testing.T, admin *http.Cookie, id string) teamDispatchTestNode {
	t.Helper()
	var opened struct {
		Access struct{ TokenID, Token string }
	}
	teamDecode(t, f.call(t, "POST", "/api/admin/ai/team/nodes", map[string]any{
		"nodeId": id, "workspaceIds": []string{teamFixtureWorkspace}, "requestId": server.NewID(),
	}, admin, nil, 201).body, &opened)
	n := f.connectTeamDispatchNode(t, id, opened.Access.Token)
	n.heartbeat(t, 1, nil)
	return n
}

func (f teamWireFixture) connectTeamDispatchNode(t *testing.T, id, token string) teamDispatchTestNode {
	t.Helper()
	dialer := websocket.Dialer{TLSClientConfig: f.web.Client().Transport.(*http.Transport).TLSClientConfig}
	conn, _, err := dialer.DialContext(f.ctx, "wss"+strings.TrimPrefix(f.web.URL, "https")+"/api/manager/connect",
		http.Header{"Authorization": []string{"Bearer " + token}})
	teamMust(t, err)
	t.Cleanup(func() { conn.Close() })
	n := teamDispatchTestNode{id, token, conn}
	n.send(t, "hello", "", "", map[string]any{"capacity": 1, "admin": map[string]any{
		"version": 1, "engines": []string{"builtin", "vercel", "pi"}, "skills": []string{"test-author"}, "workerRevision": strings.Repeat("a", 64)},
		"team": map[string]any{"version": 1, "operations": []string{"supervisor_probe", "launch", "stop"}}})
	return n
}

func (n teamDispatchTestNode) send(t *testing.T, kind, run, attempt string, data any) {
	t.Helper()
	teamMust(t, n.conn.WriteJSON(server.NewEnvelope(kind, n.id, run, attempt, data)))
}

func (n teamDispatchTestNode) receive(t *testing.T, kind string) server.Envelope {
	t.Helper()
	teamMust(t, n.conn.SetReadDeadline(time.Now().Add(4*time.Second)))
	var m server.Envelope
	teamMust(t, n.conn.ReadJSON(&m))
	if m.Type != kind || m.ManagerID != n.id {
		t.Fatalf("node %s got %s, want %s", n.id, m.Type, kind)
	}
	return m
}

func (n teamDispatchTestNode) heartbeat(t *testing.T, free int, workers []map[string]string) {
	t.Helper()
	if n.inventory(t, free, workers, nil).Team.Reconciled != true {
		t.Fatal("initial/current node inventory did not reconcile")
	}
}

type teamDispatchTestAck struct {
	Team struct {
		ConnectionID string
		Reconciled   bool
	}
}

func (n teamDispatchTestNode) inventory(t *testing.T, free int, workers []map[string]string, active []server.ActiveAttempt) teamDispatchTestAck {
	t.Helper()
	if workers == nil {
		workers = []map[string]string{}
	}
	if active == nil {
		active = []server.ActiveAttempt{}
	}
	n.send(t, "heartbeat", "", "", map[string]any{"active": active, "sessions": []any{},
		"admin": map[string]any{"freeSlots": free, "activeProvisionIds": []string{}},
		"team":  map[string]any{"workers": workers, "activeProbeIds": []string{}}})
	var ack teamDispatchTestAck
	teamDecode(t, n.receive(t, "heartbeat_ack").Payload, &ack)
	return ack
}

type teamDispatchTestSupervisor struct{ id, token, registration string }

func (f teamWireFixture) dispatchSupervisor(t *testing.T, admin *http.Cookie, name string, managed bool, controls ...string) teamDispatchTestSupervisor {
	t.Helper()
	var supervisor struct{ ID string }
	mode, engine, profile := "self_managed", "codex", any(nil)
	if managed {
		mode, engine, profile = "managed", "builtin", "team-fixture"
	}
	body := teamDispatchPolicy(name, 2)
	operations := append([]string{"launch", "dispatch"}, controls...)
	body["operations"] = operations
	body["modelMode"], body["requestId"] = mode, server.NewID()
	teamDecode(t, f.call(t, "POST", teamRoster, body, admin, nil, 201).body, &supervisor)
	path := teamRoster + "/" + supervisor.ID
	f.call(t, "PUT", path+"/model", map[string]any{"configVersion": 1, "mode": mode,
		"engine": engine, "provider": "openai-responses", "model": "fixture-model", "profileId": profile, "probeNodeId": nil}, admin, nil, 200)
	var access struct{ Access struct{ Token string } }
	teamDecode(t, f.call(t, "POST", path+"/access/"+teamFixtureWorkspace, map[string]any{"requestId": server.NewID(), "expectedTokenId": nil}, admin, nil, 201).body, &access)
	var registration struct{ RegistrationID string }
	f.tool(t, access.Access.Token, "team_register", map[string]any{"version": 1, "requestId": server.NewID(), "capabilities": map[string]any{
		"operations": operations, "runKinds": []string{"author", "run"}, "engines": []string{"builtin", "codex"},
		"skillIds": []string{"test-author"}, "maxWorkers": 4, "maxLaunches": 2, "modelModes": []string{mode},
	}}, "", &registration)
	f.tool(t, access.Access.Token, "team_heartbeat", map[string]any{"registrationId": registration.RegistrationID,
		"sequence": 1, "freeLaunches": 2, "freeDispatches": 4}, "", nil)
	return teamDispatchTestSupervisor{supervisor.ID, access.Access.Token, registration.RegistrationID}
}

func teamDispatchPolicy(name string, launches int) map[string]any {
	return map[string]any{"name": name, "enabled": true, "workspaceIds": []string{teamFixtureWorkspace},
		"operations": []string{"launch", "dispatch"}, "limits": map[string]int{"workers": 4, "launches": launches}}
}

func teamMCPReceipt(t *testing.T, raw []byte) (string, json.RawMessage) {
	t.Helper()
	var message struct {
		Result struct {
			IsError           bool
			StructuredContent json.RawMessage
		}
	}
	teamDecode(t, raw, &message)
	if !message.Result.IsError {
		return "", message.Result.StructuredContent
	}
	var fail struct{ Error string }
	teamDecode(t, message.Result.StructuredContent, &fail)
	return fail.Error, nil
}

func TestTEAM2DispatchPostgres(t *testing.T) {
	f := newTeamWireFixture(t)
	f.store.AuthorIntent = func(context.Context, string, []server.ChatMessage) error { return nil }
	admin := f.login(t, "dev-admin")
	a := f.dispatchSupervisor(t, admin, "A2 supervisor A", true)
	b := f.dispatchSupervisor(t, admin, "A2 supervisor B", false)
	n := f.dispatchNode(t, admin, "node-a")
	other := f.dispatchNode(t, admin, "node-b")

	args := func(s teamDispatchTestSupervisor) map[string]any {
		return map[string]any{"registrationId": s.registration, "requestId": server.NewID(),
			"nodeId": n.id, "name": "reserve the last seat", "engine": "builtin"}
	}
	supers := []teamDispatchTestSupervisor{a, b}
	launchArgs := []map[string]any{args(a), args(b)}
	replies := make([][]byte, 2)
	var race sync.WaitGroup
	for i := range supers {
		race.Add(1)
		go func() {
			defer race.Done()
			replies[i] = f.mcp(t, supers[i].token, "tools/call", map[string]any{"name": "team_launch", "arguments": launchArgs[i]}, 200)
		}()
	}
	race.Wait()
	winner := -1
	type launchReply struct {
		Worker struct{ ID string }
	}
	var reserved launchReply
	for i, raw := range replies {
		code, data := teamMCPReceipt(t, raw)
		if code == "" {
			if winner != -1 {
				t.Fatal("both supervisors reserved the same physical slot")
			}
			winner = i
			teamDecode(t, data, &reserved)
		} else if code != "no_capacity" {
			t.Fatalf("loser got %q, want no_capacity", code)
		}
	}
	if winner == -1 || reserved.Worker.ID == "" {
		t.Fatal("last physical slot was not reserved")
	}
	var replay launchReply
	f.tool(t, supers[winner].token, "team_launch", launchArgs[winner], "", &replay)
	if replay.Worker.ID != reserved.Worker.ID {
		t.Fatal("launch replay reserved a second Worker")
	}
	teamMust(t, f.engine.Tick(f.ctx))
	var failed struct{ WorkerID, LaunchID string }
	teamDecode(t, n.receive(t, "team.worker_start").Payload, &failed)
	failReport := map[string]any{"workerId": failed.WorkerID, "launchId": failed.LaunchID, "state": "failed", "code": "launch_failed", "reclaimed": false}
	n.send(t, "team.worker_state", "", "", failReport)
	n.heartbeat(t, 0, nil)
	f.tool(t, supers[1-winner].token, "team_launch", launchArgs[1-winner], "no_capacity", nil)
	failReport["reclaimed"] = true
	n.send(t, "team.worker_state", "", "", failReport)
	n.send(t, "team.worker_state", "", "", failReport)
	n.heartbeat(t, 1, nil)
	other.heartbeat(t, 1, nil)
	var started launchReply
	f.tool(t, a.token, "team_launch", args(a), "", &started)
	teamMust(t, f.engine.Tick(f.ctx))
	var ready struct{ WorkerID, LaunchID string }
	teamDecode(t, n.receive(t, "team.worker_start").Payload, &ready)
	if ready.WorkerID != started.Worker.ID || ready.WorkerID == failed.WorkerID {
		t.Fatal("a recovered physical slot reused the failed Worker identity")
	}
	n.send(t, "team.worker_state", "", "", map[string]any{"workerId": ready.WorkerID, "launchId": ready.LaunchID, "state": "ready", "code": nil, "reclaimed": false})
	n.heartbeat(t, 0, nil)

	const testID = "10000000-0000-4000-8000-000000000001"
	f.seedTeamManualVersion(t, testID)
	routing := "/api/admin/ai/team/workspaces/" + teamFixtureWorkspace + "/routing"
	f.call(t, "PUT", routing, map[string]any{"revision": 1, "runKinds": []string{"run", "author"}}, admin, nil, 200)
	testPath := "/api/tests/" + testID
	var run server.Run
	teamDecode(t, f.call(t, "POST", testPath+"/runs", map[string]any{}, admin, nil, 202).body, &run)
	if run.Team == nil {
		t.Fatal("ordinary Run entry did not freeze the selected team route")
	}
	teamMust(t, f.engine.Tick(f.ctx))
	f.call(t, "GET", "/api/runs/"+run.ID, nil, admin, nil, 200)
	dispatch := map[string]any{"registrationId": a.registration, "requestId": server.NewID(), "runId": run.ID, "workerId": ready.WorkerID, "expectedAssignmentVersion": 1}
	f.tool(t, a.token, "team_dispatch", dispatch, "worker_unavailable", nil)
	n.heartbeat(t, 0, []map[string]string{{"workerId": ready.WorkerID, "launchId": ready.LaunchID, "state": "ready"}})
	f.tool(t, a.token, "team_dispatch", dispatch, "", nil)
	teamHTTPCode(t, f.call(t, "POST", "/api/manager/runs/"+run.ID+"/artifacts/report.html", map[string]any{}, nil,
		map[string]string{"Authorization": "Bearer " + other.bearer, "X-Attempt-Id": server.NewID()}, 404).body, "not_found")
	teamMust(t, f.engine.Tick(f.ctx))
	sent := n.receive(t, "dispatch")
	var payload struct{ Team *server.TeamAssignment }
	teamDecode(t, sent.Payload, &payload)
	if sent.RunID != run.ID || payload.Team == nil || payload.Team.WorkerID != ready.WorkerID {
		t.Fatal("managed dispatch did not route to the reserved Worker")
	}
	n.send(t, "ack", sent.RunID, sent.AttemptID, map[string]any{})
	n.send(t, "result", sent.RunID, sent.AttemptID, map[string]any{"status": "failed"})
	n.heartbeat(t, 0, []map[string]string{{"workerId": ready.WorkerID, "launchId": ready.LaunchID, "state": "ready"}})
	teamMust(t, f.engine.Tick(f.ctx))

	verifyTeamExternalOffer(t, f, admin, a, b, testPath)
}

func (f teamWireFixture) seedTeamManualVersion(t *testing.T, testID string) {
	t.Helper()
	seed := server.NewID()
	_, err := f.store.DB.ExecContext(f.ctx, `INSERT INTO test_versions(id,test_id,version,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin)
 SELECT $1,test_id,2,script,script_hash,timeout_ms,workspace_settings,workspace_context,'manual'
 FROM test_versions WHERE test_id=$2 AND version=1`, seed, testID)
	teamMust(t, err)
	_, err = f.store.DB.ExecContext(f.ctx, `UPDATE tests SET published_version_id=$1 WHERE id=$2`, seed, testID)
	teamMust(t, err)
}

func verifyTeamExternalOffer(t *testing.T, f teamWireFixture, admin *http.Cookie, a, b teamDispatchTestSupervisor, testPath string) {
	t.Helper()
	config := server.WorkspaceConfig{Name: "TEAM-2 fixture", Purpose: "驗收", BackgroundSummary: "合成網站", TimeoutMS: 60000,
		Targets:      []server.WorkspaceOrigin{{Name: "Fixture", Origin: "https://example.test", Purpose: "測試", TestScope: "guest"}},
		Dependencies: []server.WorkspaceOrigin{}, ExcludedOrigins: []string{}, LoginRoles: []server.WorkspaceRole{}, DefaultTestURL: "https://example.test/"}
	raw, err := json.Marshal(config)
	teamMust(t, err)
	_, err = f.store.DB.ExecContext(f.ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',
 canonical_config=$2,author_engine='external' WHERE id=$1`, teamFixtureWorkspace, string(raw))
	teamMust(t, err)
	var session struct{ Session server.EditingSession }
	teamDecode(t, f.call(t, "POST", testPath+"/editing-session", map[string]any{}, admin, nil, 201).body, &session)
	var author server.AuthorSubmission
	teamDecode(t, f.call(t, "POST", testPath+"/messages", map[string]any{"content": "調整現有測試的頁面標題斷言",
		"editingSessionId": session.Session.ID, "revision": session.Session.Draft.Revision}, admin, nil, 202).body, &author)
	if author.Run.Team == nil {
		t.Fatal("author Run did not freeze external team routing")
	}

	workerPath := "/api/admin/ai/team/workers"
	var created struct {
		Worker struct{ ID string }
		Access struct{ Token string }
	}
	teamDecode(t, f.call(t, "POST", workerPath, map[string]any{"workspaceId": teamFixtureWorkspace,
		"name": "A2 external Worker", "requestId": server.NewID()}, admin, nil, 201).body, &created)
	assign := workerPath + "/" + created.Worker.ID + "/assignment"
	f.call(t, "PUT", assign, map[string]any{"expectedAssignmentVersion": 1, "supervisorId": a.id}, admin, nil, 200)
	command := map[string]any{"registrationId": a.registration, "requestId": server.NewID(), "runId": author.Run.ID,
		"workerId": created.Worker.ID, "expectedAssignmentVersion": 2}
	f.tool(t, a.token, "team_dispatch", command, "model_not_ready", nil)
	bPolicy := teamDispatchPolicy("A2 supervisor B", 0)
	bPolicy["revision"] = 1
	f.call(t, "PUT", teamRoster+"/"+b.id, bPolicy, admin, nil, 200)
	f.call(t, "PUT", assign, map[string]any{"expectedAssignmentVersion": 2, "supervisorId": b.id}, admin, nil, 200)
	var probe struct{ Probe struct{ ID string } }
	f.tool(t, b.token, "team_probe_start", map[string]any{"registrationId": b.registration, "configVersion": 2, "requestId": server.NewID()}, "", &probe)
	f.tool(t, b.token, "team_probe_report", map[string]any{"registrationId": b.registration, "configVersion": 2, "probeId": probe.Probe.ID, "status": "passed"}, "", nil)

	token := created.Access.Token
	f.tool(t, token, "team_status", map[string]any{}, "tool_unavailable", nil)
	workerReg := func() string {
		t.Helper()
		var reg struct{ RegistrationID string }
		f.tool(t, token, "team_worker_register", map[string]any{"version": 1, "requestId": server.NewID(), "attempt": nil,
			"capabilities": map[string]any{"engine": "codex", "runKinds": []string{"author"}, "skillIds": []string{"test-author"}},
		}, "", &reg)
		return reg.RegistrationID
	}
	workerHeartbeat := func(reg string) {
		t.Helper()
		f.tool(t, token, "team_worker_heartbeat", map[string]any{"registrationId": reg, "sequence": 1, "attempt": nil, "stopped": false}, "", nil)
	}
	workerHeartbeat(workerReg())
	command["registrationId"] = b.registration
	f.tool(t, b.token, "team_dispatch", command, "stale_assignment", nil)
	outside, err := f.store.CreateWorkspace(f.ctx, "Separate TEAM-2 Workspace")
	teamMust(t, err)
	var foreign struct{ Worker struct{ ID string } }
	teamDecode(t, f.call(t, "POST", workerPath, map[string]any{"workspaceId": outside.ID, "name": "Out of scope Worker",
		"requestId": server.NewID()}, admin, nil, 201).body, &foreign)
	teamHTTPCode(t, f.call(t, "PUT", workerPath+"/"+foreign.Worker.ID+"/assignment",
		map[string]any{"expectedAssignmentVersion": 1, "supervisorId": b.id}, admin, nil, 404).body, "not_found")
	command["workerId"] = foreign.Worker.ID
	f.tool(t, b.token, "team_dispatch", command, "not_found", nil)
	command["workerId"] = created.Worker.ID
	command["expectedAssignmentVersion"] = 3
	var offer struct {
		Status string
		Team   struct {
			DispatchID     *string
			Attempt        *json.RawMessage
			OfferExpiresAt *time.Time
		}
	}
	f.tool(t, b.token, "team_dispatch", command, "", &offer)
	if offer.Status != "queued" || offer.Team.DispatchID == nil || offer.Team.OfferExpiresAt == nil || offer.Team.Attempt != nil {
		t.Fatal("external dispatch did not create a deferred offer")
	}
	_, legacy, err := f.store.CreateAgentToken(f.ctx, teamFixtureWorkspace, "legacy team2 token")
	teamMust(t, err)
	var empty struct{ Task *server.ExternalTask }
	f.tool(t, legacy, "task_claim", map[string]string{"requestId": server.NewID()}, "", &empty)
	if empty.Task != nil {
		t.Fatal("legacy token claimed a team offer")
	}
	latest := workerReg()
	claim := map[string]string{"requestId": server.NewID()}
	f.tool(t, token, "task_claim", claim, "worker_unavailable", nil)
	workerHeartbeat(latest)
	var leased struct{ Task *server.ExternalTask }
	f.tool(t, token, "task_claim", claim, "", &leased)
	if leased.Task == nil || leased.Task.RunID != author.Run.ID || leased.Task.ContextBundle.Author.ToolRegistryVersion != "17.1" {
		t.Fatal("current registration did not claim the original offer with pinned author context")
	}
	task := leased.Task
	f.tool(t, token, "task_heartbeat", map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID}, "", nil)
	submit := map[string]any{"runId": task.RunID, "attemptId": task.AttemptID, "leaseId": task.LeaseID, "submitId": server.NewID(),
		"output": map[string]any{"message": "已完成標題斷言的確認。", "requestValidation": false}}
	var result struct{ State string }
	f.tool(t, token, "task_submit", submit, "", &result)
	if result.State != "submitted" {
		t.Fatal("external author result did not traverse the original Harness")
	}
	teamMust(t, f.engine.Tick(f.ctx))
}
