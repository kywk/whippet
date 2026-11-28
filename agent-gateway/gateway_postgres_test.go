package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testAdmin = "local-gateway-test-admin"

type fixture struct {
	t      *testing.T
	config Config
	base   string
}

func postgresFixture(t *testing.T) fixture {
	t.Helper()
	raw := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set GATEWAY_TEST_DATABASE_URL to a PostgreSQL test database")
	}
	dsn, err := url.Parse(raw)
	if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") {
		t.Fatal("GATEWAY_TEST_DATABASE_URL must be a PostgreSQL URL")
	}
	db, err := sql.Open("postgres", raw)
	if err != nil {
		t.Fatal(err)
	}
	id, err := randomID("gateway_test_")
	if err != nil {
		t.Fatal(err)
	}
	schema := strings.ToLower(strings.ReplaceAll(id, "-", "_"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
		db.Close()
	})
	params := dsn.Query()
	params.Set("search_path", schema)
	dsn.RawQuery = params.Encode()
	f := fixture{t: t, config: Config{
		DatabaseURL: dsn.String(), AdminToken: testAdmin, EncryptionKey: bytes.Repeat([]byte{7}, 32),
		HeartbeatInterval: time.Second, LeaseTTL: 3 * time.Second,
		Identity: func(r *http.Request) (Identity, error) {
			if r.Header.Get("X-Test-Host-Session") == "verified-project-session" {
				return Identity{Role: RoleProject, ProjectID: "alpha", WorkspaceIDs: []string{"qa"}, UserID: "alice"}, nil
			}
			return Identity{}, nil
		},
	}}
	f.base = f.start()
	return f
}

func (f fixture) start() string {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := Open(ctx, f.config)
	if err != nil {
		f.t.Fatal(err)
	}
	server := httptest.NewServer(app.Handler())
	f.t.Cleanup(func() {
		server.Close()
		app.Close()
	})
	return server.URL
}

type wireResponse struct {
	code int
	body []byte
}

func (f fixture) exchange(method, path, token, user string, body any) (wireResponse, error) {
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return wireResponse{}, err
		}
	}
	request, err := http.NewRequest(method, f.base+"/v1"+path, bytes.NewReader(data))
	if err != nil {
		return wireResponse{}, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	} else {
		request.Header.Set("X-Test-Host-Session", "verified-project-session")
	}
	if user != "" {
		request.Header.Set("X-Gateway-User-ID", user)
	}
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return wireResponse{}, err
	}
	defer response.Body.Close()
	value, err := io.ReadAll(response.Body)
	return wireResponse{response.StatusCode, value}, err
}

func (f fixture) want(code int, method, path, token, user string, body any) wireResponse {
	f.t.Helper()
	got, err := f.exchange(method, path, token, user, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if got.code != code {
		f.t.Fatalf("%s %s: got %d, want %d: %s", method, path, got.code, code, got.body)
	}
	return got
}

func unpack[T any](t *testing.T, r wireResponse) T {
	t.Helper()
	var payload T
	if err := json.Unmarshal(r.body, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func checkFault(t *testing.T, r wireResponse, code string) {
	t.Helper()
	out := unpack[map[string]apiError](t, r)
	if out["error"].Code != code {
		t.Fatalf("expected %s, got %s", code, r.body)
	}
}

func (f fixture) project(id string, policy, limits Policy) {
	f.t.Helper()
	f.want(201, "POST", "/admin/projects", testAdmin, "", map[string]any{
		"id": id, "name": id, "background": "frozen context", "policy": policy, "limits": limits,
	})
	for _, workspace := range limits.WorkspaceIDs {
		f.want(200, "PUT", "/admin/projects/"+id+"/workspaces/"+workspace, testAdmin, "", map[string]any{"name": workspace, "enabled": true})
	}
}

type issuedKey struct {
	Key   ProjectKey `json:"key"`
	Token string     `json:"token"`
}

func (f fixture) key(project string, role Role, workspaces ...string) issuedKey {
	f.t.Helper()
	return unpack[issuedKey](f.t, f.want(201, "POST", "/admin/projects/"+project+"/keys", testAdmin, "",
		map[string]any{"name": "fixture", "role": role, "workspace_ids": workspaces}))
}

func (f fixture) node(id, mode string, projects ...string) string {
	f.t.Helper()
	wire := f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": id, "name": id, "kind": "worker", "mode": mode, "pool_id": "shared", "capacity": 1, "project_ids": projects,
	})
	token := unpack[map[string]json.RawMessage](f.t, wire)["token"]
	var value string
	if err := json.Unmarshal(token, &value); err != nil {
		f.t.Fatal(err)
	}
	f.want(200, "POST", "/nodes/"+id+"/register", value, "", map[string]any{
		"capabilities": []string{"work"}, "ready_model_ids": []string{"assist"},
	})
	return value
}

func (f fixture) submit(token string, input submitTask) string {
	f.t.Helper()
	return unpack[map[string]string](f.t, f.want(202, "POST", "/tasks", token, "alice", input))["task_id"]
}

func (f fixture) task(token, id string) Task {
	f.t.Helper()
	return unpack[Task](f.t, f.want(200, "GET", "/tasks/"+id, token, "alice", nil))
}

func (f fixture) claim(code int, node, token, id string) assignment {
	f.t.Helper()
	response := f.want(code, "POST", "/nodes/"+node+"/claim", token, "", map[string]string{"request_id": id})
	if code != 200 {
		return assignment{}
	}
	return unpack[map[string]assignment](f.t, response)["assignment"]
}

func (f fixture) finish(code int, node, token string, a assignment, status, ref string) wireResponse {
	f.t.Helper()
	return f.want(code, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/finish", token, "", map[string]any{
		"lease_version": a.LeaseVersion, "reclaimed": true, "status": status, "result_ref": ref,
	})
}

