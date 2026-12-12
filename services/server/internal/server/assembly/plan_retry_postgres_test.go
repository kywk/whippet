//go:build integration

package assembly

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func activeRetryFixture(t *testing.T, validation bool) (*services, context.Context, *plandomain.Plan, *rundomain.Assignment) {
	t.Helper()
	p, ctx, item, editing, reuse := m10PlanFixture(t)
	config := workspacedomain.WorkspaceConfig{Name: "retry", Purpose: "synthetic", BackgroundSummary: "synthetic", TimeoutMS: 60000, Targets: []workspacedomain.WorkspaceOrigin{{Name: "target", Origin: "https://example.test", Purpose: "test"}}}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',canonical_config=$2,authorization_revision=1 WHERE id=$1`, item.WorkspaceID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.TestcaseService.DiscardEditingSession(ctx, item.ID, editing.ID, editing.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	editing, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	create := plandomain.PlanStageInput{ID: "repair", Title: "repair", Action: "create", Module: &plandomain.PlannedModule{Slug: "repair", ModuleKind: "step", Description: "synthetic"}, Args: map[string]testcase.StageArgument{}}
	later := create
	later.ID = "later"
	later.Module = &plandomain.PlannedModule{Slug: "later", ModuleKind: "step", Description: "later"}
	plan, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []plandomain.PlanStageInput{reuse, create, later})
	if err != nil {
		t.Fatal(err)
	}
	plan, err = p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "retry-manager", 1); err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, "retry-manager", 1)
	if err != nil || a == nil {
		t.Fatal(err)
	}
	if validation {
		files, err := rundomain.NewLocalArtifacts(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p.WithRun(files)
		meta := *a.Author.Platform.Module
		meta.ExportName = "prepare"
		meta.Harness = strings.ReplaceAll(m10BundleSpec, "@lib/setup", "@lib/repair")
		artifact, err := files.Save(a.ID, a.AttemptID, "author.json", strings.NewReader(core.JSONText(map[string]any{"message": "candidate", "script": m10BundleModule, "module": meta, "requestValidation": true})))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.RunService.SaveArtifact(ctx, artifact); err != nil {
			t.Fatal(err)
		}
		if err = completeFixtureAssignment(ctx, p, "retry-manager", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
			t.Fatal(err)
		}
		if err = p.managerWork().ReleaseSlots(ctx, "retry-manager", nil); err != nil {
			t.Fatal(err)
		}
		a, err = claimFixtureAssignment(ctx, p, "retry-manager", 1)
		if err != nil || a == nil || a.Kind != "validation" {
			t.Fatal("validation", err)
		}
	}
	return p, ctx, plan, a
}

