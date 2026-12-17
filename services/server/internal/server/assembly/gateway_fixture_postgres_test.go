//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const fixtureCorgiWorkspace = "whippet-corgi-fixture"

func gatewayFixtureVault(t *testing.T, p *services) {
	t.Helper()
	if p.WorkspaceService.SecretVault() != nil {
		return
	}
	vault, err := workspacedomain.NewSecretVault("QkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkI=")
	if err != nil {
		t.Fatal(err)
	}
	p.WithWorkspace(workspacedomain.Config{Secrets: vault})
}

func gatewayFixtureRoute(project, key, author, external, browser string) gatewayRouteUpdate {
	target := func(id string) *corgi.GatewayWorkspaceTarget {
		if id == "" {
			return nil
		}
		return &corgi.GatewayWorkspaceTarget{Type: "agent", ID: id}
	}
	workspace := fixtureCorgiWorkspace
	return gatewayRouteUpdate{CorgiWorkspaceID: &workspace, CorgiProjectID: &project, ProjectKey: &key,
		AuthorTarget: target(author), ExternalTarget: target(external), BrowserTarget: target(browser)}
}

func gatewayFixtureTargets(w http.ResponseWriter, ids ...string) {
	out := agentgateway.TargetsResponse{PublicationRevision: 1}
	for _, id := range ids {
		out.Targets = append(out.Targets, agentgateway.PublishedTarget{Target: agentgateway.Target{Type: "agent", ID: id}})
	}
	writeJSON(w, http.StatusOK, out)
}

func gatewayFixtureSession(t *testing.T, w http.ResponseWriter, r *http.Request, node, kind, route string,
	assignments []agentgateway.Assignment, onHeartbeat func([]agentgateway.Lease)) bool {
	t.Helper()
	path := "/v1/nodes/" + node
	beat := agentgateway.Heartbeat{Assignments: assignments, IntervalSeconds: 2, LeaseTTLSeconds: 10}
	beat.Agent.ID, beat.Agent.Kind, beat.Agent.Route, beat.Agent.Status = node, kind, route, "online"
	switch r.Method + " " + r.URL.Path {
	case "POST " + path + "/register":
		var in struct {
			Kind        string                             `json:"kind"`
			ModelRoute  string                             `json:"model_route"`
			Models      []string                           `json:"ready_model_ids"`
			Resources   *agentgateway.ResourceCapabilities `json:"agent_resource_capabilities"`
			WorkerPools []agentgateway.WorkerPool          `json:"worker_pools"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Kind != kind || in.ModelRoute != route ||
			in.Models == nil || (len(in.Models) == 0) != (kind == "worker") || in.Resources == nil ||
			!slices.Equal(in.Resources.ManifestVersions, []int{2}) || !slices.Equal(in.Resources.RuntimeCapabilities, []string{"layered_load"}) {
			t.Error("incorrect single-track node registration")
			w.WriteHeader(http.StatusBadRequest)
			break
		}
		if kind == "worker" && (len(in.WorkerPools) != 1 || in.WorkerPools[0] != (agentgateway.WorkerPool{
			PoolID: "default", Capacity: 1, ProviderID: "fixture-provider", Model: "fixture-external-model",
		})) || kind == "manager" && len(in.WorkerPools) != 0 {
			t.Error("incorrect Worker pool registration")
		}
		writeJSON(w, http.StatusOK, beat)
	case "POST " + path + "/sessions":
		writeJSON(w, http.StatusCreated, map[string]any{
			"session_id": "fixture-session", "epoch": 1, "heartbeat_interval_seconds": 2, "lease_ttl_seconds": 10, "poll_wait_max_seconds": 1,
			"transports": map[string]string{"websocket": path + "/sessions/fixture-session/stream", "long_poll": path + "/sessions/fixture-session/poll"},
		})
	case "GET " + path + "/sessions/fixture-session/stream":
		w.WriteHeader(http.StatusUpgradeRequired)
	case "POST " + path + "/sessions/fixture-session/poll":
		var in struct {
			Leases []agentgateway.Lease `json:"leases"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			t.Error("invalid heartbeat")
			w.WriteHeader(http.StatusBadRequest)
			break
		}
		if onHeartbeat != nil {
			onHeartbeat(in.Leases)
		}
		writeJSON(w, http.StatusOK, agentgateway.SessionState{Heartbeat: beat, Type: "state", WorkAvailable: len(assignments) > 0})
	case "DELETE " + path + "/sessions/fixture-session":
		w.WriteHeader(http.StatusNoContent)
	default:
		return false
	}
	return true
}