func basicPolicy(workspaces ...string) Policy {
	return Policy{
		WorkspaceIDs: workspaces, Capabilities: []string{"work"}, Tools: []string{"records.read"},
		ResourcePools: []string{"shared"}, MaxConcurrency: 1, ModelIDs: []string{"assist"},
	}
}

func taskInput(key string) submitTask {
	return submitTask{WorkspaceID: "qa", Capability: "work", Input: json.RawMessage(`{"x":"synthetic-task","y":1}`), IdempotencyKey: key}
}

func TestPostgresProjectBoundary(t *testing.T) {
	f := postgresFixture(t)
	aPolicy, bPolicy := basicPolicy("qa", "ops"), basicPolicy("qa")
	f.project("alpha", aPolicy, aPolicy)
	f.project("beta", bPolicy, bPolicy)
	aKey := f.key("alpha", RoleProject, "qa")
	aOps := f.key("alpha", RoleProject, "ops").Token
	bKey := f.key("beta", RoleProject, "qa").Token
	projectAdmin := f.key("alpha", RoleProjectAdmin).Token
	checkFault(t, f.want(403, "GET", "/admin/projects", aKey.Token, "alice", nil), "forbidden")
	checkFault(t, f.want(404, "GET", "/admin/projects/beta", projectAdmin, "", nil), "not_found")
	over := aPolicy
	over.MaxConcurrency++
	checkFault(t, f.want(403, "PUT", "/admin/projects/alpha/policy", projectAdmin, "", map[string]any{
		"expected_version": 1, "policy": over,
	}), "policy_denied")
	input := taskInput("dedupe")
	input.Tools = []string{"records.read"}
	id := f.submit(aKey.Token, input)
	input.Input = json.RawMessage(`{"y":1,"x":"synthetic-task"}`)
	if same := f.submit(aKey.Token, input); same != id {
		t.Fatalf("same request returned %s instead of %s", same, id)
	}
	input.Input = json.RawMessage(`null`)
	checkFault(t, f.want(409, "POST", "/tasks", aKey.Token, "alice", input), "idempotency_conflict")
	for _, caller := range []struct{ token, user string }{
		{aKey.Token, "mallory"}, {aOps, "alice"}, {bKey, "alice"},
	} {
		checkFault(t, f.want(404, "GET", "/tasks/"+id, caller.token, caller.user, nil), "not_found")
		checkFault(t, f.want(404, "POST", "/tasks/"+id+"/cancel", caller.token, caller.user, nil), "not_found")
	}
	// Embedded caller gets the verified host identity even with a different asserted header.
	f.want(200, "GET", "/tasks/"+id, "", "untrusted-header", nil)
	node := f.node("shared-node", "managed", "alpha", "beta")
	a := f.claim(200, "shared-node", node, "isolation")
	if a.TaskID != id || a.Background != "frozen context" || a.PolicyVersion != 1 {
		t.Fatalf("assignment lacks its frozen scope: %+v", a)
	}
	toolPath := "/nodes/shared-node/attempts/" + a.AttemptID + "/tool-grants"
	args := map[string]string{"record": "synthetic-private-record"}
	wire := map[string]any{"lease_version": a.LeaseVersion, "call_id": "read-1", "tool_id": "records.read", "arguments": args}
	grant := unpack[ToolGrant](t, f.want(200, "POST", toolPath, node, "", wire))
	if again := unpack[ToolGrant](t, f.want(200, "POST", toolPath, node, "", wire)); grant.ID != again.ID {
		t.Fatal("tool grant request was executed twice")
	}
	consumePath := "/tool-grants/" + grant.ID + "/consume"
	for _, token := range []string{aOps, bKey} {
		checkFault(t, f.want(404, "POST", consumePath, token, "alice", map[string]any{"arguments": args}), "not_found")
	}
	checkFault(t, f.want(409, "POST", consumePath, aKey.Token, "alice",
		map[string]any{"arguments": map[string]string{"record": "modified"}}), "idempotency_conflict")
	f.want(200, "POST", consumePath, aKey.Token, "alice", map[string]any{"arguments": args})
	checkFault(t, f.want(409, "POST", consumePath, aKey.Token, "alice", map[string]any{"arguments": args}), "invalid_state")
	wire["call_id"], wire["tool_id"] = "write", "records.write"
	checkFault(t, f.want(403, "POST", toolPath, node, "", wire), "policy_denied")
	wire["call_id"], wire["tool_id"] = "read-2", "records.read"
	late := unpack[ToolGrant](t, f.want(200, "POST", toolPath, node, "", wire))

	newKey := unpack[issuedKey](t, f.want(201, "POST", "/admin/projects/alpha/keys/"+aKey.Key.ID+"/rotate",
		projectAdmin, "", nil))
	f.want(200, "GET", "/tasks/"+id, newKey.Token, "alice", nil)
	f.want(204, "DELETE", "/admin/projects/alpha/keys/"+aKey.Key.ID, projectAdmin, "", nil)
	checkFault(t, f.want(401, "GET", "/tasks/"+id, aKey.Token, "alice", nil), "unauthenticated")
	checkFault(t, f.want(403, "POST", "/tool-grants/"+late.ID+"/consume", newKey.Token, "alice",
		map[string]any{"arguments": args}), "policy_denied")
	checkFault(t, f.finish(409, "shared-node", node, a, "succeeded", "ref:late"), "stale_lease")
	f.finish(200, "shared-node", node, a, "cancelled", "")
	if got := f.task(newKey.Token, id); got.Status != "cancelled" || got.ReasonCode != "policy_revoked" {
		t.Fatalf("key revocation did not fence the active attempt: %+v", got)
	}
	audit := f.want(200, "GET", "/admin/audit?project_id=alpha", projectAdmin, "", nil)
	if bytes.Contains(audit.body, []byte(args["record"])) || bytes.Contains(audit.body, []byte(aKey.Token)) {
		t.Fatal("audit included a tool argument or key")
	}
	events := unpack[map[string][]AuditEvent](t, audit)["events"]
	var allowed, denied bool
	for _, event := range events {
		if event.ProjectID != "alpha" {
			t.Fatalf("project audit leaked %q", event.ProjectID)
		}
		if event.AttemptID == a.AttemptID && event.UserID == "alice" && event.PolicyVersion == 1 {
			allowed = allowed || (event.Action == "tool.consume" && event.ToolID == "records.read" && event.Outcome == "ok")
			denied = denied || (event.Action == "tool.grant" && event.ToolID == "records.write" && event.Outcome == "policy_denied")
		}
	}
	if !allowed || !denied {
		t.Fatal("audit lacks grant scope and outcomes")
	}
	oldPoolTask := f.submit(newKey.Token, taskInput("bound-to-old-pool"))
	aPolicy.ResourcePools = []string{"shared", "alternate"}
	policyChange := map[string]any{"expected_version": 1, "policy": aPolicy, "limits": aPolicy}
	f.want(200, "PUT", "/admin/projects/alpha/policy", testAdmin, "", policyChange)
	checkFault(t, f.want(409, "PUT", "/admin/projects/alpha/policy", testAdmin, "", policyChange), "version_conflict")
	f.want(200, "PUT", "/admin/nodes/shared-node", testAdmin, "", map[string]any{
		"name": "shared-node", "kind": "worker", "mode": "managed", "pool_id": "alternate",
		"capacity": 1, "project_ids": []string{"alpha", "beta"},
	})
	f.claim(204, "shared-node", node, "old-pool-mismatch")
	if task := f.task(newKey.Token, oldPoolTask); task.Status != "queued" || task.ReasonCode != "no_eligible_node" {
		t.Fatalf("older task acquired a pool outside its snapshot: %+v", task)
	}
	newPoolTask := f.submit(newKey.Token, taskInput("new-pool"))
	allowedPool := f.claim(200, "shared-node", node, "new-pool-match")
	if allowedPool.TaskID != newPoolTask || allowedPool.PolicyVersion != 2 {
		t.Fatalf("current task did not use its granted pool: %+v", allowedPool)
	}
	f.finish(200, "shared-node", node, allowedPool, "succeeded", "ref:new-pool")
}

