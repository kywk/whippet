//go:build integration

package assembly

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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

func TestGatewayAdminRoutingHTTP(t *testing.T) {
	p, ctx := gatewayConfigTestDB(t)
	workspace, err := p.WorkspaceService.CreateWorkspace(ctx, "Corgi route fixture")
	if err != nil {
		t.Fatal(err)
	}
	api := newFixtureAPI(p, nil, nil, core.NewID(), slog.New(slog.NewTextHandler(io.Discard, nil))).WithAdminAccess(fixtureAdminKey, fixtureOrigin)
	f := &archiveFixture{t: t, ctx: ctx, store: p, handler: api.Handler(nil)}
	path := "/api/admin/workspaces/" + workspace.ID + "/agent-gateway"
	f.cookie = f.platform("POST", "/api/dev-login", `{"userId":"dev-site-admin"}`, 200).Result().Cookies()[0]
	f.platform("GET", path, "", 403)
	f.platform("PUT", path, `{}`, 403)
	f.cookie = nil
	f.cookie = f.platform("POST", "/api/dev-login", `{"userId":"dev-admin"}`, 200).Result().Cookies()[0]
	f.platform("PUT", path, `{}`, 503)

	var mu sync.Mutex
	var keys []string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/targets" || r.Header.Get("X-Gateway-User-ID") != access.DevelopmentAdmin {
			t.Errorf("wrong target discovery request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		keys = append(keys, key)
		switch key {
		case "unpublished":
			writeJSON(w, 200, agentgateway.TargetsResponse{})
		case "rejected":
			writeJSON(w, 401, map[string]any{"error": map[string]string{"code": "unauthenticated"}})
		default:
			writeJSON(w, 200, agentgateway.TargetsResponse{PublicationRevision: 1, Targets: []agentgateway.PublishedTarget{
				{Target: agentgateway.Target{Type: "group", ID: "author-chain"}},
				{Target: agentgateway.Target{Type: "agent", ID: "author-chain"}},
			}})
		}
	}))
	t.Cleanup(gateway.Close)
	if err := p.Corgi.Configure(corgi.AgentGatewayConfig{URL: gateway.URL, NodeID: "managed", NodeToken: "node", ManagerID: "manager", ModelIDs: []string{"model"}}); err != nil {
		t.Fatal(err)
	}
	f.platform("PUT", path, `{}`, 400)
	update := func(key string) gatewayRouteUpdate {
		out := gatewayFixtureRoute("scope", key, "", "", "author-chain")
		out.AuthorTarget = &corgi.GatewayWorkspaceTarget{Type: "group", ID: "author-chain"}
		return out
	}
	// Unspecified targets are omitted in requests, just as in a key rotation.
	put := func(body map[string]any, status int) gatewayRoute {
		t.Helper()
		out := f.platform("PUT", path, core.JSONText(body), status)
		if strings.Contains(out.Body.String(), "projectKey") || strings.Contains(out.Body.String(), "fixture-rotation-key") {
			t.Fatal("the Project Key appeared in the response")
		}
		var current gatewayRoute
		if status == 200 {
			f.decode(out.Body.Bytes(), &current)
		}
		return current
	}
	input := map[string]any{"corgiWorkspaceId": fixtureCorgiWorkspace, "corgiProjectId": "scope",
		"authorTarget": update("").AuthorTarget, "browserTarget": update("").BrowserTarget, "projectKey": "unpublished"}
	put(input, 404)
	input["projectKey"] = "rejected"
	put(input, 503)
	input["projectKey"] = "first-key"
	input["externalTarget"] = input["authorTarget"]
	put(input, 400)
	delete(input, "externalTarget")
	enabled := put(input, 200)
	if !enabled.KeyConfigured || enabled.KeyVersion != 1 || enabled.AuthorTarget.Type != "group" || enabled.BrowserTarget.Type != "agent" {
		t.Fatalf("unexpected enabled route: %+v", enabled)
	}
	actor := platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)}
	userCtx := withActor(ctx, actor)
	queueCutoverValidation(t, p, userCtx, workspace.ID)
	put(map[string]any{"corgiProjectId": "new-project"}, 409)
	put(map[string]any{"projectKey": "rejected"}, 503)
	until := time.Now().UTC().Add(14 * 24 * time.Hour).Truncate(time.Second)
	rotated := put(map[string]any{"projectKey": "fixture-rotation-key", "keyExpiresAt": until}, 200)
	if rotated.KeyVersion != 2 || rotated.CorgiProjectID != "scope" ||
		rotated.KeyExpiresAt == nil || !rotated.KeyExpiresAt.Equal(until) || *rotated.AuthorTarget != *enabled.AuthorTarget {
		t.Fatalf("rotation did not preserve the route and in-flight Run: %+v", rotated)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(keys, " ") != "unpublished rejected first-key rejected fixture-rotation-key" {
		t.Fatalf("unexpected target preflights: %v", keys)
	}
}

