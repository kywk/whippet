//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

const fixtureAuthorAgent = "fixture-author"
const fixtureExternalAgent = "fixture-external"

func gatewayFixtureAgents(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{"agents": []agentgateway.Agent{
		{ID: fixtureAuthorAgent, Name: "Author"}, {ID: fixtureExternalAgent, Name: "External"},
	}})
}

func TestGatewayAuthorRecoversLostReceipts(t *testing.T) {
	for _, route := range []string{"gateway", "node_direct"} {
		t.Run(route, func(t *testing.T) { testGatewayAuthorRecoversLostReceipts(t, route) })
	}
}

func testGatewayAuthorRecoversLostReceipts(t *testing.T, route string) {
	t.Helper()
	p, ctx := workspaceTestDB(t)
	if err := p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	p.AuthorIntent = allowFixtureAuthorIntent
	p.Artifacts, _ = NewLocalArtifacts(t.TempDir())

	const (
		manager       = "gateway-fixture-manager"
		project       = "whippet-fixture"
		taskID        = "task-fixture"
		remoteAttempt = "attempt-fixture"
	)
	view := agentgateway.Task{
		ID: taskID, ProjectID: project, UserID: developmentAdmin, AgentID: fixtureAuthorAgent, Capability: gatewayAuthorCapability,
		Status: "queued", Attempt: &agentgateway.Attempt{ID: remoteAttempt, NodeID: manager, Version: 1, ExpiresAt: time.Now().Add(time.Minute)},
	}
	var original []byte
	var assignment agentgateway.Assignment
	submits, finishes := 0, 0
	var expectedRun string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/agents":
			if r.URL.Query().Get("workspace_id") != view.WorkspaceID || r.Header.Get("X-Gateway-User-ID") != developmentAdmin || r.Header.Get("Authorization") != "Bearer consumer-fixture" {
				t.Errorf("wrong company Agent discovery identity or workspace")
			}
			gatewayFixtureAgents(w)
		case "POST /v1/tasks":
			submits++
			raw, err := io.ReadAll(r.Body)
			var input agentgateway.Submission
			if err != nil || json.Unmarshal(raw, &input) != nil || input.IdempotencyKey != expectedRun ||
				input.AgentID != fixtureAuthorAgent || input.WorkspaceID != view.WorkspaceID || r.Header.Get("X-Gateway-User-ID") != developmentAdmin {
				t.Errorf("wrong Gateway scope or idempotency key")
			}
			if submits == 1 {
				original = raw
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			if !bytes.Equal(raw, original) {
				t.Error("submission changed between attempts")
			}
			writeJSON(w, http.StatusAccepted, map[string]string{"task_id": taskID})
		case "GET /v1/tasks/" + taskID:
			writeJSON(w, http.StatusOK, view)
		case "POST /v1/nodes/" + manager + "/register", "POST /v1/nodes/" + manager + "/heartbeat":
			beat := agentgateway.Heartbeat{Assignments: []agentgateway.Assignment{assignment}}
			beat.Agent.ID, beat.Agent.Kind, beat.Agent.Route = manager, "manager", route
			writeJSON(w, http.StatusOK, beat)
		case "POST /v1/nodes/" + manager + "/attempts/" + remoteAttempt + "/finish":
			finishes++
			var in struct {
				Status    string `json:"status"`
				Reclaimed bool   `json:"reclaimed"`
				Version   int64  `json:"lease_version"`
				Reference string `json:"result_ref"`
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Status != "succeeded" || !in.Reclaimed ||
				in.Version != 1 || !strings.HasPrefix(in.Reference, "whippet:"+expectedRun+":") {
				t.Error("invalid finish receipt")
			}
			view.Status, view.ResultRef = in.Status, in.Reference
			w.WriteHeader(http.StatusBadGateway)
		default:
			t.Errorf("unexpected Gateway path %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(gateway.Close)
	config := AgentGatewayConfig{
		URL: gateway.URL, ProjectID: project, ProjectKey: "consumer-fixture", NodeID: manager,
		NodeToken: "node-fixture", ManagerID: manager, ModelIDs: []string{"test-model"},
		ModelRoute: route,
	}
	if route == "node_direct" {
		t.Setenv("TEST_WHIPPET_SNAPSHOT_CREDENTIAL", "fixture-model-only")
		config.DirectModelsJSON = `{"test-model":{"endpoint":"` + gateway.URL + `/unused","model":"fixture-model","credential_env":"TEST_WHIPPET_SNAPSHOT_CREDENTIAL"}}`
	}
	if err := p.ConfigureAgentGateway(config); err != nil {
		t.Fatal(err)
	}

	workspace, err := p.CreateWorkspace(ctx, "Gateway fixture")
	if err != nil {
		t.Fatal(err)
	}
	view.WorkspaceID = workspace.ID
	const prompt = "請整理這個工作區的 Playwright 測試範圍。"
	actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
	userCtx := context.WithValue(ctx, actorContextKey{}, actor)
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "gateway", "not-assigned", "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unassigned company Agent accepted: %v", err)
	}
	if route, err := readGatewayRoute(ctx, p.DB, workspace.ID); err != nil || route.Mode != "legacy" {
		t.Fatalf("failed mapping changed route: %+v %v", route, err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "gateway", fixtureAuthorAgent, fixtureExternalAgent, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := p.CreateWorkspaceAuthor(ctx, workspace.ID, prompt, workspace.Revision, 0); !errors.Is(err, errForbidden) {
		t.Fatalf("author accepted without trusted actor: %v", err)
	}
	sub, err := p.CreateWorkspaceAuthor(userCtx, workspace.ID, prompt, workspace.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	expectedRun = sub.Run.ID
	if err := p.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	if legacy, err := p.Claim(ctx, manager, 1); err != nil || legacy != nil {
		t.Fatalf("Gateway run leaked to legacy claim: %v %v", legacy, err)
	}
	p.nodeConnections.Store(manager, siteAIConnectionView{
		ManagerID: manager, GatewayAuthor: true, LastHeartbeat: time.Now(),
	})

	worker := gatewayController{store: p}
	if err := worker.reconcile(ctx, expectedRun); err == nil {
		t.Fatal("expected uncertain submit")
	}
	restarted := gatewayController{store: p}
	if err := restarted.reconcile(ctx, expectedRun); err != nil || submits != 2 {
		t.Fatalf("submit was not recovered: %v calls=%d", err, submits)
	}
	view.Status = "running"
	assignment = agentgateway.Assignment{
		Lease: agentgateway.Lease{AttemptID: remoteAttempt, Version: 1}, TaskID: taskID, ProjectID: project,
		WorkspaceID: workspace.ID, UserID: developmentAdmin, AgentID: fixtureAuthorAgent, Capability: gatewayAuthorCapability,
		Input:     []byte(jsonText(gatewayAuthorInput{RunID: expectedRun})),
		ExpiresAt: view.Attempt.ExpiresAt, ModelID: "test-model", ModelRoute: route,
		Harness: "Use the synthetic QA workflow.", DomainInstructions: "Use fixture terminology.", Skills: []string{"workspace-author"},
	}
	wrong := assignment
	wrong.UserID = developmentQA
	if err := restarted.bind(ctx, wrong); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong user assignment accepted: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := restarted.heartbeat(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	bound, err := p.Assignments(ctx, manager)
	if err != nil || len(bound) != 1 || !bound[0].Gateway {
		t.Fatalf("expected one local dispatch, got %v: %v", len(bound), err)
	}
	a := bound[0]
	replayed, err := p.DispatchAssignment(ctx, manager, assignmentState{ActiveAttempt: ActiveAttempt{RunID: a.ID, AttemptID: a.AttemptID}, Status: a.Status})
	if err != nil || replayed == nil || a.Author == nil || a.Author.CompanyAgent == nil ||
		a.Author.CompanyAgent.Harness != assignment.Harness || a.Author.CompanyAgent.DomainInstructions != assignment.DomainInstructions ||
		jsonText(replayed.Author) != jsonText(a.Author) {
		t.Fatalf("dispatch replay lost the frozen company snapshot: %v", err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "draining", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "legacy", "", "", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("premature rollback: %v", err)
	}
	artifact, err := p.Artifacts.Save(expectedRun, a.AttemptID, "author.json", strings.NewReader(`{"message":"已核對測試範圍。"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SaveArtifact(ctx, artifact); err != nil {
		t.Fatal(err)
	}
	if err := p.Complete(ctx, manager, expectedRun, a.AttemptID, Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if projection, err := p.Run(ctx, expectedRun); err != nil || Terminal(projection.Status) {
		t.Fatalf("candidate committed before Gateway finish: %+v, %v", projection, err)
	}
	if err := restarted.reconcile(ctx, expectedRun); err == nil {
		t.Fatal("expected uncertain finish")
	}
	restarted = gatewayController{store: p}
	if err := restarted.reconcile(ctx, expectedRun); err != nil || finishes != 1 {
		t.Fatalf("finish was not recovered: %v calls=%d", err, finishes)
	}
	if err := p.Complete(ctx, manager, expectedRun, a.AttemptID, Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE run_id=$1 AND role='assistant'`, expectedRun).Scan(&count); err != nil || count != 1 {
		t.Fatalf("candidate was not applied exactly once: %d, %v", count, err)
	}
	if route, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "legacy", "", "", ""); err != nil || route.PendingTasks != 0 {
		t.Fatalf("reconciled workspace could not roll back: %+v, %v", route, err)
	}
}

func TestGatewayReconcilesCancelledQueuedTasksInBatches(t *testing.T) {
	for _, engine := range []string{"builtin", "external"} {
		t.Run(engine, func(t *testing.T) {
			p, ctx := workspaceTestDB(t)
			if err := p.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			const project = "whippet-fixture"
			var mu sync.Mutex
			tasks := make(map[string]agentgateway.Task)
			lookups := 0
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1/agents":
					gatewayFixtureAgents(w)
				case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks":
					var in agentgateway.Submission
					if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					id := "task-" + in.IdempotencyKey
					capability := gatewayAuthorCapability
					if in.AgentID == fixtureExternalAgent {
						capability = gatewayExternalCapability
					}
					tasks[id] = agentgateway.Task{ID: id, ProjectID: project, WorkspaceID: in.WorkspaceID,
						UserID: r.Header.Get("X-Gateway-User-ID"), AgentID: in.AgentID, Capability: capability, Status: "queued"}
					writeJSON(w, http.StatusAccepted, map[string]string{"task_id": id})
				case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
					lookups++
					id := strings.TrimPrefix(r.URL.Path, "/v1/tasks/")
					writeJSON(w, http.StatusOK, tasks[id])
				default:
					t.Errorf("unexpected Gateway path %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(gateway.Close)
			if err := p.ConfigureAgentGateway(AgentGatewayConfig{
				URL: gateway.URL, ProjectID: project, ProjectKey: "consumer-fixture", NodeID: "managed", NodeToken: "managed-fixture",
				ManagerID: "managed", ModelIDs: []string{"test-model"}, ExternalNodeID: "external", ExternalNodeToken: "external-fixture",
			}); err != nil {
				t.Fatal(err)
			}

			control := gatewayController{store: p, external: engine == "external", draining: engine == "builtin", heartbeatDue: time.Now().Add(time.Minute)}
			const total = 10
			var runs []Run
			for i := 0; i < total; i++ {
				run := queueGatewayFixtureAuthor(t, p, ctx, engine)
				runs = append(runs, run)
				if err := control.reconcile(ctx, run.ID); err != nil {
					t.Fatal(err)
				}
			}
			mu.Lock()
			for _, run := range runs[1:] {
				id := "task-" + run.ID
				task := tasks[id]
				task.Status = "cancelled"
				tasks[id] = task
			}
			mu.Unlock()

			if err := control.step(ctx); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			firstBatch := lookups
			mu.Unlock()
			if firstBatch != 8 {
				t.Fatalf("first reconciliation batch made %d lookups, want 8", firstBatch)
			}
			last := runs[total-1]
			if got, err := p.Run(ctx, last.ID); err != nil || got.Status != "queued" {
				t.Fatalf("last task must wait for the next batch: %s %v", got.Status, err)
			}
			if err := control.step(ctx); err != nil {
				t.Fatal(err)
			}
			for i, run := range runs {
				wantStatus, wantPending := "cancelled", 0
				if i == 0 {
					wantStatus, wantPending = "queued", 1
				}
				var status string
				var unclaimed, slotReleased bool
				if err := p.DB.QueryRowContext(ctx, `SELECT status,attempt_id IS NULL,slot_released FROM runs WHERE id=$1`, run.ID).
					Scan(&status, &unclaimed, &slotReleased); err != nil || status != wantStatus || !unclaimed || (i > 0 && !slotReleased) {
					t.Fatalf("run %d: want %s without an attempt, got %s (unclaimed=%v, released=%v): %v", i, wantStatus, status, unclaimed, slotReleased, err)
				}
				route, err := readGatewayRoute(ctx, p.DB, run.WorkspaceID)
				if err != nil || route.PendingTasks != wantPending {
					t.Fatalf("run %d: pending tasks = %d, want %d (%v)", i, route.PendingTasks, wantPending, err)
				}
			}
		})
	}
}

func queueGatewayFixtureAuthor(t *testing.T, p *Postgres, ctx context.Context, engine string) Run {
	t.Helper()
	workspace, userCtx := gatewayFixtureAuthorWorkspace(t, p, ctx, engine)
	submission, err := p.CreateWorkspaceAuthor(userCtx, workspace.ID, "請整理這個工作區的 Playwright 測試範圍。", workspace.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	return submission.Run
}

func gatewayFixtureAuthorWorkspace(t *testing.T, p *Postgres, ctx context.Context, engine string) (Workspace, context.Context) {
	t.Helper()
	workspace, err := p.CreateWorkspace(ctx, "Gateway fixture")
	if err != nil {
		t.Fatal(err)
	}
	if engine == "external" {
		workspace, err = p.SetAuthorEngine(ctx, workspace.ID, workspace.Revision, engine)
		if err != nil {
			t.Fatal(err)
		}
	}
	actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
	author, external := fixtureAuthorAgent, ""
	if engine == "external" {
		author, external = "", fixtureExternalAgent
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "gateway", author, external, ""); err != nil {
		t.Fatal(err)
	}
	return workspace, context.WithValue(ctx, actorContextKey{}, actor)
}

func TestGatewayValidationSnapshotsBrowserAgent(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	if err := p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	w, err := p.CreateWorkspace(ctx, "Browser verification")
	if err != nil {
		t.Fatal(err)
	}
	actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
	userCtx := context.WithValue(ctx, actorContextKey{}, actor)
	const browser = "fixture-verify"
	gateway := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/agents" || r.URL.Query().Get("workspace_id") != w.ID {
			t.Errorf("unexpected discovery %s", r.URL)
		}
		writeJSON(out, http.StatusOK, map[string]any{"agents": []agentgateway.Agent{{ID: browser, Name: "Browser verification"}}})
	}))
	defer gateway.Close()
	if err := p.ConfigureAgentGateway(AgentGatewayConfig{URL: gateway.URL, ProjectID: "fixture", ProjectKey: "consumer", NodeID: "manager", NodeToken: "node", ManagerID: "manager", ModelIDs: []string{"model"}}); err != nil {
		t.Fatal(err)
	}
	test, err := p.CreateTest(ctx, w.ID, "browser", "")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.SaveDraft(ctx, test.ID, session.ID, session.Draft.Revision, "test('validate', async () => {});")
	if err != nil {
		t.Fatal(err)
	}
	validate := func(ctx context.Context) Run {
		t.Helper()
		run, err := p.ValidateDraft(ctx, test.ID, session.ID, draft.Revision)
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	local := validate(userCtx)
	var routed bool
	if err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_author_dispatches WHERE run_id=$1)`, local.ID).Scan(&routed); err != nil || routed {
		t.Fatal("unexpected legacy dispatch", err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, w.ID, "gateway", "", "", browser); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ValidateDraft(ctx, test.ID, session.ID, draft.Revision); !errors.Is(err, errForbidden) {
		t.Fatal("missing identity should fail", err)
	}
	run := validate(userCtx)
	var id, key, actorID, inputID string
	var team bool
	if err := p.DB.QueryRowContext(ctx, `SELECT g.actor_id,g.submission->>'agent_id',g.submission->>'idempotency_key',g.submission->'input'->>'run_id',r.team_mode IS NOT NULL FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id WHERE g.run_id=$1`, run.ID).Scan(&actorID, &id, &key, &inputID, &team); err != nil || id != browser || key != run.ID || inputID != run.ID || actorID != developmentAdmin || team {
		t.Fatal("browser dispatch lost run or actor", err, id, key, inputID, actorID, team)
	}
	token, _, err := p.CreateAgentToken(ctx, w.ID, "Browser validator")
	if err != nil {
		t.Fatal(err)
	}
	tokenRun := validate(context.WithValue(ctx, gatewayTokenActorKey{}, token))
	var tokenID string
	if err := p.DB.QueryRowContext(ctx, `SELECT actor_token_id FROM gateway_author_dispatches WHERE run_id=$1 AND actor_id IS NULL`, tokenRun.ID).Scan(&tokenID); err != nil || tokenID != token.ID {
		t.Fatal("browser token identity lost", err)
	}
	// Reconciliation can run as a different user or with no request context.
	// Verify that an automatic follow-up retains the original author principal.
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, tc := range []struct{ run, user, token string }{{run.ID, developmentAdmin, ""}, {tokenRun.ID, "", token.ID}} {
		a, err := p.gatewayValidationAdmission(context.WithValue(ctx, actorContextKey{}, platformActor{user: presentUser(developmentQA, "QA", superAdmin)}), tx, w.ID, validationSource{authorRunID: tc.run})
		if err != nil || a == nil || a.actor != tc.user || a.token != tc.token {
			t.Fatalf("original actor lost: %+v %v", a, err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, w.ID, "draining", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ValidateDraft(userCtx, test.ID, session.ID, draft.Revision); !errors.Is(err, errGatewayDraining) {
		t.Fatal("draining browser dispatch accepted", err)
	}
}
