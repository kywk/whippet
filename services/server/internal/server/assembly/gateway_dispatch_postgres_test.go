//go:build integration

package assembly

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

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	managernode "github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const fixtureAuthorAgent = "fixture-author"
const fixtureExternalAgent = "fixture-external"

func TestGatewayAuthorRecoversLostReceipts(t *testing.T) {
	p, ctx := gatewayConfigTestDB(t)
	p.AuthorIntent = allowFixtureAuthorIntent
	files, _ := rundomain.NewLocalArtifacts(t.TempDir())
	p.WithRun(files)

	const (
		manager       = "gateway-fixture-manager"
		project       = "whippet-fixture"
		taskID        = "task-fixture"
		remoteAttempt = "attempt-fixture"
	)
	view := agentgateway.Task{
		ID: taskID, ProjectID: project, UserID: access.DevelopmentAdmin, AgentID: fixtureAuthorAgent, Capability: corgi.AuthorCapability,
		Status: "queued", Attempt: &agentgateway.Attempt{ID: remoteAttempt, NodeID: manager, Version: 1, ExpiresAt: time.Now().Add(time.Minute)},
	}
	var original []byte
	var assignment agentgateway.Assignment
	submits, finishes := 0, 0
	var expectedRun string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/targets":
			if r.URL.RawQuery != "" || r.Header.Get("X-Gateway-User-ID") != access.DevelopmentAdmin || r.Header.Get("Authorization") != "Bearer consumer-fixture" {
				t.Errorf("wrong company Agent discovery identity or workspace")
			}
			gatewayFixtureTargets(w, fixtureAuthorAgent, fixtureExternalAgent)
		case "POST /v1/tasks":
			submits++
			raw, err := io.ReadAll(r.Body)
			var input agentgateway.Submission
			if err != nil || json.Unmarshal(raw, &input) != nil || input.IdempotencyKey != expectedRun ||
				input.Target != (agentgateway.Target{Type: "agent", ID: fixtureAuthorAgent}) || r.Header.Get("X-Gateway-User-ID") != access.DevelopmentAdmin {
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
			writeJSON(w, http.StatusOK, agentgateway.TaskLookup{Task: view})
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
	config := corgi.AgentGatewayConfig{
		URL: gateway.URL, NodeID: manager,
		NodeToken: "node-fixture", ManagerID: manager, ModelIDs: []string{"test-model"},
	}
	if err := p.Corgi.Configure(config); err != nil {
		t.Fatal(err)
	}

	workspace, err := p.WorkspaceService.CreateWorkspace(ctx, "Gateway fixture")
	if err != nil {
		t.Fatal(err)
	}
	view.WorkspaceID = fixtureCorgiWorkspace
	const prompt = "請整理這個工作區的 Playwright 測試範圍。"
	actor := platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)}
	userCtx := withActor(ctx, actor)
	if _, err := p.AuthorService.CreateWorkspaceAuthor(userCtx, workspace.ID, prompt, workspace.Revision, 0); !errors.Is(err, corgi.ErrUnavailable) {
		t.Fatalf("workspace without Corgi settings: got %v, want gateway_unavailable", err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, gatewayFixtureRoute(project, "consumer-fixture", "not-assigned", "", "")); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unassigned company Agent accepted: %v", err)
	}
	if route, err := p.Corgi.ReadRoute(ctx, workspace.ID); err != nil || route.KeyConfigured {
		t.Fatalf("failed mapping changed route: %+v %v", route, err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, gatewayFixtureRoute(project, "consumer-fixture", fixtureAuthorAgent, fixtureExternalAgent, "")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AuthorService.CreateWorkspaceAuthor(ctx, workspace.ID, prompt, workspace.Revision, 0); !errors.Is(err, core.ErrForbidden) {
		t.Fatalf("author accepted without trusted actor: %v", err)
	}
	sub, err := p.AuthorService.CreateWorkspaceAuthor(userCtx, workspace.ID, prompt, workspace.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	expectedRun = sub.Run.ID
	if err := p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	if legacy, err := p.managerWork().Claim(ctx, manager, 1); err != nil || legacy != nil {
		t.Fatalf("Gateway run leaked to legacy claim: %v %v", legacy, err)
	}
	p.Nodes.PublishHeartbeat(managernode.Connection{
		ManagerID: manager, GatewayAuthor: true, LastHeartbeat: time.Now(),
	})

	worker := fixtureCorgiController(p, false)
	if err := worker.reconcile(ctx, expectedRun); err == nil {
		t.Fatal("expected uncertain submit")
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET retry_after=now()-interval '1 second'
		WHERE run_id=$1 AND retry_after-checked_at BETWEEN interval '1 second' AND interval '1.25 seconds'`, expectedRun); err != nil {
		t.Fatal(err)
	}
	restarted := fixtureCorgiController(p, false)
	if err := restarted.reconcile(ctx, expectedRun); err != nil || submits != 2 {
		t.Fatalf("submit was not recovered: %v calls=%d", err, submits)
	}
	view.Status = "running"
	assignment = agentgateway.Assignment{
		Lease: agentgateway.Lease{AttemptID: remoteAttempt, Version: 1}, TaskID: taskID, ProjectID: project,
		WorkspaceID: fixtureCorgiWorkspace, UserID: access.DevelopmentAdmin, AgentID: fixtureAuthorAgent, Capability: corgi.AuthorCapability,
		Input:     []byte(core.JSONText(gatewayAuthorInput{RunID: expectedRun})),
		ExpiresAt: view.Attempt.ExpiresAt, ModelID: "test-model", ModelRoute: "gateway",
		Harness: "builtin", DomainInstructions: "Use fixture terminology.", Skills: []string{"workspace-author"},
	}
	wrong := assignment
	wrong.UserID = access.DevelopmentQA
	if err := restarted.bind(ctx, wrong); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("wrong user assignment accepted: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := restarted.bind(ctx, assignment); err != nil {
			t.Fatal(err)
		}
	}
	bound, err := p.AssignmentService.Assignments(ctx, manager)
	if err != nil || len(bound) != 1 || !bound[0].Gateway {
		t.Fatalf("expected one local dispatch, got %v: %v", len(bound), err)
	}
	a := bound[0]
	replayed, err := p.AssignmentService.DispatchAssignment(ctx, manager, managernode.AssignmentState{ActiveAttempt: core.ActiveAttempt{RunID: a.ID, AttemptID: a.AttemptID}, Status: a.Status})
	if err != nil || replayed == nil || a.Author == nil || a.Author.CompanyAgent == nil ||
		a.Author.CompanyAgent.Harness != assignment.Harness || a.Author.CompanyAgent.DomainInstructions != assignment.DomainInstructions ||
		core.JSONText(replayed.Author) != core.JSONText(a.Author) {
		t.Fatalf("dispatch replay lost the frozen company snapshot: %v", err)
	}
	artifact, err := p.Artifacts.Save(expectedRun, a.AttemptID, "author.json", strings.NewReader(`{"message":"已核對測試範圍。"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.RunService.SaveArtifact(ctx, artifact); err != nil {
		t.Fatal(err)
	}
	if err := p.RunService.Complete(ctx, manager, expectedRun, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if projection, err := p.RunService.Run(ctx, expectedRun); err != nil || core.Terminal(projection.Status) {
		t.Fatalf("candidate committed before Gateway finish: %+v, %v", projection, err)
	}
	if err := restarted.reconcile(ctx, expectedRun); err == nil {
		t.Fatal("expected uncertain finish")
	}
	restarted = fixtureCorgiController(p, false)
	if err := restarted.reconcile(ctx, expectedRun); err != nil || finishes != 1 {
		t.Fatalf("finish was not recovered: %v calls=%d", err, finishes)
	}
	if err := p.RunService.Complete(ctx, manager, expectedRun, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE run_id=$1 AND role='assistant'`, expectedRun).Scan(&count); err != nil || count != 1 {
		t.Fatalf("candidate was not applied exactly once: %d, %v", count, err)
	}

}

func TestGatewayReconcilesCancelledQueuedTasksInBatches(t *testing.T) {
	for _, engine := range []string{"builtin", "external"} {
		t.Run(engine, func(t *testing.T) {
			p, ctx := workspaceTestDB(t)

			const project = "whippet-fixture"
			var mu sync.Mutex
			tasks := make(map[string]agentgateway.Task)
			lookups := 0
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1/targets":
					gatewayFixtureTargets(w, fixtureAuthorAgent, fixtureExternalAgent)
				case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks":
					var in agentgateway.Submission
					if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					id := "task-" + in.IdempotencyKey
					capability := corgi.AuthorCapability
					if in.Target.ID == fixtureExternalAgent {
						capability = corgi.ExternalCapability
					}
					tasks[id] = agentgateway.Task{ID: id, ProjectID: project, WorkspaceID: fixtureCorgiWorkspace,
						UserID: r.Header.Get("X-Gateway-User-ID"), AgentID: in.Target.ID, Capability: capability, Status: "queued"}
					writeJSON(w, http.StatusAccepted, map[string]string{"task_id": id})
				case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
					lookups++
					id := strings.TrimPrefix(r.URL.Path, "/v1/tasks/")
					writeJSON(w, http.StatusOK, agentgateway.TaskLookup{Task: tasks[id]})
				default:
					t.Errorf("unexpected Gateway path %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(gateway.Close)
			if err := p.Corgi.Configure(corgi.AgentGatewayConfig{
				URL: gateway.URL, NodeID: "managed", NodeToken: "managed-fixture",
				ManagerID: "managed", ModelIDs: []string{"test-model"}, ExternalNodeID: "external", ExternalNodeToken: "external-fixture", ExternalProviderID: "fixture-provider", ExternalModelID: "fixture-external-model",
			}); err != nil {
				t.Fatal(err)
			}

			control := fixtureCorgiController(p, engine == "external")
			const total = 10
			var runs []rundomain.Run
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
			if got, err := p.RunService.Run(ctx, last.ID); err != nil || got.Status != "queued" {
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
				var pending int
				err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM gateway_author_dispatches WHERE run_id=$1 AND settled_at IS NULL`, run.ID).Scan(&pending)
				if err != nil || pending != wantPending {
					t.Fatalf("run %d: pending tasks = %d, want %d (%v)", i, pending, wantPending, err)
				}
			}
		})
	}
}

func queueGatewayFixtureAuthor(t *testing.T, p *services, ctx context.Context, engine string) rundomain.Run {
	t.Helper()
	workspace, userCtx := gatewayFixtureAuthorWorkspace(t, p, ctx, engine)
	submission, err := p.AuthorService.CreateWorkspaceAuthor(userCtx, workspace.ID, "請整理這個工作區的 Playwright 測試範圍。", workspace.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	return submission.Run
}

func gatewayFixtureAuthorWorkspace(t *testing.T, p *services, ctx context.Context, engine string) (workspacedomain.Workspace, context.Context) {
	t.Helper()
	gatewayFixtureVault(t, p)
	workspace, err := p.WorkspaceService.CreateWorkspace(ctx, "Gateway fixture")
	if err != nil {
		t.Fatal(err)
	}
	actor := platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)}
	author, external := fixtureAuthorAgent, ""
	if engine == "external" {
		author, external = "", fixtureExternalAgent
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, gatewayFixtureRoute("whippet-fixture", "consumer-fixture", author, external, "")); err != nil {
		t.Fatal(err)
	}
	return workspace, withActor(ctx, actor)
}

