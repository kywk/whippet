//go:build integration

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

func TestGatewayToolGrantRecovery(t *testing.T) {
	p, ctx, item, session, stage := m10PlanFixture(t)
	submission, err := p.CreateAuthor(ctx, item.ID, session.ID, "Plan the fixture", session.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	run, attempt := submission.Run.ID, NewID()
	const project, manager, node = "fixture-project", "fixture-manager", "fixture-node"
	const taskID, remoteAttempt = "fixture-task", "fixture-attempt"
	if err := p.RegisterManager(ctx, manager, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='running',manager_id=$2,attempt_id=$3,slot_released=false WHERE id=$1`, run, manager, attempt); err != nil {
		t.Fatal(err)
	}
	registry, err := loadToolRegistry()
	if err != nil {
		t.Fatal(err)
	}
	fixture := newGatewayGrantFixture(t, node, 2, agentgateway.ToolGrant{
		ProjectID: project, WorkspaceID: fixtureCorgiWorkspace, UserID: developmentAdmin,
		TaskID: taskID, AttemptID: remoteAttempt, ExpiresAt: time.Now().Add(time.Minute).UTC(),
	})
	if err := p.ConfigureAgentGateway(AgentGatewayConfig{URL: fixture.URL,
		NodeID: node, NodeToken: "fixture-node-key", ManagerID: manager, ModelIDs: []string{"fixture-model"}}); err != nil {
		t.Fatal(err)
	}
	gatewayFixtureVault(t, p)
	route := gatewayFixtureRoute(project, "fixture-consumer", fixtureAuthorAgent, "", "")
	routing := GatewayWorkspaceRouting{CorgiWorkspaceID: fixtureCorgiWorkspace, CorgiProjectID: project, AuthorTarget: route.AuthorTarget}
	if _, err = p.SaveGatewayWorkspaceConfig(ctx, item.WorkspaceID, GatewayWorkspaceConfigUpdate{Routing: &routing, ProjectKey: route.ProjectKey}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO gateway_author_dispatches
		(run_id,workspace_id,project_id,actor_id,submission,task_id,gateway_attempt_id,lease_version,node_id,corgi_workspace_id,corgi_project_id,target_id)
		VALUES ($1,$2,$3,$4,'{}',$5,$6,2,$7,$8,$3,$9)`, run, item.WorkspaceID, project, developmentAdmin, taskID, remoteAttempt, node,
		fixtureCorgiWorkspace, fixtureAuthorAgent); err != nil {
		t.Fatal(err)
	}
	call := func(request HarnessToolRequest) (any, error) {
		return p.HarnessPlatform(ctx, manager, run, attempt, request, registry, func() bool { return true })
	}
	if _, err := call(HarnessToolRequest{CallID: NewID(), Name: "catalog_search", Arguments: json.RawMessage(`{"query":"","limit":10}`)}); err != nil {
		t.Fatalf("normal Catalog tool: %v", err)
	}
	request := HarnessToolRequest{CallID: NewID(), Name: "propose_plan", Arguments: json.RawMessage(jsonText(map[string][]PlanStageInput{"stages": {stage}}))}
	assertState := func(receipts, candidates int) {
		t.Helper()
		var grants, results, gotCandidates int
		if err := p.DB.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM gateway_tool_calls WHERE run_id=$1 AND call_id=$2),
			(SELECT count(*) FROM platform_tool_calls WHERE run_id=$1 AND call_id=$2),
			(SELECT count(*) FROM plan_candidates WHERE run_id=$1)`, run, request.CallID).Scan(&grants, &results, &gotCandidates); err != nil {
			t.Fatal(err)
		}
		if grants != receipts || results != receipts || gotCandidates != candidates {
			t.Fatalf("grants=%d results=%d candidates=%d, want %d, %d and %d", grants, results, gotCandidates, receipts, receipts, candidates)
		}
	}
	fixture.setFault("drop_reply")
	if _, err := call(request); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("lost consume reply: %v", err)
	}
	assertState(0, 0)
	fixture.setFault("")
	if _, err := p.HarnessPlatform(ctx, manager, run, NewID(), request, registry, func() bool { return true }); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("different local attempt: %v", err)
	}
	changed := request
	changedStage := stage
	changedStage.Title = "A different proposal"
	changed.Arguments = json.RawMessage(jsonText(map[string][]PlanStageInput{"stages": {changedStage}}))
	if _, err := call(changed); !errors.Is(err, ErrHistoryUnavailable) {
		t.Fatalf("different digest without a local receipt: %v", err)
	}
	for _, fault := range []string{"wrong_scope", "wrong_attempt", "stale_lease", "idempotency_conflict", "unknown_conflict", "wrong_status", "changed_grant", "revoked_at_confirmation"} {
		fixture.setFault(fault)
		if _, err := call(request); !errors.Is(err, ErrHistoryUnavailable) {
			t.Fatalf("%s without a local receipt: %v", fault, err)
		}
		assertState(0, 0)
	}
	fixture.setFault("")
	confirmedCandidate := func() string {
		t.Helper()
		result, err := call(request)
		if err != nil {
			t.Fatalf("retry after remote consume: %v", err)
		}
		var candidate struct{ CandidateRef string }
		if err := json.Unmarshal(result.(json.RawMessage), &candidate); err != nil || !ValidID(candidate.CandidateRef) {
			t.Fatalf("proposal receipt: %v", err)
		}
		return candidate.CandidateRef
	}
	if first, replay := confirmedCandidate(), confirmedCandidate(); replay != first {
		t.Fatalf("replay changed the candidate from %s to %s", first, replay)
	}
	assertState(1, 1)

	request.CallID = NewID()
	checks := 0
	_, err = p.HarnessPlatform(ctx, manager, run, attempt, request, registry, func() bool {
		checks++
		return checks == 1 // Lose the Manager epoch just before the domain commit.
	})
	if !errors.Is(err, ErrHistoryUnavailable) || checks != 2 {
		t.Fatalf("expected local rollback after remote consume, checks=%d: %v", checks, err)
	}
	assertState(0, 1)
	if first, replay := confirmedCandidate(), confirmedCandidate(); replay != first {
		t.Fatalf("replay after rollback changed the candidate from %s to %s", first, replay)
	}
	assertState(1, 2)
}

type gatewayGrantFixture struct {
	*httptest.Server
	mu    sync.Mutex
	fault string
}

func (f *gatewayGrantFixture) setFault(fault string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fault = fault
}

func newGatewayGrantFixture(t *testing.T, node string, version int64, scope agentgateway.ToolGrant) *gatewayGrantFixture {
	t.Helper()
	type issuedGrant struct {
		grant               agentgateway.ToolGrant
		digest              string
		used                bool
		consumeConflictSent bool
	}
	grants := map[string]*issuedGrant{}
	f := &gatewayGrantFixture{}
	mux := http.NewServeMux()
	reject := func(out http.ResponseWriter, status int, code string) {
		writeJSON(out, status, map[string]any{"error": map[string]string{"code": code}})
	}
	mux.HandleFunc("POST /v1/nodes/{node}/attempts/{attempt}/tool-grants", func(out http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var input struct {
			Version   int64             `json:"lease_version"`
			CallID    string            `json:"call_id"`
			Tool      string            `json:"tool_id"`
			Arguments map[string]string `json:"arguments"`
		}
		if r.PathValue("node") != node || r.PathValue("attempt") != scope.AttemptID || r.Header.Get("Authorization") != "Bearer fixture-node-key" ||
			json.NewDecoder(r.Body).Decode(&input) != nil || input.Version != version || !ValidID(input.CallID) ||
			len(input.Arguments) != 1 || !inspectionDigest.MatchString(input.Arguments["whippet_arguments_sha256"]) {
			t.Error("unexpected grant request scope")
			reject(out, http.StatusNotFound, "not_found")
			return
		}
		id := "grant-" + input.CallID
		digest := input.Arguments["whippet_arguments_sha256"]
		if issued := grants[id]; issued != nil {
			if issued.grant.ToolID != input.Tool || issued.digest != digest {
				reject(out, http.StatusConflict, "idempotency_conflict")
				return
			}
			grant := issued.grant
			confirmation := issued.consumeConflictSent
			issued.consumeConflictSent = false
			switch {
			case f.fault == "wrong_scope":
				grant.WorkspaceID = NewID()
			case f.fault == "wrong_attempt":
				grant.AttemptID = "other-attempt"
			case f.fault == "changed_grant" && confirmation:
				grant.ID = "other-grant"
			case f.fault == "revoked_at_confirmation" && confirmation:
				reject(out, http.StatusForbidden, "policy_denied")
				return
			}
			writeJSON(out, http.StatusOK, grant)
			return
		}
		grant := scope
		grant.ID, grant.ToolID = id, input.Tool
		grants[id] = &issuedGrant{grant: grant, digest: digest}
		writeJSON(out, http.StatusOK, grant)
	})
	mux.HandleFunc("POST /v1/tool-grants/{id}/consume", func(out http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var input struct {
			Arguments map[string]string `json:"arguments"`
		}
		issued := grants[r.PathValue("id")]
		if issued == nil || r.Header.Get("Authorization") != "Bearer fixture-consumer" || r.Header.Get("X-Gateway-User-ID") != scope.UserID ||
			json.NewDecoder(r.Body).Decode(&input) != nil {
			t.Error("unexpected consume request scope")
			reject(out, http.StatusNotFound, "not_found")
			return
		}
		// Corgi checks used_at before checking the supplied digest.
		if issued.used {
			switch f.fault {
			case "stale_lease", "idempotency_conflict", "unknown_conflict":
				reject(out, http.StatusConflict, f.fault)
				return
			case "wrong_status":
				reject(out, http.StatusBadRequest, "invalid_state")
				return
			}
			issued.consumeConflictSent = true
			reject(out, http.StatusConflict, "invalid_state")
			return
		}
		if len(input.Arguments) != 1 || input.Arguments["whippet_arguments_sha256"] != issued.digest {
			reject(out, http.StatusConflict, "idempotency_conflict")
			return
		}
		issued.used = true
		if f.fault == "drop_reply" {
			conn, _, err := out.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		writeJSON(out, http.StatusOK, issued.grant)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}
