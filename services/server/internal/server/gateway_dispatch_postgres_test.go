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
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

func TestGatewayAuthorRecoversLostReceipts(t *testing.T) {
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
		ID: taskID, ProjectID: project, UserID: developmentAdmin, Capability: gatewayAuthorCapability,
		Status: "queued", Attempt: &agentgateway.Attempt{ID: remoteAttempt, NodeID: manager, Version: 1, ExpiresAt: time.Now().Add(time.Minute)},
	}
	var original []byte
	submits, finishes := 0, 0
	var expectedRun string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/tasks":
			submits++
			raw, err := io.ReadAll(r.Body)
			var input agentgateway.Submission
			if err != nil || json.Unmarshal(raw, &input) != nil || input.IdempotencyKey != expectedRun ||
				input.WorkspaceID != view.WorkspaceID || r.Header.Get("X-Gateway-User-ID") != developmentAdmin {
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
	if err := p.ConfigureAgentGateway(AgentGatewayConfig{
		URL: gateway.URL, ProjectID: project, ProjectKey: "consumer-fixture", NodeID: manager,
		NodeToken: "node-fixture", ManagerID: manager, ModelIDs: []string{"test-model"},
	}); err != nil {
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
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "gateway", "test-model"); err != nil {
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
	assignment := agentgateway.Assignment{
		Lease: agentgateway.Lease{AttemptID: remoteAttempt, Version: 1}, TaskID: taskID, ProjectID: project,
		WorkspaceID: workspace.ID, UserID: developmentAdmin, Capability: gatewayAuthorCapability,
		Input: []byte(jsonText(gatewayAuthorInput{RunID: expectedRun})),
	}
	wrong := assignment
	wrong.UserID = developmentQA
	if err := restarted.bind(ctx, wrong); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong user assignment accepted: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := restarted.bind(ctx, assignment); err != nil {
			t.Fatal(err)
		}
	}
	bound, err := p.Assignments(ctx, manager)
	if err != nil || len(bound) != 1 || !bound[0].Gateway {
		t.Fatalf("expected one local dispatch, got %v: %v", len(bound), err)
	}
	a := bound[0]
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "draining", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "legacy", ""); !errors.Is(err, ErrConflict) {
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
	if route, err := p.changeGatewayRoute(ctx, actor, workspace.ID, "legacy", ""); err != nil || route.PendingTasks != 0 {
		t.Fatalf("reconciled workspace could not roll back: %+v, %v", route, err)
	}
}