func waitGatewayFixture(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for Gateway fixture")
}

func startGatewayFixtureSession(t *testing.T, p *services, ctx context.Context, external bool) {
	t.Helper()
	ctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- fixtureCorgiController(p, external).runSession(ctx, log, nil)
	}()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil && ctx.Err() == nil {
			t.Error(err)
		}
	})
	if external {
		waitGatewayFixture(t, func() bool {
			return p.Corgi.ExternalReady()
		})
	}
}

func configureTestAuthorTarget(t *testing.T, p *services, ctx context.Context, workspace, engine string) error {
	t.Helper()
	if !p.Corgi.Configured() {
		upstream := httptest.NewServer(authorTestGateway(t, p))
		t.Cleanup(upstream.Close)
		err := p.Corgi.Configure(corgi.AgentGatewayConfig{URL: upstream.URL, NodeID: "managed", NodeToken: "managed-token", ManagerID: "managed",
			ExternalNodeID: "external", ExternalNodeToken: "external-token", ExternalProviderID: "fixture-provider", ExternalModelID: "fixture-external-model", ModelIDs: []string{"fixture-model"}})
		if err != nil {
			return err
		}
	}
	gatewayFixtureVault(t, p)
	author, external := fixtureAuthorAgent, ""
	if engine == "external" {
		author, external = "", fixtureExternalAgent
	}
	args := gatewayFixtureRoute(workspace, "fixture-project-key", author, external, fixtureBrowserAgent)
	args.Fields = make(map[string]json.RawMessage)
	if author == "" {
		args.Fields["authorTarget"] = json.RawMessage("null")
	} else {
		args.Fields["externalTarget"] = json.RawMessage("null")
	}
	_, err := p.changeGatewayRoute(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)}, workspace, args)
	if err == nil && engine == "external" {
		ready := p.Corgi.ExternalReady()
		if !ready {
			startGatewayFixtureSession(t, p, ctx, true)
		}
	}
	return err
}

// Domain tests can deliver an Assignment without running a separate Corgi process.
// Dedicated gateway tests cover HTTP submission, receipt recovery and settlement.
func claimFixtureAssignment(ctx context.Context, p *services, manager string, capacity int) (*rundomain.Assignment, error) {
	return claimFixtureHarness(ctx, p, manager, capacity, "builtin")
}

