//go:build integration

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

const fixtureBrowserAgent = "fixture-browser"

func TestGatewayMismatchedCapabilityDrains(t *testing.T) {
	for _, node := range []string{"managed", "other-node", ""} {
		t.Run("node="+node, func(t *testing.T) {
			p, ctx := workspaceTestDB(t)
			if err := p.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			w, err := p.CreateWorkspace(ctx, "Mismatched browser Agent")
			if err != nil {
				t.Fatal(err)
			}
			external := node == "other-node"
			if external {
				w, err = p.SetAuthorEngine(ctx, w.ID, w.Revision, "external")
				if err != nil {
					t.Fatal(err)
				}
			}
			actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
			userCtx := context.WithValue(ctx, actorContextKey{}, actor)
			const project, taskID, attemptID = "fixture-project", "fixture-task", "fixture-lease"
			task := agentgateway.Task{ID: taskID, ProjectID: project, WorkspaceID: w.ID, UserID: developmentAdmin,
				AgentID: fixtureBrowserAgent, Capability: gatewayAuthorCapability, Status: "queued"}
			if node != "" {
				task.Attempt = &agentgateway.Attempt{ID: attemptID, NodeID: node, Version: 2}
				task.Status = "running"
			}
			var mu sync.Mutex
			var submission agentgateway.Submission
			cancels, finishes := 0, 0
			rosterCapability := gatewayAuthorCapability
			gateway := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if strings.HasPrefix(r.URL.Path, "/v1/tasks") &&
					(r.Header.Get("X-Gateway-User-ID") != developmentAdmin || r.Header.Get("Authorization") != "Bearer consumer") {
					t.Error("task operation lost its original principal")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/agents":
					writeJSON(out, 200, map[string]any{"agents": []agentgateway.Agent{
						{ID: fixtureBrowserAgent, Name: "Managed author", Capability: rosterCapability},
					}})
				case "POST /v1/tasks":
					if err := json.NewDecoder(r.Body).Decode(&submission); err != nil {
						t.Error(err)
					}
					writeJSON(out, 202, map[string]string{"task_id": taskID})
				case "GET /v1/tasks/" + taskID:
					writeJSON(out, 200, task)
				case "POST /v1/tasks/" + taskID + "/cancel":
					cancels++
					task.Status = "cancelled"
					if task.Attempt != nil {
						task.Status = "cancelling"
					}
					writeJSON(out, 200, task)
				case "POST /v1/nodes/managed/attempts/" + attemptID + "/finish":
					finishes++
					var finish struct {
						Status    string `json:"status"`
						Reclaimed bool   `json:"reclaimed"`
						Version   int64  `json:"lease_version"`
						Result    string `json:"result_ref"`
					}
					if node != "managed" || cancels != 1 || task.Status != "cancelling" ||
						json.NewDecoder(r.Body).Decode(&finish) != nil || finish.Status != "cancelled" ||
						!finish.Reclaimed || finish.Version != 2 || finish.Result != "" {
						t.Error("invalid node reclamation acknowledgement")
					}
					task.Status = "cancelled"
					out.WriteHeader(http.StatusBadGateway) // Lose the reply after Corgi reclaims.
				default:
					t.Errorf("unexpected Gateway operation %s %s", r.Method, r.URL)
					out.WriteHeader(404)
				}
			}))
			t.Cleanup(gateway.Close)
			if err := p.ConfigureAgentGateway(AgentGatewayConfig{URL: gateway.URL, ProjectID: project, ProjectKey: "consumer",
				NodeID: "managed", NodeToken: "node", ManagerID: "managed", ModelIDs: []string{"model"},
				ExternalNodeID: "external", ExternalNodeToken: "external-node"}); err != nil {
				t.Fatal(err)
			}
			externalAgent, browserAgent := "", fixtureBrowserAgent
			if external {
				externalAgent, browserAgent = fixtureBrowserAgent, ""
			}
			if route, err := p.changeGatewayRoute(ctx, actor, w.ID, "gateway", "", externalAgent, browserAgent); !errors.Is(err, ErrInvalid) || route.Mode != "legacy" {
				t.Fatalf("route accepted a known mismatch: %+v (%v)", route, err)
			}
			mu.Lock()
			rosterCapability = ""
			mu.Unlock()
			if _, err := p.changeGatewayRoute(ctx, actor, w.ID, "gateway", "", externalAgent, browserAgent); err != nil {
				t.Fatal("the ID/name-only roster must remain supported", err)
			}
			var run Run
			if external {
				author, err := p.CreateWorkspaceAuthor(userCtx, w.ID, "請確認合成測試的範圍。", w.Revision, 0)
				if err != nil {
					t.Fatal(err)
				}
				run = author.Run
			} else {
				run = queueCutoverValidation(t, p, userCtx, w.ID)
			}
			control := gatewayController{store: p, external: external}
			if err := control.reconcile(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			if err := p.RegisterManager(ctx, "managed", 1); err != nil {
				t.Fatal(err)
			}
			p.nodeConnections.Store("managed", siteAIConnectionView{ManagerID: "managed", GatewayAuthor: true, LastHeartbeat: time.Now()})
			if node == "managed" {
				a := agentgateway.Assignment{Lease: agentgateway.Lease{AttemptID: attemptID, Version: 2},
					TaskID: taskID, ProjectID: project, WorkspaceID: w.ID, UserID: developmentAdmin,
					AgentID: fixtureBrowserAgent, Capability: gatewayAuthorCapability}
				mu.Lock()
				a.Input = submission.Input
				task.UserID = developmentQA
				mu.Unlock()
				if err := control.bind(ctx, a); !errors.Is(err, ErrNotFound) {
					t.Fatal("incompatible assignment must not bind", err)
				}
				if err := control.reconcile(ctx, run.ID); !errors.Is(err, ErrNotFound) {
					t.Fatal("foreign principal must not be reconciled", err)
				}
				mu.Lock()
				task.UserID = developmentAdmin
				if cancels != 0 || finishes != 0 {
					t.Error("foreign principal triggered cleanup")
				}
				mu.Unlock()
			}
			if got, err := p.Claim(ctx, "managed", 1); err != nil || got != nil {
				t.Fatalf("mismatched validation reached a Worker: %+v (%v)", got, err)
			}
			if assigned, err := p.Assignments(ctx, "managed"); err != nil || len(assigned) != 0 {
				t.Fatalf("mismatched Task reached Gateway Worker assignments: %+v (%v)", assigned, err)
			}
			if node == "" {
				// Exercise the original regression: cancellation is the first Task response.
				if _, err := p.Cancel(userCtx, run.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := control.reconcile(ctx, run.ID); node == "managed" && err == nil || node != "managed" && err != nil {
				t.Fatal("unexpected first reconciliation result", err)
			}
			mu.Lock()
			wantFinishes := 0
			if node == "managed" {
				wantFinishes = 1
			}
			if cancels != 1 || finishes != wantFinishes {
				t.Errorf("cleanup actions (cancel=%d, finish=%d), want (1, %d)", cancels, finishes, wantFinishes)
			}
			mu.Unlock()
			route, err := p.changeGatewayRoute(ctx, actor, w.ID, "draining", "", "", "")
			if err != nil || (route.PendingTasks == 0) != (node == "") {
				t.Fatalf("unexpected drain state: %+v (%v)", route, err)
			}
			if node != "" {
				if _, err := p.changeGatewayRoute(ctx, actor, w.ID, "legacy", "", "", ""); !errors.Is(err, ErrConflict) {
					t.Fatal("rollback before confirmed reclamation", err)
				}
				mu.Lock()
				task.Status = "cancelled"
				original := task.Attempt
				stale := *original
				stale.Version--
				task.Attempt = &stale
				mu.Unlock()
				restarted := gatewayController{store: p, external: external}
				if err := restarted.reconcile(ctx, run.ID); !errors.Is(err, ErrNotFound) {
					t.Fatal("accepted cancellation for the wrong attempt version", err)
				}
				mu.Lock()
				task.Attempt = original
				mu.Unlock()
				if err := restarted.reconcile(ctx, run.ID); err != nil {
					t.Fatal("could not confirm reclamation", err)
				}
			}
			if route, err = p.changeGatewayRoute(ctx, actor, w.ID, "legacy", "", "", ""); err != nil || route.PendingTasks != 0 {
				t.Fatalf("reclaimed task still blocked rollback: %+v (%v)", route, err)
			}
			var status, reason string
			var released, unclaimed bool
			if err := p.DB.QueryRowContext(ctx, `SELECT status,error,slot_released,attempt_id IS NULL FROM runs WHERE id=$1`, run.ID).
				Scan(&status, &reason, &released, &unclaimed); err != nil || status != "cancelled" ||
				reason != "gateway_capability_mismatch" || !released || !unclaimed {
				t.Fatalf("wrong local result %s (%s), released=%t, unclaimed=%t (%v)", status, reason, released, unclaimed, err)
			}
		})
	}
}

