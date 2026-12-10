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
	managernode "github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const fixtureBrowserAgent = "fixture-browser"

func TestGatewayMismatchedCapabilityDrains(t *testing.T) {
	for _, node := range []string{"managed", "other-node", ""} {
		t.Run("node="+node, func(t *testing.T) {
			p, ctx := workspaceTestDB(t)

			w, err := p.CreateWorkspace(ctx, "Mismatched browser Agent")
			if err != nil {
				t.Fatal(err)
			}
			external := node == "other-node"
			actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
			userCtx := withActor(ctx, actor)
			const project, taskID, attemptID = "fixture-project", "fixture-task", "fixture-lease"
			task := agentgateway.Task{ID: taskID, ProjectID: project, WorkspaceID: fixtureCorgiWorkspace, UserID: developmentAdmin,
				AgentID: fixtureBrowserAgent, Capability: gatewayAuthorCapability, Status: "queued"}
			if node != "" {
				task.Attempt = &agentgateway.Attempt{ID: attemptID, NodeID: node, Version: 2}
				task.Status = "running"
			}
			var mu sync.Mutex
			var submission agentgateway.Submission
			cancels, finishes := 0, 0
			gateway := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if strings.HasPrefix(r.URL.Path, "/v1/tasks") &&
					(r.Header.Get("X-Gateway-User-ID") != developmentAdmin || r.Header.Get("Authorization") != "Bearer consumer") {
					t.Error("task operation lost its original principal")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/targets":
					gatewayFixtureTargets(out, fixtureBrowserAgent)
				case "POST /v1/tasks":
					if err := json.NewDecoder(r.Body).Decode(&submission); err != nil {
						t.Error(err)
					}
					writeJSON(out, 202, map[string]string{"task_id": taskID})
				case "GET /v1/tasks/" + taskID:
					writeJSON(out, 200, agentgateway.TaskLookup{Task: task})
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
			if err := p.ConfigureAgentGateway(AgentGatewayConfig{URL: gateway.URL,
				NodeID: "managed", NodeToken: "node", ManagerID: "managed", ModelIDs: []string{"model"},
				ExternalNodeID: "external", ExternalNodeToken: "external-node", ExternalProviderID: "fixture-provider", ExternalModelID: "fixture-external-model"}); err != nil {
				t.Fatal(err)
			}
			externalAgent, browserAgent := "", fixtureBrowserAgent
			if external {
				externalAgent, browserAgent = fixtureBrowserAgent, ""
			}
			gatewayFixtureVault(t, p)
			routeConfig := gatewayFixtureRoute(project, "consumer", "", externalAgent, browserAgent)
			if _, err := p.changeGatewayRoute(ctx, actor, w.ID, routeConfig); err != nil {
				t.Fatal("target discovery should defer capability validation to dispatch", err)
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
			p.Nodes.PublishHeartbeat(managernode.Connection{ManagerID: "managed", GatewayAuthor: true, LastHeartbeat: time.Now()})
			if node == "managed" {
				a := agentgateway.Assignment{Lease: agentgateway.Lease{AttemptID: attemptID, Version: 2},
					TaskID: taskID, ProjectID: project, WorkspaceID: fixtureCorgiWorkspace, UserID: developmentAdmin,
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
			if node != "" {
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
		if r.Method != http.MethodGet || r.URL.Path != "/v1/targets" || r.URL.RawQuery != "" {
			t.Errorf("unexpected Gateway request for legacy work: %s %s", r.Method, r.URL)
			out.WriteHeader(404)
			return
		}
		gatewayFixtureTargets(out, fixtureBrowserAgent)
	}))
	t.Cleanup(gateway.Close)
	if err := p.ConfigureAgentGateway(AgentGatewayConfig{URL: gateway.URL,
		NodeID: "m7-test", NodeToken: "node", ManagerID: "m7-test", ModelIDs: []string{"model"}}); err != nil {
		t.Fatal(err)
	}
	gatewayFixtureVault(t, p)
	if _, err := p.changeGatewayRoute(ctx, actor, workspace, gatewayFixtureRoute("fixture-project", "consumer", "", "", fixtureBrowserAgent)); err != nil {
		t.Fatal(err)
	}
}

func confirmCutoverFixtureScope(t *testing.T, p *Postgres, ctx context.Context, workspace string) {
	t.Helper()
	config, err := workspacedomain.NormalizeConfig(WorkspaceConfig{Name: "scope", Purpose: "test", BackgroundSummary: "synthetic",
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