func TestGatewayValidationSnapshotsBrowserAgent(t *testing.T) {
	p, ctx := workspaceTestDB(t)

	w, err := p.WorkspaceService.CreateWorkspace(ctx, "Browser verification")
	if err != nil {
		t.Fatal(err)
	}
	actor := platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)}
	userCtx := withActor(ctx, actor)
	const browser = "fixture-verify"
	gateway := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/targets" || r.URL.RawQuery != "" {
			t.Errorf("unexpected discovery %s", r.URL)
		}
		gatewayFixtureTargets(out, browser)
	}))
	defer gateway.Close()
	if err := p.Corgi.Configure(corgi.AgentGatewayConfig{URL: gateway.URL, NodeID: "manager", NodeToken: "node", ManagerID: "manager", ModelIDs: []string{"model"}}); err != nil {
		t.Fatal(err)
	}
	test, err := p.TestcaseService.CreateTest(ctx, w.ID, "browser", "")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.TestcaseService.SaveDraft(ctx, test.ID, session.ID, session.Draft.Revision, "test('validate', async () => {});")
	if err != nil {
		t.Fatal(err)
	}
	validate := func(ctx context.Context) rundomain.Run {
		t.Helper()
		run, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, test.ID, session.ID, draft.Revision)
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	// Without Corgi settings validation stays local: queued for a Manager, no Corgi dispatch.
	local, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(userCtx, test.ID, session.ID, draft.Revision)
	if err != nil {
		t.Fatalf("browser validation without Corgi settings: %v", err)
	}
	var dispatches int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM gateway_author_dispatches WHERE run_id=$1`, local.ID).Scan(&dispatches); err != nil || dispatches != 0 {
		t.Fatalf("local validation created %d Corgi dispatches: %v", dispatches, err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now() WHERE id=$1`, local.ID); err != nil {
		t.Fatal(err)
	}
	gatewayFixtureVault(t, p)
	if _, err := p.changeGatewayRoute(ctx, actor, w.ID, gatewayFixtureRoute("fixture", "consumer", "", "", browser)); err != nil {
		t.Fatal(err)
	}
	if _, err := (testcaseHTTP{p.TestcaseService}).ValidateDraft(ctx, test.ID, session.ID, draft.Revision); !errors.Is(err, core.ErrForbidden) {
		t.Fatal("missing identity should fail", err)
	}
	run := validate(userCtx)
	var id, key, actorID, inputID string
	if err := p.DB.QueryRowContext(ctx, `SELECT g.actor_id,g.submission->'target'->>'id',g.submission->>'idempotency_key',g.submission->'input'->>'run_id' FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id WHERE g.run_id=$1`, run.ID).Scan(&actorID, &id, &key, &inputID); err != nil || id != browser || key != run.ID || inputID != run.ID || actorID != access.DevelopmentAdmin {
		t.Fatal("browser dispatch lost run or actor", err, id, key, inputID, actorID)
	}
	token, _, err := p.AccessService.CreateAgentToken(ctx, w.ID, "Browser validator")
	if err != nil {
		t.Fatal(err)
	}
	tokenRun := validate(core.WithAgentToken(ctx, token))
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
	for _, tc := range []struct{ run, user, token string }{{run.ID, access.DevelopmentAdmin, ""}, {tokenRun.ID, "", token.ID}} {
		a, err := fixtureValidationAdmission(p, withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentQA, "QA", core.SuperAdmin)}), tx, w.ID, validationSource{authorRunID: tc.run})
		if err != nil || a == nil || a.actor != tc.user || a.token != tc.token {
			t.Fatalf("original actor lost: %+v %v", a, err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

}

func TestGatewayPreSubmitDisconnectBound(t *testing.T) {
	p, ctx, item, _, _ := m10PlanFixture(t)
	queued := queueCutoverValidation(t, p, ctx, item.WorkspaceID)
	var mu sync.Mutex
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "GET" || r.URL.Path != "/v1/targets" {
			t.Error("unverified submission", r.URL)
		}
		calls++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer gateway.Close()
	if err := p.Corgi.Configure(corgi.AgentGatewayConfig{URL: gateway.URL, NodeID: "managed", NodeToken: "fixture", ManagerID: "managed", ModelIDs: []string{"fixture-model"}}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		_ = fixtureCorgiController(p, false).reconcile(ctx, queued.ID)
		if i < 3 {
			var delay float64
			if err := p.DB.QueryRowContext(ctx, `SELECT extract(epoch from retry_after-checked_at) FROM gateway_author_dispatches WHERE run_id=$1`, queued.ID).Scan(&delay); err != nil || delay < float64(i) || delay > float64(i)+0.25 {
				t.Fatalf("backoff %d %f %v", i, delay, err)
			}
			gatewayConfigExec(t, ctx, p.DB, `UPDATE gateway_author_dispatches SET retry_after=now()-interval '1 second' WHERE run_id=$1`, queued.ID)
		}
	}
	current, err := p.RunService.Run(ctx, queued.ID)
	mu.Lock()
	defer mu.Unlock()
	if err != nil || calls != 3 || current.Status != "failed" {
		t.Fatalf("calls=%d status=%s err=%v", calls, current.Status, err)
	}
}