func queueCutoverValidation(t *testing.T, p *Postgres, ctx context.Context, workspace string) Run {
	t.Helper()
	item, err := p.CreateTest(ctx, workspace, "synthetic", "")
	if err != nil {
		t.Fatal(err)
	}
	edit, _, err := p.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.SaveDraft(ctx, item.ID, edit.ID, edit.Draft.Revision, "test('synthetic', async () => {});")
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.ValidateDraft(ctx, item.ID, edit.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func enableFixtureBrowserGateway(t *testing.T, p *Postgres, ctx context.Context, workspace string, actor platformActor) {
	t.Helper()
	gateway := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/agents" || r.URL.Query().Get("workspace_id") != workspace {
			t.Errorf("unexpected Gateway request for legacy work: %s %s", r.Method, r.URL)
			out.WriteHeader(404)
			return
		}
		writeJSON(out, 200, map[string]any{"agents": []agentgateway.Agent{{ID: fixtureBrowserAgent, Name: "Browser"}}})
	}))
	t.Cleanup(gateway.Close)
	if err := p.ConfigureAgentGateway(AgentGatewayConfig{URL: gateway.URL, ProjectID: "fixture-project", ProjectKey: "consumer",
		NodeID: "m7-test", NodeToken: "node", ManagerID: "m7-test", ModelIDs: []string{"model"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.changeGatewayRoute(ctx, actor, workspace, "gateway", "", "", fixtureBrowserAgent); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyAuthorValidationContinuesThroughGatewayCutover(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	if err := p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	w, err := p.CreateWorkspace(ctx, "Legacy author")
	if err != nil {
		t.Fatal(err)
	}
	confirmCutoverFixtureScope(t, p, ctx, w.ID)
	item, err := p.CreateTest(ctx, w.ID, "synthetic", "")
	if err != nil {
		t.Fatal(err)
	}
	edit, _, err := p.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.SaveDraft(ctx, item.ID, edit.ID, edit.Draft.Revision, "test('synthetic', async () => {});")
	if err != nil {
		t.Fatal(err)
	}
	author, err := p.CreateAuthor(ctx, item.ID, edit.ID, "確認草稿的結果並驗證", draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	h := newCutoverHarness(t, p, ctx)
	a := h.claim(author.Run.ID)
	actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
	enableFixtureBrowserGateway(t, p, ctx, w.ID, actor)
	script := draft.Script + "\n// author candidate"
	h.upload(a, "author.json", jsonText(map[string]any{"message": "已修改候選稿", "script": script, "requestValidation": true}))
	h.complete(a, "succeeded")
	updated, err := p.Draft(ctx, item.ID)
	if err != nil || updated.Revision != draft.Revision+1 || updated.ValidationRunID == nil {
		t.Fatalf("legacy author lost its formal validation: %+v (%v)", updated, err)
	}
	if queued, err := p.Claim(ctx, "m7-test", 1); err != nil || queued != nil {
		t.Fatal("formal validation began before the original Worker slot was released", err)
	}
	h.release()
	validation := h.claim(*updated.ValidationRunID)
	if validation.Gateway || validation.Kind != "validation" || validation.Script != script || validation.authorizationRevision == nil {
		t.Fatalf("legacy validation lost its source, revision or scope: %+v", validation)
	}
	h.complete(validation, "cancelled")
	h.release()
}

func TestLegacyPlanValidationContinuesThroughGatewayCutover(t *testing.T) {
	p, ctx, item, edit, stage := m10PlanFixture(t)
	confirmCutoverFixtureScope(t, p, ctx, item.WorkspaceID)
	if _, err := p.DiscardEditingSession(ctx, item.ID, edit.ID, edit.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	edit, _, err := p.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	stage.Action = "modify"
	next := PlanStageInput{ID: "finish", Title: "Finish", Action: "create", Args: map[string]StageArgument{},
		Module: &PlannedModule{Slug: "finish", ModuleKind: "step", Description: "Synthetic final stage"}}
	plan, err := p.SavePlan(ctx, item.ID, edit.ID, edit.Draft.Revision, 0, []PlanStageInput{stage, next})
	if err != nil {
		t.Fatal(err)
	}
	actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
	userCtx := context.WithValue(ctx, actorContextKey{}, actor)
	plan, err = p.ConfirmPlan(userCtx, plan.ID, plan.Revision)
	if err != nil || plan.Status != "running" || plan.Stages[0].AuthorRunID == nil {
		t.Fatalf("legacy Plan did not start: %+v (%v)", plan, err)
	}
	h := newCutoverHarness(t, p, ctx)
	read := func() *Plan {
		t.Helper()
		snapshot, err := p.Plan(ctx, item.ID, edit.ID)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	for i := range plan.Stages {
		if plan.Stages[i].AuthorRunID == nil {
			t.Fatalf("Plan did not continue to Stage %d: %+v", i, plan)
		}
		a := h.claim(*plan.Stages[i].AuthorRunID)
		if i == 0 {
			enableFixtureBrowserGateway(t, p, ctx, item.WorkspaceID, actor)
		}
		meta := *a.Author.Platform.Module
		meta.ExportName = "prepare"
		meta.Harness = strings.ReplaceAll(m10BundleSpec, "@lib/setup", "@lib/"+meta.Slug)
		h.upload(a, "author.json", jsonText(map[string]any{"message": "candidate", "script": m10BundleModule,
			"module": meta, "requestValidation": true}))
		h.complete(a, "succeeded")
		if active := read(); active.Stages[i].Status != "authoring" || active.Stages[i].ValidationRunID != nil {
			t.Fatal("Plan scheduled validation before reclaiming author Worker")
		}
		h.release()
		plan = read()
		if plan.Stages[i].Status != "validating" || plan.Stages[i].ValidationRunID == nil {
			t.Fatalf("legacy Plan did not validate its Module: %+v", plan)
		}
		module := h.claim(*plan.Stages[i].ValidationRunID)
		if module.Gateway || module.authorizationRevision == nil {
			t.Fatal("Module validation changed its execution source or lost scope")
		}
		h.upload(module, "report.html", "<html>synthetic module report</html>")
		h.upload(module, "results.json", `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`)
		h.complete(module, "succeeded")
		if active := read(); active.Status != "running" || active.ValidationRunID != nil || active.Stages[i].Status != "validating" {
			t.Fatal("Plan advanced before reclaiming validation Worker")
		}
		h.release()
		plan = read()
	}
	if plan.Status != "composed" || plan.ValidationRunID == nil || plan.BaseRevision != edit.Draft.Revision+1 {
		t.Fatalf("legacy Plan did not compose its verified revision: %+v", plan)
	}
	composed := h.claim(*plan.ValidationRunID)
	if composed.Gateway || composed.authorizationRevision == nil || len(composed.Files) != 3 {
		t.Fatal("composed validation changed its source, scope or bundle")
	}
	h.complete(composed, "cancelled")
	h.release()
}

func TestGatewayPlanExecutionMigration(t *testing.T) {
	p, ctx, item, edit, stage := m10PlanFixture(t)
	confirm := func(item Test, edit EditingSession, ctx context.Context) *Plan {
		t.Helper()
		plan, err := p.SavePlan(ctx, item.ID, edit.ID, edit.Draft.Revision, 0, []PlanStageInput{stage})
		if err != nil {
			t.Fatal(err)
		}
		plan, err = p.ConfirmPlan(ctx, plan.ID, plan.Revision)
		if err != nil || plan.Status != "composed" || plan.ValidationRunID == nil {
			t.Fatalf("expected composed Plan: %+v (%v)", plan, err)
		}
		return plan
	}
	legacy := confirm(item, edit, ctx)
	actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
	enableFixtureBrowserGateway(t, p, ctx, item.WorkspaceID, actor)
	remoteTest, err := p.CreatePlatformTest(ctx, item.WorkspaceID, "Gateway Plan", "", "usecase", nil)
	if err != nil {
		t.Fatal(err)
	}
	remoteEdit, _, err := p.StartEditingSession(ctx, remoteTest.ID)
	if err != nil {
		t.Fatal(err)
	}
	remote := confirm(remoteTest, remoteEdit, context.WithValue(ctx, actorContextKey{}, actor))
	// Restore the 053 schema around the existing execution receipts.
	if _, err = p.DB.ExecContext(ctx, `ALTER TABLE plans DROP COLUMN gateway_execution;
		ALTER TABLE gateway_author_dispatches DROP COLUMN rejected_capability;
		DELETE FROM schema_migrations WHERE name='054_gateway_route_reconciliation.sql'`); err != nil {
		t.Fatal(err)
	}
	if err = p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		plan  *Plan
		actor string
	}{{legacy, ""}, {remote, developmentAdmin}} {
		var viaGateway bool
		var actorID string
		if err := p.DB.QueryRowContext(ctx, `SELECT gateway_execution,COALESCE(gateway_actor_id,'') FROM plans WHERE id=$1`, tc.plan.ID).
			Scan(&viaGateway, &actorID); err != nil || viaGateway != (tc.actor != "") || actorID != tc.actor {
			t.Fatalf("migration changed execution source or assigned a principal: gateway=%t, actor=%q (%v)", viaGateway, actorID, err)
		}
	}
}

func confirmCutoverFixtureScope(t *testing.T, p *Postgres, ctx context.Context, workspace string) {
	t.Helper()
	config, err := normalizeConfig(WorkspaceConfig{Name: "scope", Purpose: "test", BackgroundSummary: "synthetic",
		TimeoutMS: 60000, Targets: []WorkspaceOrigin{{Name: "target", Origin: "https://example.test", Purpose: "test"}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',canonical_config=$2,authorization_revision=1 WHERE id=$1`, workspace, jsonText(config)); err != nil {
		t.Fatal(err)
	}
}

func newCutoverHarness(t *testing.T, p *Postgres, ctx context.Context) m7DBHarness {
	t.Helper()
	files, err := NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.Artifacts = files
	if err = p.RegisterManager(ctx, "m7-test", 1); err != nil {
		t.Fatal(err)
	}
	return m7DBHarness{t: t, p: p, ctx: ctx, files: files}
}