func TestGatewayWorkspaceGovernanceBackoff(t *testing.T) {
	for _, tc := range []struct {
		status  int
		code    string
		seconds int
	}{
		{401, "credential_suspended", 60},
		{401, "unauthenticated", 60},
		{403, "project_suspended", 60},
		{429, "rate_limited", 19},
	} {
		t.Run(tc.code, func(t *testing.T) {
			p, ctx := gatewayConfigTestDB(t)
			type request struct{ key, method, path, body string }
			var mu sync.Mutex
			var requests []request
			var blocked bool
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				var body []byte
				if r.Body != nil {
					body, _ = io.ReadAll(r.Body)
				}
				if r.Header.Get("X-Gateway-User-ID") != access.DevelopmentAdmin || (key != "alpha-key" && key != "beta-key") {
					t.Error("request did not carry the pinned Workspace's identity")
				}
				requests = append(requests, request{key, r.Method, r.URL.Path, string(body)})
				switch {
				case r.Method == "GET" && r.URL.Path == "/v1/targets":
					gatewayFixtureTargets(w, fixtureBrowserAgent)
				case r.Method == "POST" && r.URL.Path == "/v1/tasks":
					if blocked && key == "alpha-key" {
						if tc.status == http.StatusTooManyRequests {
							w.Header().Set("Retry-After", "19")
						}
						writeJSON(w, tc.status, map[string]any{"error": map[string]string{"code": tc.code}})
						return
					}
					var in agentgateway.Submission
					if err := json.Unmarshal(body, &in); err != nil {
						t.Error(err)
					}
					writeJSON(w, 202, map[string]string{"task_id": "task-" + in.IdempotencyKey})
				case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
					writeJSON(w, 200, agentgateway.TaskLookup{Task: agentgateway.Task{
						ID: strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), WorkspaceID: fixtureCorgiWorkspace, ProjectID: "alpha",
						UserID: access.DevelopmentAdmin, AgentID: fixtureBrowserAgent, Capability: gatewayBrowserVerifyCapability,
						Status: "queued", Reason: "project_concurrency_exhausted",
					}})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(404)
				}
			}))
			t.Cleanup(gateway.Close)
			cfg := corgi.AgentGatewayConfig{URL: gateway.URL, NodeID: "managed", NodeToken: "node", ManagerID: "manager", ModelIDs: []string{"model"}}
			if err := p.Corgi.Configure(cfg); err != nil {
				t.Fatal(err)
			}
			actor := platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)}
			userCtx := withActor(ctx, actor)
			workspace := func(id string) string {
				t.Helper()
				w, err := p.WorkspaceService.CreateWorkspace(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = p.changeGatewayRoute(ctx, actor, w.ID, gatewayFixtureRoute(id, id+"-key", "", "", fixtureBrowserAgent)); err != nil {
					t.Fatal(err)
				}
				return w.ID
			}
			a, b := workspace("alpha"), workspace("beta")
			existing := queueCutoverValidation(t, p, userCtx, a)
			control := fixtureCorgiController(p, false)
			if err := control.reconcile(ctx, existing.ID); err != nil {
				t.Fatal(err)
			}
			blockedRun := queueCutoverValidation(t, p, userCtx, a)
			freshSameWorkspace := queueCutoverValidation(t, p, userCtx, a)
			unrelated := queueCutoverValidation(t, p, userCtx, b)
			mu.Lock()
			blocked = true
			mu.Unlock()
			if err := control.reconcile(ctx, blockedRun.ID); err == nil {
				t.Fatal("fixture did not return its governance error")
			}
			var retrySeconds float64
			var reason string
			if err := p.DB.QueryRowContext(ctx, `SELECT EXTRACT(EPOCH FROM retry_after-checked_at),last_reason_code
				FROM gateway_author_dispatches WHERE run_id=$1`, blockedRun.ID).Scan(&retrySeconds, &reason); err != nil ||
				retrySeconds != float64(tc.seconds) || reason != tc.code {
				t.Fatalf("unexpected retry timing or reason: %v %s (%v)", retrySeconds, reason, err)
			}
			config, err := p.GatewayWorkspaceConfig(ctx, a)
			if err != nil || core.StringValue(config.LastHealthErrorCode) != tc.code {
				t.Fatalf("wrong Workspace health: %+v (%v)", config, err)
			}
			for _, run := range []rundomain.Run{blockedRun, freshSameWorkspace, existing, unrelated} {
				if err := control.reconcile(ctx, run.ID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := p.RunService.Run(ctx, existing.ID)
			if err != nil || got.Status != "queued" || (got.GatewayReasonCode == "project_concurrency_exhausted") != (tc.status == 403) {
				t.Fatalf("in-flight Lookup during backoff: %+v (%v)", got, err)
			}
			got, err = p.RunService.Run(ctx, blockedRun.ID)
			if err != nil || got.Status != "queued" || got.GatewayReasonCode != tc.code {
				t.Fatalf("governance settled or hid the waiting Run: %+v (%v)", got, err)
			}
			mu.Lock()
			blocked = false
			callCount := len(requests)
			var original string
			for _, call := range requests {
				if call.key == "alpha-key" && call.method == "POST" && strings.Contains(call.body, blockedRun.ID) {
					original = call.body
				}
				if call.key == "alpha-key" && strings.Contains(call.body, freshSameWorkspace.ID) {
					t.Error("same Workspace submitted during the cooldown")
				}
			}
			mu.Unlock()
			if original == "" {
				t.Fatal("no original submission to replay")
			}
			if err := p.DB.QueryRowContext(ctx, `SELECT task_id FROM gateway_author_dispatches WHERE run_id=$1`, unrelated.ID).Scan(new(string)); err != nil {
				t.Fatal("unrelated Workspace was blocked", err)
			}
			// Advance this fixture's persisted backoff and reconnect with the same Vault.
			gatewayConfigExec(t, ctx, p.DB, `UPDATE gateway_author_dispatches SET retry_after=now()-interval '1 second' WHERE run_id=$1`, blockedRun.ID)
			gatewayConfigExec(t, ctx, p.DB, `UPDATE workspace_gateway_configs SET last_health_checked_at=now()-interval '61 seconds' WHERE workspace_id=$1`, a)
			restarted := (&services{DB: p.DB, Nodes: newFixtureNodeService(p)}).WithRun(nil).WithAccess(p.AccessService, p.accessRoles, p.accessTokens, p.accessAudits).WithWorkspace(workspacedomain.Config{Secrets: p.WorkspaceService.SecretVault()}).WithCorgi().WithBrowser().WithPlan().WithAuthor()
			if err := restarted.Corgi.Configure(cfg); err != nil {
				t.Fatal(err)
			}
			if tc.status == 401 || tc.status == 403 {
				if err := fixtureCorgiController(restarted, false).reconcile(ctx, blockedRun.ID); err != nil {
					t.Fatal(err)
				}
				mu.Lock()
				if len(requests) != callCount {
					t.Error("automatically retried denied credentials")
				}
				mu.Unlock()
				key := "alpha-key"
				if _, err := restarted.SaveGatewayWorkspaceConfig(ctx, a, corgi.GatewayWorkspaceConfigUpdate{ProjectKey: &key}); err != nil {
					t.Fatal(err)
				}
			}
			if err := fixtureCorgiController(restarted, false).reconcile(ctx, blockedRun.ID); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(requests) != callCount+1 || requests[callCount].body != original {
				t.Fatal("retry did not reuse the exact submission")
			}
			config, err = p.GatewayWorkspaceConfig(ctx, a)
			if err != nil || config.LastHealthErrorCode != nil {
				t.Fatalf("successful retry did not clear health: %+v (%v)", config, err)
			}
		})
	}
}