func TestPostgresSchedulingAndReclamation(t *testing.T) {
	f := postgresFixture(t)
	other := f
	other.base = other.start()
	policy, limits := basicPolicy("qa"), basicPolicy("qa")
	policy.ModelRequestBudget, limits.ModelRequestBudget = 3, 6
	f.project("alpha", policy, limits)
	f.project("beta", policy, limits)
	alpha, beta := f.key("alpha", RoleProject, "qa").Token, f.key("beta", RoleProject, "qa").Token
	node := f.node("node", "managed", "alpha", "beta")
	self := f.node("external", "self_managed", "alpha")
	modeled := taskInput("model-task")
	modeled.ModelID, modeled.ModelRequests = "assist", 2
	modelTask := f.submit(alpha, modeled)
	plain := f.submit(beta, taskInput("plain-task"))
	if reason := f.task(alpha, modelTask).ReasonCode; reason != "model_not_ready" {
		t.Fatalf("expected missing credential reason, got %q", reason)
	}
	f.claim(204, "external", self, "self-before-config")

	var claims [2]wireResponse
	var errs [2]error
	var concurrent sync.WaitGroup
	for i, instance := range []fixture{f, other} {
		concurrent.Add(1)
		go func() {
			defer concurrent.Done()
			claims[i], errs[i] = instance.exchange("POST", "/nodes/node/claim", node, "",
				map[string]string{"request_id": fmt.Sprintf("race-%d", i)})
		}()
	}
	concurrent.Wait()
	var assigned assignment
	for i, response := range claims {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if response.code == 200 && assigned.AttemptID == "" {
			assigned = unpack[map[string]assignment](t, response)["assignment"]
		} else if response.code != 204 {
			t.Fatalf("more than one claimant held the last seat: %d %s", response.code, response.body)
		}
	}
	if assigned.TaskID != plain {
		t.Fatalf("a blocked head of line prevented dispatch of %s: %+v", plain, assigned)
	}
	f.want(200, "POST", "/tasks/"+plain+"/cancel", beta, "alice", nil)
	if task := other.task(beta, plain); task.Status != "cancelling" {
		t.Fatalf("cancel was not persisted across servers: %+v", task)
	}
	f.finish(404, "external", self, assigned, "cancelled", "")
	checkFault(t, f.finish(409, "node", node, assigned, "succeeded", "ref:late"), "stale_lease")

	const providerKey = "synthetic-provider-credential"
	var invocations atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || string(body["model"]) != `"fixture-provider"` ||
			r.Header.Get("Authorization") != "Bearer "+providerKey {
			t.Error("proxy did not set the configured model and credential")
		}
		if invocations.Add(1) == 2 {
			http.Error(w, providerKey, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"fixture"}}]}`)
	}))
	defer provider.Close()
	model := unpack[Model](t, f.want(200, "PUT", "/admin/projects/alpha/models/assist", testAdmin, "", map[string]any{
		"name": "model", "endpoint": provider.URL + "/v1/chat/completions", "model": "fixture-provider",
		"enabled": true, "credential": providerKey,
	}))
	if !model.CredentialConfigured {
		t.Fatal("model credential was not set")
	}
	f.claim(204, "external", self, "self-after-config")
	f.claim(204, "node", node, "reclaim-required")
	beatPath := "/nodes/node/heartbeat"
	beat := unpack[nodeHeartbeat](t, f.want(200, "POST", beatPath, node, "", nil))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested || beat.Assignments[0].AssignmentWork != nil {
		t.Fatalf("missing cancellation directive or task data exposed: %+v", beat)
	}
	f.finish(200, "node", node, assigned, "cancelled", "")
	other.finish(200, "node", node, assigned, "cancelled", "")

	a := f.claim(200, "node", node, "model-claim")
	if a.TaskID != modelTask || a.ModelRequests != 2 {
		t.Fatalf("unexpected modeled assignment: %+v", a)
	}
	replay := other.claim(200, "node", node, "model-claim")
	if replay.AttemptID != a.AttemptID {
		t.Fatalf("claim replay returned a different attempt: %+v", replay)
	}
	modelPath := "/nodes/node/attempts/" + a.AttemptID + "/model"
	call := modelCall{Version: a.LeaseVersion, RequestID: "one", Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}],"model":"ignored"}`)}
	f.want(200, "POST", modelPath, node, "", call)
	other.want(200, "POST", modelPath, node, "", call)
	call.RequestID = "two"
	policy.ModelRequestBudget = 1
	f.want(200, "PUT", "/admin/projects/alpha/policy", testAdmin, "", map[string]any{"expected_version": 1, "policy": policy})
	checkFault(t, f.want(409, "POST", modelPath, node, "", call), "model_budget_exhausted")
	policy.ModelRequestBudget = 3
	f.want(200, "PUT", "/admin/projects/alpha/policy", testAdmin, "", map[string]any{"expected_version": 2, "policy": policy})
	failed := f.want(502, "POST", modelPath, node, "", call)
	checkFault(t, failed, "model_provider_failed")
	if bytes.Contains(failed.body, []byte(providerKey)) {
		t.Fatal("provider error leaked a model credential")
	}
	other.want(502, "POST", modelPath, node, "", call)
	call.RequestID = "three"
	checkFault(t, f.want(409, "POST", modelPath, node, "", call), "model_budget_exhausted")
	if invocations.Load() != 2 {
		t.Fatalf("model request limit or idempotency failed: %d provider calls", invocations.Load())
	}
	f.finish(200, "node", node, a, "waiting_input", "ref:question")
	other.finish(200, "node", node, a, "waiting_input", "ref:question")
	project := unpack[Project](t, other.want(200, "GET", "/admin/projects/alpha", testAdmin, "", nil))
	if project.ModelRequestsUsed != 2 || project.ModelRequestsReserved != 0 {
		t.Fatalf("attempt did not settle exactly once: %+v", project)
	}
	resume := map[string]any{"input": "synthetic-reply", "idempotency_key": "resume-once"}
	f.want(404, "POST", "/tasks/"+modelTask+"/resume", alpha, "other", resume)
	f.want(202, "POST", "/tasks/"+modelTask+"/resume", alpha, "alice", resume)
	if task := other.task(alpha, modelTask); task.ReasonCode != "model_budget_exhausted" {
		t.Fatalf("project budget was not applied after settlement: %+v", task)
	}

	policy.ModelRequestBudget = 6
	f.want(200, "PUT", "/admin/projects/alpha/policy", testAdmin, "", map[string]any{"expected_version": 3, "policy": policy})
	lease := unpack[ResourceLease](t, f.want(201, "POST", "/resources/leases", beta, "alice", map[string]string{
		"workspace_id": "qa", "node_id": "node", "idempotency_key": "domain-resource",
	}))
	if task := f.task(alpha, modelTask); task.ReasonCode != "capacity_exhausted" {
		t.Fatalf("domain lease did not share the physical seat: %+v", task)
	}
	f.claim(204, "node", node, "while-domain-lease")
	release := map[string]any{"lease_version": lease.LeaseVersion, "reclaimed": true}
	f.want(404, "POST", "/resources/leases/"+lease.ID+"/release", alpha, "alice", release)
	f.want(200, "POST", "/resources/leases/"+lease.ID+"/release", beta, "alice", release)
	continued := other.claim(200, "node", node, "resume-claim")
	if continued.TaskID != modelTask || continued.AttemptID == a.AttemptID || continued.LeaseVersion != a.LeaseVersion+1 ||
		continued.PriorResultRef != "ref:question" || string(continued.ResumeInput) != `"synthetic-reply"` {
		t.Fatalf("resume did not create a fenced attempt with the right input: %+v", continued)
	}
	f.want(202, "POST", "/tasks/"+modelTask+"/resume", alpha, "alice", resume)
	checkFault(t, f.finish(409, "node", node, a, "succeeded", "ref:obsolete"), "stale_lease")
	if delay := time.Until(continued.ExpiresAt.Add(25 * time.Millisecond)); delay > 0 {
		time.Sleep(delay)
	}
	if task := f.task(alpha, modelTask); task.Status != "cancelling" || task.ReasonCode != "lease_expired" {
		t.Fatalf("expired attempt was not fenced: %+v", task)
	}
	finishAfterExpiry := f.finish(409, "node", node, continued, "succeeded", "ref:expired")
	checkFault(t, finishAfterExpiry, "stale_lease")
	beat = unpack[nodeHeartbeat](t, other.want(200, "POST", beatPath, node, "", nil))
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested {
		t.Fatalf("reconnection lost the unreclaimed attempt: %+v", beat)
	}
	next := f.submit(beta, taskInput("after-reclaim"))
	f.claim(204, "node", node, "still-occupied")
	f.finish(200, "node", node, continued, "cancelled", "")
	final := f.claim(200, "node", node, "after-reclaim")
	if final.TaskID != next {
		t.Fatalf("reclamation did not return the physical seat: %+v", final)
	}
	f.finish(200, "node", node, final, "succeeded", "ref:done")

	// A newly opened process applies migrations idempotently and sees old results.
	restarted := f
	restarted.base = restarted.start()
	if task := restarted.task(beta, next); task.Status != "succeeded" || task.ResultRef != "ref:done" {
		t.Fatalf("Gateway reopen lost history: %+v", task)
	}
	project = unpack[Project](t, restarted.want(200, "GET", "/admin/projects/alpha", testAdmin, "", nil))
	if project.ModelRequestsUsed != 2 || project.ModelRequestsReserved != 0 {
		t.Fatalf("expired attempt reservation was not settled: %+v", project)
	}
}