func claimFixtureHarness(ctx context.Context, p *services, manager string, capacity int, harness string) (*rundomain.Assignment, error) {
	local, err := p.managerWork().Claim(ctx, manager, capacity)
	if err != nil || local != nil || !p.Corgi.Configured() {
		return local, err
	}
	d, err := queuedFixtureDispatch(ctx, p.DB)
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task := d.run
	if _, err = p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET task_id=$2,submit_started=true WHERE run_id=$1`, d.run, task); err != nil {
		return nil, err
	}
	p.Corgi.SetManagerID(manager)
	conn := p.Nodes.Connection(manager)
	conn.ManagerID, conn.GatewayAuthor, conn.LastHeartbeat = manager, true, time.Now()
	p.Nodes.PublishHeartbeat(conn)
	assignment := agentgateway.Assignment{
		Lease: agentgateway.Lease{AttemptID: core.NewID(), Version: 1}, TaskID: task, ProjectID: d.corgiProject,
		WorkspaceID: d.corgiWorkspace, UserID: d.actor, AgentID: d.target.ID, Capability: d.capability(),
		Input: []byte(core.JSONText(gatewayAuthorInput{RunID: d.run})), ExpiresAt: time.Now().Add(time.Minute),
		ModelID: "fixture-model", ModelRoute: "gateway", Harness: harness, Tools: nil,
	}
	if err := fixtureCorgiController(p, false).bind(ctx, assignment); err != nil {
		return nil, err
	}
	items, err := p.AssignmentService.Assignments(ctx, manager)
	for _, item := range items {
		if item.ID == d.run {
			return &item, nil
		}
	}
	return nil, err
}

func completeFixtureAssignment(ctx context.Context, p *services, manager, run, attempt string, result rundomain.Result) error {
	if err := p.RunService.Complete(ctx, manager, run, attempt, result); err != nil {
		return err
	}
	return settleFixtureResult(ctx, p, run, result.Status)
}

func settleFixtureResult(ctx context.Context, p *services, run, status string) error {
	d, err := readFixtureDispatch(ctx, p.DB, run, true)
	if errors.Is(err, core.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.settleGatewayDispatch(ctx, d, status)
}

func managedAuthorTestWorkspace(t *testing.T, ctx context.Context, p *services, name string) (workspacedomain.Workspace, error) {
	t.Helper()
	w, err := p.WorkspaceService.CreateWorkspace(ctx, name)
	if err != nil {
		return w, err
	}
	// Fixture identities: creation adds no implicit member.
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES($1,$2,'workspace_admin'),($1,$3,'qa')`,
		w.ID, access.DevelopmentWorkspaceAdmin, access.DevelopmentQA); err != nil {
		return w, err
	}
	return w, configureTestAuthorTarget(t, p, ctx, w.ID, "builtin")
}

