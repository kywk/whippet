//go:build integration

package assembly

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func splitFixture(t *testing.T, candidatePrefix ...bool) (*services, context.Context, testcase.Test, testcase.EditingSession, *plandomain.Plan, plandomain.StageSplitRequest) {
	t.Helper()
	return splitFixtureWithArtifacts(t, nil, candidatePrefix...)
}

func splitFixtureWithArtifacts(t *testing.T, artifacts *rundomain.LocalArtifacts, candidatePrefix ...bool) (*services, context.Context, testcase.Test, testcase.EditingSession, *plandomain.Plan, plandomain.StageSplitRequest) {
	t.Helper()
	m10SkillRoot(t)
	cleanRuntimeEnv(t)
	p, ctx, item, s, prefix := m10PlanFixture(t)
	config, configErr := workspacedomain.NormalizeConfig(workspacedomain.WorkspaceConfig{Name: "split", Purpose: "synthetic split", BackgroundSummary: "synthetic context", TimeoutMS: 60000, Targets: []workspacedomain.WorkspaceOrigin{{Name: "target", Origin: "https://example.test", Purpose: "synthetic"}}}, true)
	if configErr != nil {
		t.Fatal(configErr)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',canonical_config=$2,authorization_revision=1 WHERE id=$1`, item.WorkspaceID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.TestcaseService.DiscardEditingSession(ctx, item.ID, s.ID, s.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	s, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	published := prefix
	if len(candidatePrefix) > 0 && candidatePrefix[0] {
		prefix.Action = "create"
		prefix.ModuleVersionID = ""
		prefix.ModuleTestID = ""
		prefix.Module = &plandomain.PlannedModule{Slug: "verified-prefix", ModuleKind: "step", Description: "Independent verified prefix"}
	}
	source := plandomain.PlanStageInput{ID: "work", Title: "Complete the order and preserve every assertion", Action: "create", Module: &plandomain.PlannedModule{Slug: "whole-order", ModuleKind: "step", Description: "Keep confirmed goal, constraints, and order evidence"}, Args: map[string]testcase.StageArgument{"seed": {Kind: "binding", StageID: prefix.ID, Path: []string{}}}, Bind: "order"}
	tail := published
	tail.ID = "tail"
	tail.Args = map[string]testcase.StageArgument{"result": {Kind: "binding", StageID: source.ID, Path: []string{}}}
	plan, err := p.PlanService.SavePlan(ctx, item.ID, s.ID, s.Draft.Revision, 0, []plandomain.PlanStageInput{prefix, source, tail})
	if err != nil {
		t.Fatal(err)
	}
	plan, err = p.PlanService.ConfirmPlanThrough(ctx, plan.ID, plan.Revision, prefix.ID)
	if err != nil {
		t.Fatal("pause prefix", err)
	}
	if prefix.Action == "create" {
		if err = p.Nodes.RegisterManager(ctx, "split-manager", 1); err != nil {
			t.Fatal(err)
		}
		if artifacts != nil {
			p.WithRun(artifacts)
		}
		finishSplitStage(t, p, ctx, core.StringValue(plan.Stages[0].AuthorRunID), false)
		plan, err = p.PlanService.Plan(ctx, item.ID, s.ID)
	}
	if err != nil || plan.Status != "confirmed" {
		t.Fatal("prefix not paused", err)
	}
	a := source
	a.ID = "work-a"
	a.Bind = ""
	a.Module = &plandomain.PlannedModule{Slug: "order-a", ModuleKind: "step", Description: "Prepare order independently"}
	b := source
	b.Module = &plandomain.PlannedModule{Slug: "order-b", ModuleKind: "step", Description: "Verify order and preserve all assertions"}
	b.Args = map[string]testcase.StageArgument{"input": {Kind: "binding", StageID: a.ID, Path: []string{}}}
	return p, ctx, item, s, plan, plandomain.StageSplitRequest{PlanRevision: plan.Revision, Confirmed: true, Stages: []plandomain.PlanStageInput{a, b}}
}

func finishSplitStage(t *testing.T, p *services, ctx context.Context, run string, fail bool) *rundomain.Assignment {
	t.Helper()
	a, err := claimFixtureAssignment(ctx, p, "split-manager", 1)
	if err != nil || a == nil || a.ID != run {
		t.Fatal("claim", err)
	}
	files, ok := p.Artifacts.(*rundomain.LocalArtifacts)
	if !ok {
		files, err = rundomain.NewLocalArtifacts(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		p.WithRun(files)
	}
	meta := *a.Author.Platform.Module
	meta.ExportName = "prepare"
	meta.Harness = strings.ReplaceAll(m10BundleSpec, "@lib/setup", "@lib/"+meta.Slug)
	artifact, err := files.Save(a.ID, a.AttemptID, "author.json", strings.NewReader(core.JSONText(map[string]any{"message": "candidate", "script": m10BundleModule, "module": meta, "requestValidation": true})))
	if err != nil {
		t.Fatal(err)
	}
	if err = p.RunService.SaveArtifact(ctx, artifact); err != nil {
		t.Fatal(err)
	}
	if err = completeFixtureAssignment(ctx, p, "split-manager", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "split-manager", nil); err != nil {
		t.Fatal(err)
	}
	v, err := claimFixtureAssignment(ctx, p, "split-manager", 1)
	if err != nil || v == nil || v.Kind != "validation" {
		t.Fatal("validation", err)
	}
	stats := `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`
	status := "succeeded"
	if fail {
		status = "failed"
		stats = `{"stats":{"expected":0,"unexpected":1,"flaky":0,"skipped":0,"duration":1},"errors":[]}`
	}
	for name, body := range map[string]string{"report.html": "<html>synthetic stage proof</html>", "results.json": stats} {
		artifact, err = files.Save(v.ID, v.AttemptID, name, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.RunService.SaveArtifact(ctx, artifact); err != nil {
			t.Fatal(err)
		}
	}
	if err = completeFixtureAssignment(ctx, p, "split-manager", v.ID, v.AttemptID, rundomain.Result{Status: status}); err != nil {
		t.Fatal(err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "split-manager", nil); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestStageSplitPostgresPreservesPrefixAndResumes(t *testing.T) {
	p, ctx, item, s, original, request := splitFixture(t, true)
	prefix := core.JSONText(original.Stages[0])
	var wg sync.WaitGroup
	results := make([]*plandomain.Plan, 2)
	errs := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = p.PlanService.SplitPlanStage(ctx, original.ID, "work", request)
		}(i)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || core.JSONText(results[0]) != core.JSONText(results[1]) {
		t.Fatal("concurrent split", errs)
	}
	plan := results[0]
	if plan.Revision != original.Revision+1 || plan.Status != "confirmed" || len(plan.Stages) != 4 || core.JSONText(plan.Stages[0]) != prefix || plan.Stages[3].Args["result"].StageID != "work" {
		t.Fatal("prefix/downstream changed")
	}
	var count int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs`).Scan(&count); err != nil || count != 2 {
		t.Fatal("split started a Run", err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE plan_stage_splits SET request=request WHERE plan_id=$1`, plan.ID); err == nil {
		t.Fatal("mutable split policy")
	}
	if _, err := p.PlanService.SavePlan(ctx, item.ID, s.ID, s.Draft.Revision, plan.Revision, request.Stages); !errors.Is(err, core.ErrConflict) {
		t.Fatal("whole rewrite minted budget", err)
	}
	if _, err := p.PlanService.SplitPlanStage(ctx, plan.ID, "work", plandomain.StageSplitRequest{PlanRevision: plan.Revision, Confirmed: true, Stages: request.Stages}); !errors.Is(err, core.ErrConflict) {
		t.Fatal("recursive split", err)
	}
	if err := p.Nodes.RegisterManager(ctx, "split-manager", 1); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WHIPPET_AI_BASE_URL", "https://changed.example/v1")
	for _, stageID := range []string{"work-a", "work"} {
		next, err := p.PlanService.ConfirmPlanThrough(ctx, plan.ID, plan.Revision, stageID)
		if err != nil {
			t.Fatal("confirm child", err)
		}
		var run string
		for _, stage := range next.Stages {
			if stage.ID == stageID {
				run = core.StringValue(stage.AuthorRunID)
			}
		}
		a := finishSplitStage(t, p, ctx, run, false)
		if a.Author.Budget.MaxModelRequests != 4 || a.Author.Budget.MaxToolCalls != 6 || a.Author.Budget.MaxDurationMS != 90000 || a.Author.Budget.EffectiveMaxOutputTokens() != 16384 || a.Author.Runtime.BaseURL != "https://opencode.ai/inference/go/openai/v1" {
			t.Fatal("inflated/drifted child allocation")
		}
		if !strings.Contains(core.JSONText(a.Author.Messages), "preserve every assertion") || !strings.Contains(core.JSONText(a.Author.Messages), "order evidence") {
			t.Fatal("original goal lost")
		}
		if !strings.Contains(core.JSONText(a.Author.Messages), core.StringValue(plan.Stages[0].CandidateVersionID)) {
			t.Fatal("original parent binding lost its pinned upstream contract")
		}
		plan, err = p.PlanService.Plan(ctx, item.ID, s.ID)
		if err != nil || plan.Status != "confirmed" || core.JSONText(plan.Stages[0]) != prefix {
			t.Fatal("child did not pause with prefix", err)
		}
	}
	if plan.Stages[1].Status != "ready" || plan.Stages[2].Status != "ready" || plan.Stages[3].Status != "pending" {
		t.Fatal("unconfirmed tail advanced")
	}
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM plan_stage_split_runs WHERE plan_id=$1`, plan.ID).Scan(&count); err != nil || count != 2 {
		t.Fatal("reservation count", err)
	}
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM plan_stage_split_runs WHERE plan_id=$1`, plan.ID); err == nil {
		t.Fatal("refill reservation")
	}
	composed, err := p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil || composed.Status != "composed" || composed.ValidationRunID == nil {
		t.Fatal("compose", err)
	}
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM test_versions WHERE test_id=$1`, item.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("published without human", err)
	}
	if replay, err := p.PlanService.SplitPlanStage(ctx, original.ID, "work", request); err != nil || replay.Revision != results[0].Revision {
		t.Fatal("historical receipt changed", err)
	}
}

func TestStageSplitPostgresFailureAndStrictInput(t *testing.T) {
	p, ctx, item, s, plan, request := splitFixture(t)
	admin := core.NewID()
	api := newFixtureAPI(p, nil, nil, core.NewID(), slog.New(slog.NewTextHandler(io.Discard, nil))).WithAdminAccess(admin, "").Handler(nil)
	for _, raw := range []string{strings.Replace(core.JSONText(request), `"confirmed":true`, `"confirmed":false`, 1), strings.Replace(core.JSONText(request), `"confirmed":true`, `"confirmed":true,"confirmed":true`, 1), strings.Replace(core.JSONText(request), `"confirmed":true`, `"confirmed":true,"runtime":{}`, 1)} {
		r := httptest.NewRequest("POST", "/api/plans/"+plan.ID+"/stages/work/split", strings.NewReader(raw))
		r.Header.Set("X-Whippet-Admin-Token", admin)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("invalid split status %d", w.Code)
		}
	}
	bad := request
	bad.PlanRevision++
	if _, err := p.PlanService.SplitPlanStage(ctx, plan.ID, "work", bad); !errors.Is(err, core.ErrConflict) {
		t.Fatal("stale CAS", err)
	}
	bad = request
	bad.Stages = append([]plandomain.PlanStageInput{}, request.Stages...)
	bad.Stages[1].ID = "wrong"
	if _, err := p.PlanService.SplitPlanStage(ctx, plan.ID, "work", bad); !errors.Is(err, core.ErrInvalid) {
		t.Fatal("downstream ID changed", err)
	}
	plan, err := p.PlanService.SplitPlanStage(ctx, plan.ID, "work", request)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "split-manager", 1); err != nil {
		t.Fatal(err)
	}
	plan, err = p.PlanService.ConfirmPlanThrough(ctx, plan.ID, plan.Revision, "work-a")
	if err != nil {
		t.Fatal(err)
	}
	finishSplitStage(t, p, ctx, core.StringValue(plan.Stages[1].AuthorRunID), true)
	plan, err = p.PlanService.Plan(ctx, item.ID, s.ID)
	if err != nil || plan.Status != "stopped" || plan.Stages[2].AuthorRunID != nil || plan.Stages[1].Status != "failed" {
		t.Fatal("failed validation advanced", err)
	}
	retry, err := p.PlanService.StageRetry(ctx, plan.ID, "work-a")
	if err != nil || retry.Eligible || core.StringValue(retry.Reason) != "split_budget_reserved" {
		t.Fatal("retry refilled allocation", err)
	}
	if _, err = p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision); !errors.Is(err, core.ErrConflict) {
		t.Fatal("continued failed split", err)
	}
}
