//go:build integration

package assembly

import (
	"context"
	"encoding/json"
	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestPlanRevalidation(t *testing.T) {
	for _, mode := range []string{"stage", "whole", "image", "queued_image", "cancel", "unknown", "missing", "stale", "capacity"} {
		t.Run(mode, func(t *testing.T) {
			var p *services
			var ctx context.Context
			var pl *plan.Plan
			var a *run.Assignment
			var err error
			const manager = "retry-manager"
			if mode == "stage" {
				p, ctx, pl, a = activeRetryFixture(t, true)
			} else {
				db, c, test, s, first := m10PlanFixture(t)
				p, ctx = db, c
				pl, err = p.PlanService.SavePlan(ctx, test.ID, s.ID, s.Draft.Revision, 0, []plan.PlanStageInput{first})
				if err != nil {
					t.Fatal(err)
				}
				pl, err = p.PlanService.ConfirmPlan(ctx, pl.ID, pl.Revision)
				if err != nil {
					t.Fatal(err)
				}
				if err = p.Nodes.RegisterManager(ctx, manager, 1); err != nil {
					t.Fatal(err)
				}
				if mode == "image" || mode == "queued_image" {
					workerHello(t, p, ctx, manager, "a")
				}
				a, err = claimFixtureAssignment(ctx, p, manager, 1)
				if err != nil || a == nil {
					t.Fatal(err)
				}
			}
			files, err := run.NewLocalArtifacts(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			p.WithRun(files)
			save := func(a *run.Assignment) {
				for name, body := range map[string]string{"report.html": "<html>isolated</html>", "results.json": `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`} {
					if mode == "missing" && name == "results.json" {
						continue
					}
					art, e := files.Save(a.ID, a.AttemptID, name, strings.NewReader(body))
					if e != nil {
						t.Fatal(e)
					}
					if e = p.RunService.SaveArtifact(ctx, art); e != nil {
						t.Fatal(e)
					}
				}
			}
			save(a)
			var second run.Run
			if mode == "capacity" {
				second = queueCutoverValidation(t, p, ctx, a.WorkspaceID)
				if other, e := claimFixtureAssignment(ctx, p, manager, 1); e != nil || other != nil {
					t.Fatal("second started before result", e)
				}
			}
			if err = p.RunService.Complete(ctx, manager, a.ID, a.AttemptID, run.Result{Status: "succeeded"}); err != nil {
				t.Fatal(err)
			}
			read := func() *plan.Plan {
				v, e := p.PlanService.Plan(ctx, pl.TestID, pl.EditingSessionID)
				if e != nil {
					t.Fatal(e)
				}
				return v
			}
			if w := read().Workflow; w.Phase != "reconciling" || w.Run != a.ID {
				t.Fatalf("worker settled early %+v", w)
			}
			if err = p.managerWork().ReleaseSlots(ctx, manager, nil); err != nil {
				t.Fatal(err)
			}
			var released bool
			if err = p.DB.QueryRowContext(ctx, "SELECT slot_released FROM runs WHERE id=$1", a.ID).Scan(&released); err != nil || released {
				t.Fatal("released before settlement", err)
			}
			if mode == "capacity" {
				var unassigned bool
				if e := p.DB.QueryRowContext(ctx, "SELECT attempt_id IS NULL AND status='queued' FROM runs WHERE id=$1", second.ID).Scan(&unassigned); e != nil || !unassigned {
					t.Fatal("second assigned before settlement", e)
				}
			}
			d, err := readFixtureDispatch(ctx, p.DB, a.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			task := agentgateway.Task{ID: *d.TaskID, WorkspaceID: d.CorgiWorkspaceID, ProjectID: d.CorgiProjectID, UserID: d.ActorID, AgentID: d.Target.ID, Capability: d.Capability(), Status: "cancelled", Reason: "lease_expired", Attempt: &agentgateway.Attempt{}}
			if err = p.DB.QueryRowContext(ctx, "SELECT gateway_attempt_id,node_id,lease_version FROM gateway_author_dispatches WHERE run_id=$1", a.ID).Scan(&task.Attempt.ID, &task.Attempt.NodeID, &task.Attempt.Version); err != nil {
				t.Fatal(err)
			}
			if mode == "unknown" {
				task.Reason = ""
			}
			if mode == "cancel" {
				if _, err = p.PlanService.CancelPlan(ctx, pl.ID, pl.Revision); err != nil {
					t.Fatal(err)
				}
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/tasks/"+task.ID+"/cancel" {
					writeJSON(w, 200, task)
					return
				}
				if r.URL.Path != "/v1/tasks/"+task.ID || r.Method != "GET" {
					t.Error(r.URL)
					w.WriteHeader(404)
					return
				}
				writeJSON(w, 200, agentgateway.TaskLookup{Task: task})
			}))
			defer upstream.Close()
			if err = p.Corgi.Configure(corgi.AgentGatewayConfig{URL: upstream.URL, NodeID: "managed", NodeToken: "fixture", ManagerID: manager, ModelIDs: []string{"fixture-model"}}); err != nil {
				t.Fatal(err)
			}
			if mode == "missing" {
				if e := fixtureCorgiController(p, false).reconcile(ctx, a.ID); e != core.ErrConflict {
					t.Fatal("incomplete result settled", e)
				}
				if w := read().Workflow; w.Phase != "reconciling" || w.Reason != "missing_report" {
					t.Fatal(w)
				}
				if e := p.DB.QueryRowContext(ctx, "SELECT slot_released FROM runs WHERE id=$1", a.ID).Scan(&released); e != nil || released {
					t.Fatal("released incomplete attempt", e)
				}
				art, e := files.Save(a.ID, a.AttemptID, "results.json", strings.NewReader(`{"stats":{"expected":0,"unexpected":1},"errors":[]}`))
				if e != nil {
					t.Fatal(e)
				}
				if e = p.RunService.SaveArtifact(ctx, art); e != nil {
					t.Fatal(e)
				}
			}
			if err = fixtureCorgiController(p, false).reconcile(ctx, a.ID); err != nil {
				t.Fatal(err)
			}
			pl = read()
			w := pl.Workflow
			t.Logf("test=%s plan=%s run=%s attempt=%s task=%s reason=%s actions=%v", pl.TestID, pl.ID, a.ID, a.AttemptID, task.ID, w.Reason, w.Actions)
			if pl.Status != "stopped" {
				t.Fatal(pl.Status)
			}
			if mode == "capacity" {
				if e := p.DB.QueryRowContext(ctx, "SELECT slot_released FROM runs WHERE id=$1", a.ID).Scan(&released); e != nil || !released {
					t.Fatal("reclaimed slot not released", e)
				}
				var assignment agentgateway.Assignment
				if e := p.DB.QueryRowContext(ctx, `SELECT task_id,gateway_attempt_id,lease_version,corgi_workspace_id,corgi_project_id,actor_id,target_id,capability FROM gateway_author_dispatches WHERE run_id=$1`, second.ID).Scan(&assignment.TaskID, &assignment.AttemptID, &assignment.Version, &assignment.WorkspaceID, &assignment.ProjectID, &assignment.UserID, &assignment.AgentID, &assignment.Capability); e != nil {
					t.Fatal(e)
				}
				assignment.Input = []byte(core.JSONText(gatewayAuthorInput{RunID: second.ID}))
				assignment.ModelID = "fixture-model"
				assignment.ModelRoute = "gateway"
				assignment.Harness = "builtin"
				if e := fixtureCorgiController(p, false).bind(ctx, assignment); e != nil {
					t.Fatal(e)
				}
				var started bool
				if e := p.DB.QueryRowContext(ctx, "SELECT attempt_id IS NOT NULL AND status='dispatched' FROM runs WHERE id=$1", second.ID).Scan(&started); e != nil || !started {
					t.Fatal("second not admitted after reclamation", e)
				}
				t.Logf("capacity=1 second=%s dispatched only after settlement", second.ID)
				return
			}
			path := "/api/plans/" + pl.ID
			if mode == "stage" {
				path += "/stages/repair"
			}
			api := newFixtureAPI(p, nil, newFixtureEngine(p, slog.Default()), "synthetic-manager", slog.Default()).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
			get := httptest.NewRequest("GET", "/api/tests/"+pl.TestID+"/editing-sessions/"+pl.EditingSessionID, nil)
			get.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
			resp := httptest.NewRecorder()
			api.ServeHTTP(resp, get)
			var projection struct{ Workflow plan.Workflow }
			if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &projection) != nil || projection.Workflow.Run != w.Run || projection.Workflow.Sequence <= w.Sequence || projection.Workflow.Reason != w.Reason {
				t.Fatal("editing projection", resp.Code, projection)
			}
			call := func(key string, req plan.Revalidation) *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", path+"/revalidate", strings.NewReader(core.JSONText(req)))
				r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
				r.Header.Set("Idempotency-Key", key)
				out := httptest.NewRecorder()
				api.ServeHTTP(out, r)
				return out
			}
			body := plan.Revalidation{Source: a.ID, PlanRevision: pl.Revision, Confirmed: true, Candidate: w.Candidate, Bundle: w.Bundle}
			if mode == "cancel" || mode == "unknown" || mode == "missing" {
				if len(w.Actions) != 0 {
					t.Fatal(w)
				}
				if err = p.DB.QueryRowContext(ctx, "SELECT bundle_hash FROM runs WHERE id=$1", a.ID).Scan(&body.Bundle); err != nil {
					t.Fatal(err)
				}
				if out := call(core.NewID(), body); out.Code != 409 {
					t.Fatal(out.Code, out.Body)
				}
				return
			}
			if len(w.Actions) != 1 || w.Actions[0] != "revalidate" {
				t.Fatalf("no recovery %+v", w)
			}
			if mode == "image" {
				workerHello(t, p, ctx, manager, "b")
				if current := read().Workflow; len(current.Actions) != 0 {
					t.Fatal("stale validation offered", current)
				}
				if out := call(core.NewID(), body); out.Code != 409 {
					t.Fatal(out.Code, out.Body)
				}
				var snapshot string
				if err = p.DB.QueryRowContext(ctx, "SELECT worker_revision FROM runs WHERE id=$1", a.ID).Scan(&snapshot); err != nil || snapshot != strings.Repeat("a", 64) {
					t.Fatal("lost original snapshot", err)
				}
				return
			}
			if mode == "stale" {
				if _, err = p.DB.ExecContext(ctx, `UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=$1`, pl.EditingSessionID); err != nil {
					t.Fatal(err)
				}
				if out := call(core.NewID(), body); out.Code != 409 {
					t.Fatal(out.Code, out.Body)
				}
				return
			}
			key := core.NewID()
			bad := body
			bad.Confirmed = false
			if out := call(key, bad); out.Code != 400 {
				t.Fatal(out.Code)
			}
			bad = body
			bad.PlanRevision--
			if out := call(key, bad); out.Code != 409 {
				t.Fatal(out.Code)
			}
			var wg sync.WaitGroup
			var ids [2]string
			for i := range ids {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					out := call(key, body)
					var res struct{ Run run.Run }
					if out.Code != 202 || json.Unmarshal(out.Body.Bytes(), &res) != nil {
						t.Error(out.Code, out.Body)
						return
					}
					ids[i] = res.Run.ID
				}(i)
			}
			wg.Wait()
			if ids[0] == "" || ids[0] != ids[1] || ids[0] == a.ID {
				t.Fatal(ids)
			}
			if out := call(key, bad); out.Code != 409 {
				t.Fatal(out.Code)
			}
			if out := call(core.NewID(), body); out.Code != 409 {
				t.Fatal(out.Code)
			}
			if mode == "queued_image" {
				workerHello(t, p, ctx, manager, "b")
				if next, err := claimFixtureAssignment(ctx, p, manager, 1); err != nil || next != nil {
					t.Fatal("stale recovery dispatched", next, err)
				}
				var blocked bool
				if err := p.DB.QueryRowContext(ctx, `SELECT status='cancelling' AND error='snapshot_mismatch'
 AND attempt_id IS NULL AND manager_id IS NULL AND slot_released FROM runs WHERE id=$1`, ids[0]).Scan(&blocked); err != nil || !blocked {
					t.Fatal("expected unassigned cancellation", err)
				}
				return
			}
			next, err := claimFixtureAssignment(ctx, p, manager, 1)
			if err != nil || next == nil || next.ID != ids[0] || next.Kind != "validation" {
				t.Fatal("recovery", err)
			}
			save(next)
			if err = completeFixtureAssignment(ctx, p, manager, next.ID, next.AttemptID, run.Result{Status: "succeeded"}); err != nil {
				t.Fatal(err)
			}
			if out := call(key, body); out.Code != 202 {
				t.Fatal(out.Code, out.Body)
			}
			old, e := p.RunService.Run(ctx, a.ID)
			if e != nil || old.Status != "cancelled" || old.ReportURL == "" {
				t.Fatal(old, e)
			}
			current := read()
			if mode == "stage" && current.Stages[1].Status != "ready" || mode == "whole" && core.StringValue(current.ValidationRunID) != next.ID {
				t.Fatalf("progress %+v", current)
			}
			t.Logf("revalidated=%s attempt=%s old=%s evidence=%s plan=%s", next.ID, next.AttemptID, old.Status, old.ReportURL, current.Status)
		})
	}
}