func authorTestGateway(t *testing.T, p *services) http.Handler {
	t.Helper()
	var mu sync.Mutex
	active := map[string]agentgateway.Assignment{}
	grants := map[string]agentgateway.ToolGrant{}
	tasks := map[string]agentgateway.Task{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/targets", func(w http.ResponseWriter, _ *http.Request) {
		gatewayFixtureTargets(w, fixtureAuthorAgent, fixtureExternalAgent, fixtureBrowserAgent)
	})
	leases := map[string]agentgateway.ResourceLease{}
	mux.HandleFunc("POST /v1/resources/leases", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Node string `json:"node_id"`
			ID   string `json:"idempotency_key"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "invalid resource request", 400)
			return
		}
		var project string
		if err := p.DB.QueryRowContext(r.Context(), `SELECT corgi_project_id FROM gateway_browser_reservations WHERE session_id=$1`, req.ID).Scan(&project); err != nil {
			http.NotFound(w, r)
			return
		}
		l := agentgateway.ResourceLease{ID: req.ID, ProjectID: project, WorkspaceID: fixtureCorgiWorkspace, UserID: r.Header.Get("X-Gateway-User-ID"), NodeID: req.Node, Version: 1, Status: "active", ExpiresAt: time.Now().Add(time.Minute)}
		leases[l.ID] = l
		writeJSON(w, 200, l)
	})
	mux.HandleFunc("POST /v1/resources/leases/{id}/{op}", func(w http.ResponseWriter, r *http.Request) {
		l, ok := leases[r.PathValue("id")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.PathValue("op") == "release" {
			l.Status = "released"
		} else {
			l.ExpiresAt = time.Now().Add(time.Minute)
		}
		leases[l.ID] = l
		writeJSON(w, 200, l)
	})
	mux.HandleFunc("POST /v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		var req agentgateway.Submission
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid submission", 400)
			return
		}
		d, err := readFixtureDispatch(r.Context(), p.DB, req.IdempotencyKey, false)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		tasks[d.run] = agentgateway.Task{ID: d.run, WorkspaceID: d.corgiWorkspace, ProjectID: d.corgiProject, UserID: d.actor, AgentID: req.Target.ID, Capability: d.capability(), Status: "queued"}
		writeJSON(w, 202, map[string]string{"task_id": d.run})
	})
	mux.HandleFunc("POST /v1/tasks/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		task, ok := tasks[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		task.Status = "cancelled"
		tasks[id] = task
		delete(active, id)
		writeJSON(w, 200, task)
	})
	mux.HandleFunc("GET /v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, agentgateway.TaskLookup{Task: tasks[r.PathValue("id")]})
	})
	mux.HandleFunc("POST /v1/nodes/external/claim", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Task string `json:"task_id"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "invalid claim", 400)
			return
		}
		task, ok := tasks[req.Task]
		if !ok {
			w.WriteHeader(204)
			return
		}
		a, ok := active[task.ID]
		if !ok {
			a = agentgateway.Assignment{Lease: agentgateway.Lease{AttemptID: core.NewID(), Version: 1}, TaskID: task.ID, ProjectID: task.ProjectID, WorkspaceID: task.WorkspaceID, UserID: task.UserID, AgentID: task.AgentID, Capability: task.Capability, Input: json.RawMessage(core.JSONText(gatewayAuthorInput{RunID: task.ID})), ModelRoute: "external", ExpiresAt: time.Now().Add(time.Minute)}
			active[task.ID] = a
			task.Status = "running"
			task.Attempt = &agentgateway.Attempt{ID: a.AttemptID, NodeID: "external", Version: 1, ExpiresAt: a.ExpiresAt}
			tasks[task.ID] = task
		}
		writeJSON(w, 200, map[string]any{"assignment": a})
	})
	mux.HandleFunc("POST /v1/nodes/{node}/attempts/{attempt}/finish", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Status    string
			ResultRef string `json:"result_ref"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "invalid result", 400)
			return
		}
		for id, a := range active {
			if a.AttemptID == r.PathValue("attempt") {
				task := tasks[id]
				task.Status = req.Status
				task.ResultRef = req.ResultRef
				tasks[id] = task
				delete(active, id)
				writeJSON(w, 200, task)
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /v1/nodes/{node}/attempts/{attempt}/tool-grants", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Call string `json:"call_id"`
			Tool string `json:"tool_id"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "invalid grant", 400)
			return
		}
		d, err := attemptFixtureDispatch(r.Context(), p.DB, r.PathValue("attempt"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		grant := agentgateway.ToolGrant{ID: req.Call, ProjectID: d.corgiProject, WorkspaceID: d.corgiWorkspace, UserID: d.actor, TaskID: core.StringValue(d.task), AttemptID: r.PathValue("attempt"), ToolID: req.Tool, ExpiresAt: time.Now().Add(time.Minute)}
		grants[grant.ID] = grant
		writeJSON(w, 200, grant)
	})
	mux.HandleFunc("POST /v1/tool-grants/{id}/consume", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, grants[r.PathValue("id")]) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/v1/nodes/external/") {
			var assigned []agentgateway.Assignment
			for _, a := range active {
				assigned = append(assigned, a)
			}
			if gatewayFixtureSession(t, w, r, "external", "worker", "external", assigned, nil) {
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func enableSeedAuthorGateway(t *testing.T, ctx context.Context, p *services) context.Context {
	t.Helper()
	if err := configureTestAuthorTarget(t, p, ctx, admWorkspaceID, "builtin"); err != nil {
		t.Fatal(err)
	}
	return withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})
}

func runFixtureBrowserLeases(t *testing.T, ctx context.Context, p *services, manager string, engine *server.Engine) {
	t.Helper()
	p.Corgi.SetManagerID(manager)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Corgi.RunBrowsers(ctx, corgiRuntime(p.BrowserService, engine), slog.Default())
	}()
	t.Cleanup(func() { cancel(); <-done })
}