func TestGatewayGroupRebindsOnlyNotSentAttempt(t *testing.T) {
	p, ctx := gatewayConfigTestDB(t)
	const manager, node, project = "manager", "node", "fixture-project"
	const taskID = "group-task"
	target := agentgateway.Target{Type: "group", ID: "chain"}
	trace := agentgateway.DispatchTrace{Target: target, PublicationRevision: 1, CandidateAgentIDs: []string{"primary", "backup", "another"}}
	var task agentgateway.Task
	var mu sync.Mutex
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/targets":
			writeJSON(w, 200, agentgateway.TargetsResponse{PublicationRevision: 1, Targets: []agentgateway.PublishedTarget{{Target: target, Strategy: "ordered"}}})
		case "POST /v1/tasks":
			var in agentgateway.Submission
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if decoder.Decode(&in) != nil || in.Target != target {
				t.Error("submission lost its typed Group target")
			}
			writeJSON(w, 202, map[string]string{"task_id": taskID})
		case "GET /v1/tasks/" + taskID:
			writeJSON(w, 200, agentgateway.TaskLookup{Task: task, Dispatch: &trace})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(gateway.Close)
	if err := p.Corgi.Configure(corgi.AgentGatewayConfig{URL: gateway.URL, NodeID: node, NodeToken: "node-token", ManagerID: manager, ModelIDs: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	w, err := p.WorkspaceService.CreateWorkspace(ctx, "Group author")
	if err != nil {
		t.Fatal(err)
	}
	actor := platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)}
	cfg := gatewayFixtureRoute(project, "group-key", "", "", "")
	cfg.AuthorTarget = &corgi.GatewayWorkspaceTarget{Type: target.Type, ID: target.ID}
	if _, err = p.changeGatewayRoute(ctx, actor, w.ID, cfg); err != nil {
		t.Fatal(err)
	}
	userCtx := withActor(ctx, actor)
	run, err := p.AuthorService.CreateWorkspaceAuthor(userCtx, w.ID, "請整理合成測試的範圍。", w.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	controller := fixtureCorgiController(p, false)
	if err = controller.reconcile(ctx, run.Run.ID); err != nil {
		t.Fatal(err)
	}
	assignment := func(member, attempt, model string, version int64) agentgateway.Assignment {
		return agentgateway.Assignment{Lease: agentgateway.Lease{AttemptID: attempt, Version: version}, TaskID: taskID,
			ProjectID: project, WorkspaceID: fixtureCorgiWorkspace, UserID: access.DevelopmentAdmin, Capability: corgi.AuthorCapability,
			AgentID: member, ModelID: model, ModelRoute: "gateway", ExpiresAt: time.Now().Add(time.Minute),
			Input: json.RawMessage(core.JSONText(gatewayAuthorInput{RunID: run.Run.ID})), Harness: "builtin",
		}
	}
	show := func(a agentgateway.Assignment, attempts ...agentgateway.DispatchAttempt) {
		mu.Lock()
		defer mu.Unlock()
		task = agentgateway.Task{ID: taskID, WorkspaceID: fixtureCorgiWorkspace, ProjectID: project, UserID: access.DevelopmentAdmin,
			AgentID: a.AgentID, Capability: corgi.AuthorCapability, Status: "running",
			Attempt: &agentgateway.Attempt{ID: a.AttemptID, NodeID: node, Version: a.Version}}
		trace.Attempts = append(attempts, agentgateway.DispatchAttempt{AgentID: a.AgentID, AttemptID: a.AttemptID, Outcome: "running"})
	}
	first := assignment("primary", "lease-one", "m1", 1)
	show(first)
	if err = controller.bind(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := assignment("backup", "lease-two", "m2", 2)
	prior := agentgateway.DispatchAttempt{AgentID: first.AgentID, AttemptID: first.AttemptID, Outcome: "unknown"}
	show(second, prior)
	if err = controller.bind(ctx, second); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("replacement without not_sent was accepted", err)
	}
	prior.Outcome = "not_sent"
	if err = p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	p.Nodes.PublishHeartbeat(managernode.Connection{ManagerID: manager, GatewayAuthor: true, LastHeartbeat: time.Now()})
	show(second, prior)
	if err = controller.bind(ctx, second); err != nil {
		t.Fatal(err)
	}
	d, err := readFixtureDispatch(ctx, p.DB, run.Run.ID, false)
	if err != nil || d.assignedAgent != second.AgentID || d.modelID != second.ModelID || d.hostAttempt == nil {
		t.Fatalf("replacement receipt did not bind the second member: %+v (%v)", d, err)
	}
	assignments, err := p.AssignmentService.Assignments(ctx, manager)
	if err != nil || len(assignments) != 1 || assignments[0].Author == nil || assignments[0].Author.CompanyAgent == nil ||
		assignments[0].Author.CompanyAgent.Harness != second.Harness {
		t.Fatalf("replacement Worker did not receive the new snapshot (%v)", err)
	}
	third := assignment("another", "lease-three", "m1", 3)
	show(third, prior, agentgateway.DispatchAttempt{AgentID: second.AgentID, AttemptID: second.AttemptID, Outcome: "not_sent"})
	if err = controller.bind(ctx, third); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("a dispatched Worker was rebound", err)
	}
}
