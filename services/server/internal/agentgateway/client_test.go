package agentgateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestClientSingleTrack(t *testing.T) {
	routes := map[string]struct {
		request  string
		status   int
		response string
	}{
		"GET /corgi/v1/targets": {
			status: http.StatusOK,
			response: `{"publication_revision":4,"targets":[
				{"type":"agent","id":"author"},{"type":"group","id":"chain","strategy":"ordered"}]}`,
		},
		"POST /corgi/v1/tasks": {
			request: `{"target":{"type":"group","id":"chain"},"input":{"run_id":"run-1"},"idempotency_key":"run-1"}`,
			status:  http.StatusAccepted, response: `{"task_id":"task-1"}`,
		},
		"GET /corgi/v1/tasks/task-1": {
			status: http.StatusOK,
			response: `{"task":{"task_id":"task-1","status":"running","agent_id":"backup"},
				"dispatch":{"target":{"type":"group","id":"chain"},"publication_revision":4,
				"candidate_agent_ids":["author","backup"],
				"skipped":[{"agent_id":"author","reason_code":"no_eligible_node"}],
				"attempts":[{"attempt_id":"attempt-1","agent_id":"backup","provider_id":"provider",
				"model_id":"model","model_version":3,"company_revision":2,"assignment_revision":6,
				"policy_version":8,"outcome":"running","pending_reconciliation":true}],
				"pending_reconciliation":true}}`,
		},
		"GET /corgi/v1/tasks/task-2": {
			status: http.StatusOK, response: `{"task":{"task_id":"task-2","status":"queued"}}`,
		},
		"POST /corgi/v1/tasks/task-1/cancel": {
			request: `{}`, status: http.StatusOK,
			response: `{"task_id":"task-1","status":"cancelling"}`,
		},
		"GET /corgi/v1/tasks/task-2/result": {
			status:   http.StatusOK,
			response: `{"result_ref":"gateway-result:task-2","output":"result","output_sha256":"fixture-digest"}`,
		},
		"POST /corgi/v1/resources/leases": {
			request: `{"node_id":"node-1","idempotency_key":"session-1"}`, status: http.StatusCreated,
			response: `{"lease_id":"lease-1","workspace_id":"ws","project_id":"project","lease_version":2}`,
		},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routeKey := r.Method + " " + r.URL.RequestURI()
		route, ok := routes[routeKey]
		if !ok {
			t.Errorf("unexpected gateway route %s", routeKey)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer project-key" || r.Header.Get("X-Gateway-User-ID") != "user-1" {
			t.Errorf("%s: missing consumer identity", routeKey)
		}
		checkRequestBody(t, r, route.request)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(route.status)
		io.WriteString(w, route.response)
	}))
	defer server.Close()

	client, err := New(server.URL+"/corgi", "project-key")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	targets, err := client.Targets(ctx, "user-1")
	if err != nil || targets.PublicationRevision != 4 || !reflect.DeepEqual(targets.Targets, []PublishedTarget{
		{Target: Target{Type: "agent", ID: "author"}},
		{Target: Target{Type: "group", ID: "chain"}, Strategy: "ordered"},
	}) {
		t.Fatalf("Targets = %+v, %v", targets, err)
	}
	taskID, err := client.Submit(ctx, "user-1", Submission{
		Target: Target{Type: "group", ID: "chain"}, Input: json.RawMessage(`{"run_id":"run-1"}`), IdempotencyKey: "run-1",
	})
	if err != nil || taskID != "task-1" {
		t.Fatalf("Submit = %q, %v", taskID, err)
	}
	lookup, err := client.Lookup(ctx, "user-1", taskID)
	if err != nil || lookup.Task.ID != taskID || lookup.Task.AgentID != "backup" {
		t.Fatalf("Lookup = %+v, %v", lookup, err)
	}
	wantTrace := &DispatchTrace{
		Target: Target{Type: "group", ID: "chain"}, PublicationRevision: 4,
		CandidateAgentIDs: []string{"author", "backup"},
		Skipped:           []DispatchSkip{{AgentID: "author", ReasonCode: "no_eligible_node"}},
		Attempts: []DispatchAttempt{{
			AttemptID: "attempt-1", AgentID: "backup", ProviderID: "provider", ModelID: "model",
			ModelVersion: 3, CompanyRevision: 2, AssignmentRevision: 6, PolicyVersion: 8,
			Outcome: "running", PendingReconciliation: true,
		}},
		PendingReconciliation: true,
	}
	if !reflect.DeepEqual(lookup.Dispatch, wantTrace) {
		t.Fatalf("dispatch = %+v, want %+v", lookup.Dispatch, wantTrace)
	}
	lookup, err = client.Lookup(ctx, "user-1", "task-2")
	if err != nil || lookup.Task.ID != "task-2" || lookup.Dispatch != nil {
		t.Fatalf("Lookup without dispatch = %+v, %v", lookup, err)
	}
	cancelled, err := client.Cancel(ctx, "user-1", taskID)
	if err != nil || cancelled.ID != taskID || cancelled.Status != "cancelling" {
		t.Fatalf("Cancel = %+v, %v", cancelled, err)
	}
	result, err := client.Result(ctx, "user-1", "task-2")
	if err != nil || result != (TaskResult{ResultRef: "gateway-result:task-2", Output: "result", OutputSHA256: "fixture-digest"}) {
		t.Fatalf("Result = %+v, %v", result, err)
	}
	lease, err := client.AcquireResource(ctx, "user-1", "node-1", "session-1")
	if err != nil || lease.ID != "lease-1" || lease.WorkspaceID != "ws" || lease.ProjectID != "project" || lease.Version != 2 {
		t.Fatalf("AcquireResource = %+v, %v", lease, err)
	}
}