func TestPostgresSharedPoolAcrossNodes(t *testing.T) {
	f := postgresFixture(t)
	other := f
	other.base = other.start()
	type participant struct {
		gateway                     fixture
		project, node, capability   string
		projectKey, nodeKey, taskID string
	}
	parties := []participant{
		{gateway: f, project: "alpha", node: "domain", capability: "domain-work"},
		{gateway: other, project: "beta", node: "generic", capability: "generic-work"},
	}
	for i := range parties {
		p := &parties[i]
		policy := basicPolicy("qa")
		policy.Capabilities = []string{p.capability}
		f.project(p.project, policy, policy)
		p.projectKey = f.key(p.project, RoleProject, "qa").Token
		p.nodeKey = f.node(p.node, "managed", p.project)
		f.want(200, "POST", "/nodes/"+p.node+"/register", p.nodeKey, "", map[string][]string{
			"capabilities": {p.capability},
		})
		task := taskInput("shared-pool-task")
		task.Capability = p.capability
		p.taskID = f.submit(p.projectKey, task)
	}
	alpha, beta := parties[0], parties[1]
	poolPath := "/admin/resource-pools/shared"
	projectAdmin := f.key("alpha", RoleProjectAdmin).Token
	checkFault(t, f.want(403, "PUT", poolPath, projectAdmin, "", map[string]int{"capacity": 1}), "forbidden")

	reserve := func(p participant, key string, status int) wireResponse {
		t.Helper()
		return p.gateway.want(status, "POST", "/resources/leases", p.projectKey, "alice", map[string]string{
			"workspace_id": "qa", "node_id": p.node, "idempotency_key": key,
		})
	}
	checkBlocked := func(p participant) {
		t.Helper()
		if task := p.gateway.task(p.projectKey, p.taskID); task.Status != "queued" || task.ReasonCode != "capacity_exhausted" {
			t.Fatalf("pool did not block the other Project task: %+v", task)
		}
		agents := unpack[map[string][]Agent](t,
			p.gateway.want(200, "GET", "/agents?workspace_id=qa", p.projectKey, "alice", nil))["agents"]
		if len(agents) != 1 || agents[0].ID != p.node || agents[0].Status != "busy" || agents[0].AvailableSlots != 0 {
			t.Fatalf("pool availability or Project agent visibility is incorrect: %+v", agents)
		}
	}
	updateNode := func(p participant, pool string, enabled bool) {
		t.Helper()
		f.want(200, "PUT", "/admin/nodes/"+p.node, testAdmin, "", map[string]any{
			"name": p.node, "kind": "worker", "mode": "managed", "pool_id": pool,
			"capacity": 1, "project_ids": []string{p.project}, "enabled": enabled,
		})
	}

	lease := unpack[ResourceLease](t, reserve(alpha, "before-cap", 201))
	unlimited := unpack[resourcePool](t, f.want(200, "GET", poolPath, testAdmin, "", nil))
	if unlimited.Capacity != nil || unlimited.AvailableSlots != nil || unlimited.OccupiedSlots != 1 ||
		beta.gateway.task(beta.projectKey, beta.taskID).ReasonCode != "" {
		t.Fatalf("unconfigured pool changed existing scheduling: %+v", unlimited)
	}
	capped := unpack[resourcePool](t, f.want(200, "PUT", poolPath, testAdmin, "", map[string]int{"capacity": 1}))
	if capped.Capacity == nil || *capped.Capacity != 1 || capped.AvailableSlots == nil ||
		*capped.AvailableSlots != 0 || capped.OccupiedSlots != 1 {
		t.Fatalf("pool did not count the existing external lease: %+v", capped)
	}
	checkBlocked(beta)
	updateNode(alpha, "shared", false)
	resourcePath := "/resources/leases/" + lease.ID
	if got := unpack[ResourceLease](t, f.want(200, "GET", resourcePath, alpha.projectKey, "alice", nil)); got.Status != "cancelling" {
		t.Fatalf("expected external lease to await reclamation: %+v", got)
	}
	beta.gateway.claim(204, beta.node, beta.nodeKey, "unreclaimed-external")
	f.want(200, "POST", resourcePath+"/release", alpha.projectKey, "alice",
		map[string]any{"lease_version": lease.LeaseVersion, "reclaimed": true})
	updateNode(alpha, "shared", true)

	var claims [2]wireResponse
	var errs [2]error
	var concurrent sync.WaitGroup
	for i, p := range parties {
		concurrent.Add(1)
		go func() {
			defer concurrent.Done()
			claims[i], errs[i] = p.gateway.exchange("POST", "/nodes/"+p.node+"/claim", p.nodeKey, "",
				map[string]string{"request_id": "race-for-shared-pool"})
		}()
	}
	concurrent.Wait()
	winner := -1
	var assigned assignment
	for i, response := range claims {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if response.code == 200 && winner == -1 {
			winner = i
			assigned = unpack[map[string]assignment](t, response)["assignment"]
		} else if response.code != 204 {
			t.Fatalf("claim violated the shared last seat: %d %s", response.code, response.body)
		}
	}
	if winner == -1 || assigned.TaskID != parties[winner].taskID || assigned.Capability != parties[winner].capability {
		t.Fatalf("expected exactly one correctly scoped assignment: %+v", assigned)
	}
	win, waiting := parties[winner], parties[1-winner]
	checkBlocked(waiting)
	checkFault(t, reserve(waiting, "pool-held-by-task", 409), "capacity_exhausted")
	win.gateway.want(200, "POST", "/tasks/"+win.taskID+"/cancel", win.projectKey, "alice", nil)
	updateNode(win, "other-pool", true)
	checkBlocked(waiting)
	waiting.gateway.claim(204, waiting.node, waiting.nodeKey, "unreclaimed-task")
	win.gateway.finish(200, win.node, win.nodeKey, assigned, "cancelled", "")
	if next := waiting.gateway.claim(200, waiting.node, waiting.nodeKey, "reclaimed-task"); next.TaskID != waiting.taskID {
		t.Fatalf("reclamation did not return the original pool seat: %+v", next)
	}
	cleared := unpack[resourcePool](t, f.want(200, "PUT", poolPath, testAdmin, "", map[string]any{"capacity": nil}))
	if cleared.Capacity != nil || cleared.AvailableSlots != nil || cleared.OccupiedSlots != 1 {
		t.Fatalf("clearing the cap changed the live reservation: %+v", cleared)
	}
}