func retryFixture(t *testing.T, validation bool) (*services, context.Context, *plandomain.Plan, plandomain.StageRetryRequest) {
	t.Helper()
	p, ctx, plan, a := activeRetryFixture(t, validation)
	var err error
	if err = completeFixtureAssignment(ctx, p, "retry-manager", a.ID, a.AttemptID, rundomain.Result{Status: "failed", Error: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "retry-manager", nil); err != nil {
		t.Fatal(err)
	}
	plan, err = p.PlanService.Plan(ctx, plan.TestID, plan.EditingSessionID)
	if err != nil || plan.Status != "stopped" {
		t.Fatal("not stopped", err)
	}
	r, err := p.PlanService.StageRetry(ctx, plan.ID, "repair")
	if err != nil || !r.Eligible {
		t.Fatalf("eligibility %+v %v", r, err)
	}
	return p, ctx, plan, plandomain.StageRetryRequest{PlanRevision: plan.Revision, ModuleRevision: r.Source.ModuleRevision, ModuleContextRevision: r.Source.ModuleContextRevision, Confirmed: true, Content: "修復合成案例"}
}

func TestM109StageRetryAtomicAndIdempotent(t *testing.T) {
	for _, validation := range []bool{false, true} {
		t.Run(map[bool]string{false: "author_failed", true: "validation_failed"}[validation], func(t *testing.T) {
			p, ctx, plan, body := retryFixture(t, validation)
			// PostgreSQL itself enforces the pure-read contract, not an HTTP mock.
			p.DB.SetMaxOpenConns(1)
			if _, err := p.DB.ExecContext(ctx, `SET default_transaction_read_only=on`); err != nil {
				t.Fatal(err)
			}
			got, err := p.PlanService.StageRetry(ctx, plan.ID, "repair")
			if err != nil || !got.Eligible {
				t.Fatal("read only", got, err)
			}
			if _, err = p.DB.ExecContext(ctx, `SET default_transaction_read_only=off`); err != nil {
				t.Fatal(err)
			}
			p.DB.SetMaxOpenConns(8)
			var wg sync.WaitGroup
			results := make([]*plandomain.Plan, 2)
			errs := make([]error, 2)
			for i := range results {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					results[i], errs[i] = p.PlanService.RetryPlanStage(ctx, plan.ID, "repair", body)
				}(i)
			}
			wg.Wait()
			if errs[0] != nil || errs[1] != nil {
				t.Fatal(errs)
			}
			a, b := results[0], results[1]
			if *a.Stages[1].AuthorRunID != *b.Stages[1].AuthorRunID || a.Revision != plan.Revision+1 || a.Status != "running" || a.Stages[0].ModuleVersionID != plan.Stages[0].ModuleVersionID || a.Stages[2].Status != "pending" || a.Stages[1].CandidateVersionID != nil || a.Stages[1].ValidationRunID != nil {
				t.Fatal("retry mutated wrong stage")
			}
			var count int
			if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM plan_stage_retries WHERE plan_id=$1`, plan.ID).Scan(&count); err != nil || count != 1 {
				t.Fatal(count, err)
			}
			changed := body
			changed.Content += "different"
			if _, err = p.PlanService.RetryPlanStage(ctx, plan.ID, "repair", changed); !errors.Is(err, core.ErrConflict) {
				t.Fatal("different body", err)
			}
			if _, err = p.PlanService.CancelPlan(ctx, plan.ID, a.Revision); err != nil {
				t.Fatal(err)
			}
			replay, err := p.PlanService.RetryPlanStage(ctx, plan.ID, "repair", body)
			if err != nil || *replay.Stages[1].AuthorRunID != *a.Stages[1].AuthorRunID {
				t.Fatal("cancel replay", err)
			}
			now, err := p.PlanService.Plan(ctx, plan.TestID, plan.EditingSessionID)
			if err != nil || now.Status != "stopped" {
				t.Fatal("resurrected", err)
			}
			r, err := p.PlanService.StageRetry(ctx, plan.ID, "repair")
			if err != nil || r.Eligible || core.StringValue(r.Reason) != "cancelled" {
				t.Fatal(r, err)
			}
		})
	}
}

func TestM109StageRetryGuardsAndRollback(t *testing.T) {
	for _, mode := range []string{"reclaim", "context", "usecase_context", "cancelled", "scope", "prior", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			p, ctx, plan, body := retryFixture(t, false)
			source := *plan.Stages[1].AuthorRunID
			var sqlText string
			var arg any = source
			switch mode {
			case "reclaim":
				sqlText = `UPDATE runs SET slot_released=false WHERE id=$1`
			case "context":
				sqlText = `UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=(SELECT editing_session_id FROM runs WHERE id=$1)`
			case "usecase_context":
				sqlText = `UPDATE editing_sessions SET context_revision=context_revision+1 WHERE id=$1`
				arg = plan.EditingSessionID
			case "cancelled":
				sqlText = `UPDATE runs SET status='cancelled' WHERE id=$1`
			case "scope":
				sqlText = `UPDATE workspaces SET lifecycle='draft',canonical_config=NULL WHERE id=(SELECT workspace_id FROM runs WHERE id=$1)`
			case "prior":
				plan.Stages[0].ModuleVersionID = core.NewID()
				sqlText = `UPDATE plans SET stages=$2 WHERE id=$1`
				arg = plan.ID
			case "rollback":
				sqlText = `CREATE FUNCTION reject_retry_fixture() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic'; END $$`
				arg = nil
			}
			var err error
			if mode == "prior" {
				_, err = p.DB.ExecContext(ctx, sqlText, arg, core.JSONText(plan.Stages))
			} else if mode == "rollback" {
				_, err = p.DB.ExecContext(ctx, sqlText)
				if err == nil {
					_, err = p.DB.ExecContext(ctx, `CREATE TRIGGER reject_retry_fixture BEFORE INSERT ON plan_stage_retries FOR EACH ROW EXECUTE FUNCTION reject_retry_fixture()`)
				}
			} else {
				_, err = p.DB.ExecContext(ctx, sqlText, arg)
			}
			if err != nil {
				t.Fatal(err)
			}
			var before int
			if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs`).Scan(&before); err != nil {
				t.Fatal(err)
			}
			if mode != "rollback" {
				r, err := p.PlanService.StageRetry(ctx, plan.ID, "repair")
				if err != nil || r.Eligible {
					t.Fatal(r, err)
				}
			}
			if _, err = p.PlanService.RetryPlanStage(ctx, plan.ID, "repair", body); err == nil {
				t.Fatal("guard accepted")
			}
			var after, count int
			p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs`).Scan(&after)
			p.DB.QueryRowContext(ctx, `SELECT count(*) FROM plan_stage_retries`).Scan(&count)
			if before != after || count != 0 {
				t.Fatal("partial transaction")
			}
		})
	}
}