func checkRequestBody(t *testing.T, r *http.Request, want string) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("%s: read request: %v", r.URL.Path, err)
		return
	}
	if want == "" {
		if len(body) != 0 {
			t.Errorf("%s: unexpected request body %s", r.URL.Path, body)
		}
		return
	}
	var actual, expected any
	if r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(body, &actual) != nil ||
		json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(actual, expected) {
		t.Errorf("%s: request body %s, want %s", r.URL.Path, body, want)
	}
}

func TestClientGovernanceErrors(t *testing.T) {
	tests := []struct {
		name, code, header      string
		status                  int
		retry                   time.Duration
		credentialSuspended     bool
		projectSuspended        bool
		rateLimited, authFailed bool
	}{
		{name: "credential suspended", status: 401, code: "credential_suspended", credentialSuspended: true, authFailed: true},
		{name: "invalid credential", status: 401, code: "unauthenticated", authFailed: true},
		{name: "project suspended", status: 403, code: "project_suspended", projectSuspended: true},
		{name: "policy denied", status: 403, code: "policy_denied"},
		{name: "rate limited", status: 429, code: "rate_limited", header: "12", retry: 12 * time.Second, rateLimited: true},
		{name: "unexpected code", status: 429, code: "unknown", rateLimited: true},
		{name: "negative delay", status: 429, code: "rate_limited", header: "-1", rateLimited: true},
		{name: "fractional delay", status: 429, code: "rate_limited", header: "1.5", rateLimited: true},
		{name: "duration overflow", status: 429, code: "rate_limited", header: "9223372037", rateLimited: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if test.header != "" {
					w.Header().Set("Retry-After", test.header)
				}
				w.WriteHeader(test.status)
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": test.code}})
			}))
			defer server.Close()
			client, err := New(server.URL, "project-key")
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Targets(context.Background(), "user-1")
			var fault *APIError
			if !errors.As(err, &fault) || fault.Status != test.status || fault.Code != test.code ||
				fault.RetryAfter != test.retry || fault.IsCredentialSuspended() != test.credentialSuspended ||
				fault.IsProjectSuspended() != test.projectSuspended || fault.IsRateLimited() != test.rateLimited ||
				fault.IsAuthFailure() != test.authFailed {
				t.Fatalf("unexpected API error: %#v, %v", fault, err)
			}
		})
	}
}
