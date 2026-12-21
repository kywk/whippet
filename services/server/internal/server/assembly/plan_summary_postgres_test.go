//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
)

func workerHello(t *testing.T, p *services, ctx context.Context, manager, digit string) {
	t.Helper()
	var admin []byte
	if digit != "" {
		admin = []byte(core.JSONText(node.Capabilities{Version: 1, Engines: []string{"builtin"}, Skills: []string{"test-author"}, WorkerRevision: strings.Repeat(digit, 64)}))
	}
	caps, err := node.ParseCapabilities(admin)
	if err != nil {
		t.Fatal(err)
	}
	engine := newFixtureEngine(p, slog.Default())
	session, err := engine.AttachAuthenticatedManager(node.WithPrincipal(ctx, node.Principal{DeploymentToken: true}), manager, &recordPeer{}, core.ManagerHello{Capacity: 1, Admin: admin}, caps, true)
	if err != nil {
		t.Fatal(err)
	}
	// Proofs must survive disconnect and reconstruction of the engine.
	engine.Detach(session)
}

func TestPlanWorkerRevision(t *testing.T) {
	for _, mode := range []string{"create_image_same", "create_image_module", "create_image_late", "create_image_publish", "create_image_missing"} {
		t.Run(mode, func(t *testing.T) { runM10PlanModuleFlow(t, mode, nil) })
	}
}

func TestPlanAutoSummary(t *testing.T) {
	for _, mode := range []string{"create_last", "create_recover", "create_race", "create_budget", "create_report", "create_missing", "create_revoked", "create_late"} {
		t.Run(mode, func(t *testing.T) { runM10PlanModuleFlow(t, mode, nil) })
	}
}

func recoverSummary(t *testing.T, p *services, ctx context.Context, pl *plan.Plan, race bool) {
	t.Helper()
	if v, e := p.PlanService.PlanSummary(ctx, pl.ID); e != nil || v != nil {
		t.Fatal("GET dispatched work", v, e)
	}
	p.WithPlan()
	done := make(chan error, 1)
	if race {
		go func() {
			_, err := p.PlanService.CreatePlanSummary(ctx, pl.ID, pl.Revision, *pl.ValidationRunID)
			done <- err
		}()
	}
	if err := p.PlanService.RecoverWork(context.Background(), &plan.RecoveryCursor{}); err != nil {
		t.Fatal(err)
	}
	if race {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := p.DB.QueryRowContext(ctx, "SELECT count(*) FROM plan_summaries WHERE plan_id=$1", pl.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}

func checkSummaryRetry(t *testing.T, p *services, ctx context.Context, pl *plan.Plan) {
	t.Helper()
	for attempt := 1; attempt <= 2; attempt++ {
		a, err := claimFixtureAssignment(ctx, p, "m10-stage", 1)
		if err != nil || a == nil || a.Author == nil || a.Author.Batch == nil || a.Author.Budget.MaxModelRequests != 1 || a.Author.Budget.MaxDurationMS != 90000 || len(a.Author.AllowedTools) != 0 {
			t.Fatal("unexpected summary allocation", err)
		}
		if err = completeFixtureAssignment(ctx, p, "m10-stage", a.ID, a.AttemptID, run.Result{Status: "failed", Error: "invalid_output"}); err != nil {
			t.Fatal(err)
		}
		if err = p.PlanService.ProgressPlan(context.Background(), pl.ID); err != nil {
			t.Fatal(err)
		}
		current, err := p.PlanService.Plan(ctx, pl.TestID, pl.EditingSessionID)
		if err != nil || current.Workflow.Run != a.ID || current.Workflow.Phase != "blocked" {
			t.Fatal("failed summary not retained", err)
		}
		retry := len(current.Workflow.Actions) == 1 && current.Workflow.Actions[0] == "retry_summary"
		if retry != (attempt == 1) {
			t.Fatal(current.Workflow)
		}
		next, err := p.PlanService.CreatePlanSummary(ctx, pl.ID, pl.Revision, *pl.ValidationRunID)
		if (err == nil) != (attempt == 1) || next.ID == a.ID {
			t.Fatal("retry budget", err)
		}
	}
	var count int
	if err := p.DB.QueryRowContext(ctx, "SELECT count(*) FROM runs WHERE test_id=$1 AND kind='validation'", pl.TestID).Scan(&count); err != nil || count != 1 {
		t.Fatal("validation repeated", count, err)
	}
}

func checkSummaryPublication(t *testing.T, p *services, ctx context.Context, pl *plan.Plan, summary string) {
	t.Helper()
	handler := newFixtureAPI(p, p.Artifacts, nil, cr2ManagerToken, slog.Default()).WithAdminAccess(fixtureAdminKey, fixtureOrigin).Handler(nil)
	req := httptest.NewRequest("POST", fixtureOrigin+"/api/plans/"+pl.ID+"/publish", strings.NewReader(core.JSONText(map[string]any{"planRevision": pl.Revision, "summaryRunId": summary, "confirmed": false})))
	req.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	if out.Code != 400 {
		t.Fatal("missing human confirmation", out.Code)
	}
	token := core.WithAgentToken(ctx, core.AgentToken{ID: core.NewID()})
	if _, err := p.PlanService.PublishPlan(token, pl.ID, pl.Revision, summary); err == nil {
		t.Fatal("agent published")
	}
	// Inject only an impossible conflicting row. No decision or publication
	// is made on behalf of a user, and no version may survive this test.
	_, err := p.DB.ExecContext(ctx, `INSERT INTO custom_report_sessions(editing_session_id,state_revision,draft_revision,validation_run_id,decision)
            VALUES($1,1,$2,$3,'undecided')`, pl.EditingSessionID, pl.BaseRevision, *pl.ValidationRunID)
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.PlanService.PlanSummary(ctx, pl.ID)
	if err != nil || v.PublishReady {
		t.Fatal(v, err)
	}
	if _, err = p.PlanService.PublishPlan(ctx, pl.ID, pl.Revision, summary); err != core.ErrConflict {
		t.Fatal("unexpected report state", err)
	}
	var count int
	if err = p.DB.QueryRowContext(ctx, "SELECT count(*) FROM test_versions WHERE summary_run_id=$1", summary).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

type publishResult struct {
	id  string
	err error
}

func checkRunningSummary(t *testing.T, p *services, ctx context.Context, pl *plan.Plan, runID string) {
	t.Helper()
	original, err := p.PlanService.Plan(ctx, pl.TestID, pl.EditingSessionID)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("postgres", fixtureDatabaseURL(t, ctx, p))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	replica := (&services{DB: db, TestcaseService: p.TestcaseService, RunService: p.RunService, AuthorService: p.AuthorService}).WithPlan().PlanService
	if err = replica.RecoverWork(ctx, &plan.RecoveryCursor{}); err != nil {
		t.Fatal(err)
	}
	if err = replica.ProgressPlan(ctx, pl.ID); err != nil {
		t.Fatal(err)
	}
	_, w, err := replica.EditingWorkflow(ctx, pl.TestID, pl.EditingSessionID)
	if err != nil || w.Sequence != original.Workflow.Sequence || w.Run != runID || w.ValidationRunID != *pl.ValidationRunID {
		t.Fatal("summary changed on takeover", w, err)
	}
	var count int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM plan_summaries WHERE plan_id=$1", pl.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