func TestM109StageRetryHTTP(t *testing.T) {
	p, ctx, plan, body := retryFixture(t, false)
	api := newFixtureAPI(p, nil, newFixtureEngine(p, slog.New(slog.NewTextHandler(io.Discard, nil))), "synthetic-manager", slog.Default()).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
	call := func(w *httptest.ResponseRecorder, r *http.Request) {
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		api.ServeHTTP(w, r)
	}
	path := "/api/plans/" + plan.ID + "/stages/repair/retry"
	for _, payload := range []string{`{}`, `{"planRevision":1,"moduleRevision":1,"moduleContextRevision":null,"confirmed":true,"content":"repair"}`, strings.TrimSuffix(core.JSONText(body), "}") + `,"moduleTestId":"` + core.NewID() + `"}`} {
		w := httptest.NewRecorder()
		call(w, httptest.NewRequest("POST", path, strings.NewReader(payload)))
		if w.Code != 400 {
			t.Fatal("bad body", w.Code)
		}
	}
	w := httptest.NewRecorder()
	call(w, httptest.NewRequest("GET", path, nil))
	var envelope struct {
		Retry plandomain.StageRetry `json:"retry"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &envelope) != nil || !envelope.Retry.Eligible {
		t.Fatal("GET", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	call(w, httptest.NewRequest("GET", "/api/plans/"+plan.ID+"/stages/missing/retry", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	call(w, httptest.NewRequest("POST", path, strings.NewReader(core.JSONText(body))))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := p.PlanService.StageRetry(ctx, plan.ID, "repair"); err != nil {
		t.Fatal(err)
	}
}

func TestM109StageRetryPriorCandidateAndLateValidation(t *testing.T) {
	p, ctx, plan, _ := retryFixture(t, true)
	prior := plan.Stages[1]
	var attempt string
	if err := p.DB.QueryRowContext(ctx, `SELECT attempt_id FROM runs WHERE id=$1`, *prior.ValidationRunID).Scan(&attempt); err != nil {
		t.Fatal(err)
	}
	// Turn this isolated failed-validation fixture into a proven ready predecessor.
	// No live worker/model or application data is involved.
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='collecting' WHERE id=$1`, *prior.ValidationRunID); err != nil {
		t.Fatal(err)
	}
	files := p.Artifacts.(*rundomain.LocalArtifacts)
	for name, body := range map[string]string{"report.html": "<html>synthetic</html>", "results.json": `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`} {
		a, err := files.Save(*prior.ValidationRunID, attempt, name, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.RunService.SaveArtifact(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='succeeded' WHERE id=$1`, *prior.ValidationRunID); err != nil {
		t.Fatal(err)
	}
	plan.Stages[1].Status = "ready"
	if _, err := p.DB.ExecContext(ctx, `UPDATE plans SET status='running',stages=$2 WHERE id=$1`, plan.ID, core.JSONText(plan.Stages)); err != nil {
		t.Fatal(err)
	}
	if err := p.PlanService.ProgressPlan(ctx, plan.ID); err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, "retry-manager", 1)
	if err != nil || a == nil {
		t.Fatal(err)
	}
	if err = completeFixtureAssignment(ctx, p, "retry-manager", a.ID, a.AttemptID, rundomain.Result{Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "retry-manager", nil); err != nil {
		t.Fatal(err)
	}
	plan, err = p.PlanService.Plan(ctx, plan.TestID, plan.EditingSessionID)
	if err != nil {
		t.Fatal(err)
	}
	// Includes the read-only proof path for a ready candidate (no FOR UPDATE).
	eligibility, err := p.PlanService.StageRetry(ctx, plan.ID, "later")
	if err != nil || !eligibility.Eligible {
		t.Fatal(eligibility, err)
	}
	body := plandomain.StageRetryRequest{PlanRevision: plan.Revision, ModuleRevision: eligibility.Source.ModuleRevision, ModuleContextRevision: eligibility.Source.ModuleContextRevision, Confirmed: true, Content: "repair later"}
	retried, err := p.PlanService.RetryPlanStage(ctx, plan.ID, "later", body)
	if err != nil {
		t.Fatal(err)
	}
	if core.JSONText(retried.Stages[1]) != core.JSONText(plan.Stages[1]) {
		t.Fatal("ready candidate changed")
	}
	// Replay an old unresolved validation request after the Plan is running again.
	// Even with exact draft/context, its stage/source is no longer authoring.
	if _, err = p.DB.ExecContext(ctx, `UPDATE module_validation_requests SET resolved=false,validation_run_id=NULL WHERE source_run_id=$1`, *prior.AuthorRunID); err != nil {
		t.Fatal(err)
	}
	var before, after int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs`).Scan(&before)
	var sid string
	p.DB.QueryRowContext(ctx, `SELECT editing_session_id FROM runs WHERE id=$1`, *prior.AuthorRunID).Scan(&sid)
	if err = p.PlanService.ScheduleModuleValidation(ctx, *prior.AuthorRunID, prior.ModuleTestID, sid); err != nil {
		t.Fatal(err)
	}
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs`).Scan(&after)
	if before != after {
		t.Fatal("old validation resurrected")
	}
}

func TestM109StageRetryOldSourceCannotSchedule(t *testing.T) {
	p, ctx, plan, body := retryFixture(t, true)
	old := plan.Stages[1]
	retried, err := p.PlanService.RetryPlanStage(ctx, plan.ID, "repair", body)
	if err != nil {
		t.Fatal(err)
	}
	var sid string
	if err = p.DB.QueryRowContext(ctx, `SELECT editing_session_id FROM runs WHERE id=$1`, *old.AuthorRunID).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	// Force all other scheduler predicates true to isolate the new source guard.
	if _, err = p.DB.ExecContext(ctx, `UPDATE module_validation_requests SET resolved=false,validation_run_id=NULL,context_revision=(SELECT context_revision FROM editing_sessions WHERE id=$2) WHERE source_run_id=$1`, *old.AuthorRunID, sid); err != nil {
		t.Fatal(err)
	}
	var before, after int
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs`).Scan(&before)
	if err = p.PlanService.ScheduleModuleValidation(ctx, *old.AuthorRunID, old.ModuleTestID, sid); err != nil {
		t.Fatal(err)
	}
	p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs`).Scan(&after)
	if before != after {
		t.Fatal("old source scheduled")
	}
	var raw []byte
	if err = p.DB.QueryRowContext(ctx, `SELECT author_payload FROM runs WHERE id=$1`, *retried.Stages[1].AuthorRunID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var input author.AuthorInput
	if json.Unmarshal(raw, &input) != nil || input.ContextRevision != body.ModuleContextRevision+1 || input.EditingSessionID != sid {
		t.Fatal("fresh snapshot/session wrong")
	}
}

func TestM109StageRetryCancelHistory(t *testing.T) {
	for _, mode := range []string{"author_cancel_failed", "validation_cancel_failed"} {
		t.Run(mode, func(t *testing.T) {
			p, ctx, plan, body := retryFixture(t, mode == "validation_cancel_failed")
			run := *plan.Stages[1].AuthorRunID
			if mode == "validation_cancel_failed" {
				run = *plan.Stages[1].ValidationRunID
			}
			var marker *bool
			if err := p.DB.QueryRowContext(ctx, `SELECT cancel_requested FROM runs WHERE id=$1`, run).Scan(&marker); err != nil || marker == nil || *marker {
				t.Fatal("new Run must be explicit false", err)
			}
			if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='cancelling' WHERE id=$1`, run); err != nil {
				t.Fatal(err)
			}
			for _, reset := range []string{"false", "NULL"} {
				if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET status='failed',cancel_requested=`+reset+` WHERE id=$1`, run); err != nil {
					t.Fatal(err)
				}
				if err := p.DB.QueryRowContext(ctx, `SELECT cancel_requested FROM runs WHERE id=$1`, run).Scan(&marker); err != nil {
					t.Fatal(err)
				}
				if marker == nil || !*marker {
					t.Fatal("cleared cancellation history")
				}
			}
			r, err := p.PlanService.StageRetry(ctx, plan.ID, "repair")
			if err != nil || r.Eligible || core.StringValue(r.Reason) != "cancelled" {
				t.Fatal(r, err)
			}
			if _, err = p.PlanService.RetryPlanStage(ctx, plan.ID, "repair", body); !errors.Is(err, core.ErrConflict) {
				t.Fatal("cancel/unknown accepted", err)
			}
		})
	}
}