func TestPostgresClaimByTask(t *testing.T) {
	f := postgresFixture(t)
	other := f
	other.base = other.start()
	alpha := basicPolicy("qa", "ops")
	alpha.Capabilities = append(alpha.Capabilities, "other-capability")
	beta := basicPolicy("qa")
	f.project("alpha", alpha, alpha)
	f.project("beta", beta, beta)
	alphaKey := f.key("alpha", RoleProject, "qa", "ops").Token
	betaKey := f.key("beta", RoleProject, "qa").Token
	alphaNode := f.node("alpha-node", "managed", "alpha")
	f.node("beta-node", "managed", "beta")

	opsTask := taskInput("older-in-ops")
	opsTask.WorkspaceID = "ops"
	olderInOps := f.submit(alphaKey, opsTask)
	olderInQA := f.submit(alphaKey, taskInput("older-in-qa"))
	target := f.submit(alphaKey, taskInput("host-selected"))
	foreign := f.submit(betaKey, taskInput("other-project"))
	ineligibleTask := taskInput("ineligible")
	ineligibleTask.Capability = "other-capability"
	ineligible := f.submit(alphaKey, ineligibleTask)

	const claimPath = "/nodes/alpha-node/claim"
	targeted := func(instance fixture, code int, requestID, taskID string) wireResponse {
		t.Helper()
		return instance.want(code, "POST", claimPath, alphaNode, "", map[string]string{
			"request_id": requestID, "task_id": taskID,
		})
	}
	f.want(404, "POST", "/nodes/beta-node/claim", alphaNode, "", map[string]string{
		"request_id": "wrong-node", "task_id": foreign,
	})
	targeted(f, 204, "foreign-project", foreign)
	targeted(f, 204, "wrong-capability", ineligible)
	first := unpack[map[string]assignment](t, targeted(f, 200, "host-author-start", target))["assignment"]
	if first.TaskID != target || first.ProjectID != "alpha" || first.WorkspaceID != "qa" {
		t.Fatalf("unexpected host-selected assignment: %+v", first)
	}
	replay := unpack[map[string]assignment](t, targeted(other, 200, "host-author-start", target))["assignment"]
	if replay.AttemptID != first.AttemptID || replay.LeaseVersion != first.LeaseVersion {
		t.Fatalf("replay allocated a second attempt: %+v", replay)
	}
	checkFault(t, targeted(other, 409, "host-author-start", olderInQA), "idempotency_conflict")
	checkFault(t, other.want(409, "POST", claimPath, alphaNode, "", map[string]string{
		"request_id": "host-author-start",
	}), "idempotency_conflict")

	targeted(f, 204, "poll-in-qa", olderInQA)
	checkFault(t, targeted(other, 409, "poll-in-qa", olderInOps), "idempotency_conflict")
	f.claim(204, "alpha-node", alphaNode, "legacy-poll")
	checkFault(t, targeted(other, 409, "legacy-poll", olderInOps), "idempotency_conflict")
	f.finish(200, "alpha-node", alphaNode, first, "succeeded", "ref:first")

	oldest := other.claim(200, "alpha-node", alphaNode, "legacy-poll")
	if oldest.TaskID != olderInOps || oldest.WorkspaceID != "ops" {
		t.Fatalf("unfiltered claim changed the original queue order: %+v", oldest)
	}
	checkFault(t, targeted(f, 409, "legacy-poll", olderInOps), "idempotency_conflict")
	f.finish(200, "alpha-node", alphaNode, oldest, "succeeded", "ref:oldest")

	next := unpack[map[string]assignment](t, targeted(other, 200, "poll-in-qa", olderInQA))["assignment"]
	if next.TaskID != olderInQA {
		t.Fatalf("polling with the original selector did not acquire its task: %+v", next)
	}
	checkFault(t, targeted(f, 409, "host-author-start", target), "stale_lease")
	f.finish(200, "alpha-node", alphaNode, next, "succeeded", "ref:next")
}
