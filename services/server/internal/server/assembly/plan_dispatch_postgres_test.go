//go:build integration

package assembly

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestM10PostgresPlanModuleDispatchIsolation(t *testing.T) {
	for _, mode := range []string{"create", "modify", "active_session", "create_stale", "create_atomic_rollback", "create_reconnect", "create_takeover"} {
		t.Run(mode, func(t *testing.T) { runM10PlanModuleFlow(t, mode, nil) })
	}
}
func runM10PlanModuleFlow(t *testing.T, mode string, bridge func(*testing.T, *services, *rundomain.Assignment, *rundomain.LocalArtifacts)) {

	p, ctx, item, editing, stage := m10PlanFixture(t)
	config, err := workspacedomain.NormalizeConfig(workspacedomain.WorkspaceConfig{Name: "scope", Purpose: "test", BackgroundSummary: "synthetic", TimeoutMS: 60000, Targets: []workspacedomain.WorkspaceOrigin{{Name: "target", Origin: "https://example.test", Purpose: "test"}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',canonical_config=$2,authorization_revision=1 WHERE id=$1`, item.WorkspaceID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	if _, err = p.TestcaseService.DiscardEditingSession(ctx, item.ID, editing.ID, editing.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	editing, _, err = p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(mode, "create") {
		stage.Action = "create"
		stage.ModuleVersionID = ""
		stage.Module = &plandomain.PlannedModule{Slug: "new-module", ModuleKind: "step", Description: "synthetic"}
	} else {
		stage.Action = "modify"
	}
	inputs := []plandomain.PlanStageInput{stage}
	if mode == "create_context" || mode == "create_pause" {
		inputs = append(inputs, plandomain.PlanStageInput{ID: "downstream", Title: "consume output", Action: "create", Module: &plandomain.PlannedModule{Slug: "downstream", ModuleKind: "step", Description: "Consume prior output"}, Args: map[string]testcase.StageArgument{"input": {Kind: "binding", StageID: stage.ID, Path: []string{}}}})
	}
	plan, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "active_session" {
		if _, _, err = p.TestcaseService.StartEditingSession(ctx, plan.Stages[0].ModuleTestID); err != nil {
			t.Fatal(err)
		}
	}
	var confirmedRun string
	if mode == "create_pause" || mode == "create_last" {
		limited, ok := any(p.PlanService).(interface {
			ConfirmPlanThrough(context.Context, string, int, string) (*plandomain.Plan, error)
		})
		if !ok {
			t.Fatal("Stage-limited confirmation unavailable")
		}
		confirmed, e := limited.ConfirmPlanThrough(ctx, plan.ID, plan.Revision, stage.ID)
		if e != nil || confirmed.Status != "running" || confirmed.Stages[0].AuthorRunID == nil {
			t.Fatal("limited confirmation", e)
		}
		confirmedRun = *confirmed.Stages[0].AuthorRunID
		if _, e = limited.ConfirmPlanThrough(ctx, plan.ID, plan.Revision, "downstream"); !errors.Is(e, core.ErrConflict) {
			t.Fatal("different confirmation body replayed", e)
		}
		if repeated, e := limited.ConfirmPlanThrough(ctx, plan.ID, plan.Revision, stage.ID); e != nil || *repeated.Stages[0].AuthorRunID != confirmedRun {
			t.Fatal("confirmation duplicated", e)
		}
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	plan, _, _, err = p.PlanService.LockPlan(ctx, tx, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	plan.Status = "running"
	if _, err = tx.ExecContext(ctx, `UPDATE plans SET status='running' WHERE id=$1`, plan.ID); err != nil {
		t.Fatal(err)
	}
	run := confirmedRun
	if confirmedRun == "" {
		run, err = p.PlanService.DispatchModule(ctx, tx, plan, item.WorkspaceID, 0)
	}
	if mode == "active_session" {
		if err == nil {
			t.Fatal("active Module session taken over")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var script string
	if err = tx.QueryRowContext(ctx, `SELECT author_payload,script_snapshot FROM runs WHERE id=$1`, run).Scan(&raw, &script); err != nil {
		t.Fatal(err)
	}
	var input author.AuthorInput
	if json.Unmarshal(raw, &input) != nil || input.Platform == nil || core.StringValue(input.Platform.PlanID) != plan.ID || core.StringValue(input.Platform.StageID) != stage.ID {
		t.Fatal("stage binding missing")
	}
	if mode == "modify" && (input.SourceVersion == nil || input.SourceVersion.ID != stage.ModuleVersionID || script != m10BundleModule) {
		t.Fatal("modify did not pin requested source")
	}
	if strings.HasPrefix(mode, "create") && (input.SourceVersion != nil || input.Platform.Module.Slug != "new-module") {
		t.Fatal("create identity wrong")
	}
	if _, err = p.PlanService.DispatchModule(ctx, tx, plan, item.WorkspaceID, 0); err == nil {
		t.Fatal("duplicate Stage dispatch")
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = p.Nodes.RegisterManager(ctx, "m10-stage", 1); err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, "m10-stage", 1)
	if err != nil || a == nil || a.ID != run {
		t.Fatal("claim stage", err)
	}
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.WithRun(files)
	meta := *input.Platform.Module
	meta.ExportName = "prepare"
	meta.Harness = strings.ReplaceAll(m10BundleSpec, "@lib/setup", "@lib/"+meta.Slug)
	artifact, err := files.Save(a.ID, a.AttemptID, "author.json", strings.NewReader(core.JSONText(map[string]any{"message": "candidate", "script": m10BundleModule, "module": meta, "requestValidation": true})))
	if err != nil {
		t.Fatal(err)
	}
	if err = p.RunService.SaveArtifact(ctx, artifact); err != nil {
		t.Fatal(err)
	}
	if err = p.RunService.Complete(ctx, "m10-stage", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if mode == "create_reconnect" {
		engine := newFixtureEngine(p, slog.Default())
		session, e := engine.Attach(ctx, a.ManagerID, 1, &recordPeer{})
		if e != nil {
			t.Fatal(e)
		}
		engine.Detach(session)
		engine.Close()
	}
	if err = p.managerWork().ReleaseSlots(ctx, "m10-stage", nil); err != nil {
		t.Fatal(err)
	}
	finished, err := p.RunService.Run(ctx, a.ID)
	if err != nil || finished.Status != "succeeded" {
		t.Fatal("stage completion", finished.Status, err)
	}
	var candidate, hash string
	var revision int
	if err = p.DB.QueryRowContext(ctx, `SELECT id,bundle_hash,revision FROM plan_module_candidates WHERE source_run_id=$1`, a.ID).Scan(&candidate, &hash, &revision); err != nil || !core.ValidID(candidate) || !author.Sha256Hex(hash) || revision != a.Author.BaseRevision+1 {
		t.Fatal("candidate not bound before validation", err)
	}
	var count int
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM test_versions WHERE id=$1`, candidate).Scan(&count); err != nil || count != 0 {
		t.Fatal("candidate prematurely published", err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE plan_module_candidates SET revision=revision+1 WHERE id=$1`, candidate); err == nil {
		t.Fatal("candidate binding mutable")
	}
	if mode == "create_takeover" {
		takeover := (&services{DB: p.DB}).WithRun(p.Artifacts).WithTestcase().WithWorkspace(workspacedomain.Config{Secrets: p.WorkspaceService.SecretVault()}).WithPlan().WithAuthor()
		if err = takeover.PlanService.RecoverWork(ctx, &plandomain.RecoveryCursor{}); err != nil {
			t.Fatal(err)
		}
	} else if err = p.PlanService.ProgressWork(ctx, []string{a.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM module_validation_requests WHERE source_run_id=$1 AND validation_run_id IS NOT NULL`, a.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("candidate not validated after reclaim", err)
	}
	if strings.HasPrefix(mode, "create_image_") {
		workerHello(t, p, ctx, "m10-stage", "a")
	}
	validation, err := claimFixtureAssignment(ctx, p, "m10-stage", 1)
	if err != nil || validation == nil || validation.Kind != "validation" {
		t.Fatal("claim validation", err)
	}
	// Synthetic report tests Server state transitions; runtime acceptance is separate.
	for name, body := range map[string]string{"report.html": "<html>synthetic stage proof</html>", "results.json": `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`} {
		artifact, err = files.Save(validation.ID, validation.AttemptID, name, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.RunService.SaveArtifact(ctx, artifact); err != nil {
			t.Fatal(err)
		}
	}
	if err = completeFixtureAssignment(ctx, p, "m10-stage", validation.ID, validation.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "m10-stage", nil); err != nil {
		t.Fatal(err)
	}
	if mode == "create_last" {
		if err = p.PlanService.RecoverWork(context.Background(), &plandomain.RecoveryCursor{}); err != nil {
			t.Fatal(err)
		}
		paused, e := p.PlanService.Plan(ctx, item.ID, editing.ID)
		if e != nil || paused.Status != "confirmed" || paused.ValidationRunID != nil || paused.Stages[0].Status != "ready" {
			t.Fatal("last stage widened to compose", e)
		}
		return
	}
	if mode == "create_pause" {
		paused, e := p.PlanService.Plan(ctx, item.ID, editing.ID)
		if e != nil || paused.Status != "confirmed" || paused.Stages[0].Status != "ready" || paused.Stages[1].Status != "pending" || paused.Stages[1].AuthorRunID != nil || paused.ValidationRunID != nil {
			t.Fatal("did not pause after Stage validation", e)
		}
		if next, e := claimFixtureAssignment(ctx, p, "m10-stage", 1); e != nil || next != nil {
			t.Fatal("unconfirmed Stage dispatched", e)
		}
		limited := any(p.PlanService).(interface {
			ConfirmPlanThrough(context.Context, string, int, string) (*plandomain.Plan, error)
		})
		if _, e = limited.ConfirmPlanThrough(ctx, plan.ID, paused.Revision, stage.ID); !errors.Is(e, core.ErrConflict) {
			t.Fatal("ready boundary accepted", e)
		}
		resumed, e := p.PlanService.ConfirmPlan(ctx, plan.ID, paused.Revision)
		if e != nil || resumed.Status != "running" || resumed.Stages[1].AuthorRunID == nil {
			t.Fatal("resume failed", e)
		}
		if _, e = p.PlanService.CancelPlan(ctx, plan.ID, resumed.Revision); e != nil {
			t.Fatal(e)
		}
		return
	}
	if mode == "create_context" {
		a, err := claimFixtureAssignment(ctx, p, "m10-stage", 1)
		if err != nil || a == nil || a.Kind != "author" {
			t.Fatal("downstream dispatch", err)
		}
		check := func(a *rundomain.Assignment) {
			t.Helper()
			body := ""
			for _, m := range a.Author.Messages {
				body += m.Content
			}
			if !strings.Contains(body, candidate) || !strings.Contains(body, `"input"`) || !strings.Contains(body, `"exportName":"prepare"`) {
				t.Fatal("validated candidate contract missing")
			}
		}
		check(a)
		if err = completeFixtureAssignment(ctx, p, "m10-stage", a.ID, a.AttemptID, rundomain.Result{Status: "failed", Error: "synthetic"}); err != nil {
			t.Fatal(err)
		}
		if err = p.managerWork().ReleaseSlots(ctx, "m10-stage", nil); err != nil {
			t.Fatal(err)
		}
		r, err := p.PlanService.StageRetry(ctx, plan.ID, "downstream")
		if err != nil || !r.Eligible {
			t.Fatal("candidate retry", err)
		}
		_, err = p.PlanService.RetryPlanStage(ctx, plan.ID, "downstream", plandomain.StageRetryRequest{PlanRevision: r.PlanRevision, ModuleRevision: r.Source.ModuleRevision, ModuleContextRevision: r.Source.ModuleContextRevision, Confirmed: true, Content: "repair"})
		if err != nil {
			t.Fatal(err)
		}
		a, err = claimFixtureAssignment(ctx, p, "m10-stage", 1)
		if err != nil || a == nil {
			t.Fatal(err)
		}
		check(a)
		return
	}
	composed, err := p.PlanService.Plan(ctx, item.ID, editing.ID)
	if err != nil || composed.Status != "composed" || composed.Stages[0].CandidateVersionID == nil || *composed.Stages[0].CandidateVersionID != candidate {
		t.Fatalf("candidate Compose: %+v, reason=%s err=%v", composed, core.StringValue(composed.Error), err)
	}
	if mode == "create_image_module" {
		// Only the module proof is stale. The whole validation runs on B.
		workerHello(t, p, ctx, "m10-stage", "b")
	}
	usecase, err := claimFixtureAssignment(ctx, p, "m10-stage", 1)
	if err != nil || usecase == nil || usecase.TestID == nil || *usecase.TestID != item.ID || len(usecase.Files) != 2 {
		t.Fatal("pinned Use Case bundle missing", err)
	}
	for name, body := range map[string]string{"report.html": "<html>synthetic Use Case proof</html>", "results.json": `{"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0,"duration":1},"errors":[]}`} {
		artifact, err = files.Save(usecase.ID, usecase.AttemptID, name, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.RunService.SaveArtifact(ctx, artifact); err != nil {
			t.Fatal(err)
		}
	}
	usecaseStatus := "succeeded"
	if mode == "create_compose_repair" {
		usecaseStatus = "failed"
	}
	if mode == "create_compose_cancel" {
		usecaseStatus = "cancelled"
	}
	if err = p.RunService.Complete(ctx, "m10-stage", usecase.ID, usecase.AttemptID, rundomain.Result{Status: usecaseStatus}); err != nil {
		t.Fatal(err)
	}
	if _, err = p.PlanService.CreatePlanSummary(ctx, composed.ID, composed.Revision, usecase.ID); err == nil {
		t.Fatal("summary allowed before validation reclaim")
	}
	if mode == "create_image_same" {
		workerHello(t, p, ctx, "m10-stage", "a")
	}
	if mode == "create_image_module" {
		if err = p.managerWork().ReleaseSlots(ctx, "m10-stage", nil); err != nil {
			t.Fatal(err)
		}
		if err = p.PlanService.RecoverWork(context.Background(), &plandomain.RecoveryCursor{}); err != nil {
			t.Fatal(err)
		}
		if _, e := p.PlanService.CreatePlanSummary(ctx, composed.ID, composed.Revision, usecase.ID); e != core.ErrConflict {
			t.Fatal("manual summary accepted stale module", e)
		}
		if e := p.DB.QueryRowContext(ctx, "SELECT count(*) FROM plan_summaries WHERE plan_id=$1", composed.ID).Scan(&count); e != nil || count != 0 {
			t.Fatal("summary queued with stale module", count, e)
		}
		return
	}
	if mode == "create_missing" {
		p.WithRun(nil)
		if err = p.managerWork().ReleaseSlots(ctx, "m10-stage", nil); err != nil {
			t.Fatal(err)
		}
		if v, e := p.PlanService.PlanSummary(ctx, composed.ID); e != nil || v != nil {
			t.Fatal("missing evidence admitted", e)
		}
		if _, e := p.PlanService.CreatePlanSummary(ctx, composed.ID, composed.Revision, usecase.ID); e == nil {
			t.Fatal("manual bypass")
		}
		p.WithRun(files)
		if err = p.PlanService.RecoverWork(context.Background(), &plandomain.RecoveryCursor{}); err != nil {
			t.Fatal(err)
		}
	} else if mode == "create_recover" || mode == "create_race" {
		// Stop between durable settlement and the progress callback: reclaim the seat in SQL only.
		if _, err = p.DB.ExecContext(ctx, `UPDATE runs SET slot_released=true WHERE id=$1`, usecase.ID); err != nil {
			t.Fatal(err)
		}
		recoverSummary(t, p, ctx, composed, mode == "create_race")
	} else if err = p.managerWork().ReleaseSlots(ctx, "m10-stage", nil); err != nil {
		t.Fatal(err)
	}
	if mode == "create_compose_cancel" {
		r, e := p.PlanService.StageRetry(ctx, plan.ID, stage.ID)
		if e != nil || r.Eligible {
			t.Fatal("cancelled Compose admitted", e)
		}
		return
	}
	if mode == "create_compose_repair" {
		stopped, e := p.PlanService.Plan(ctx, item.ID, editing.ID)
		if e != nil || stopped.Status != "stopped" || stopped.Stages[0].Status != "ready" {
			t.Fatal("compose failure did not stop Plan", e)
		}
		for _, guard := range []struct{ change, restore string }{
			{"status='succeeded'", "status='failed'"},

			{"slot_released=false", "slot_released=true"},
		} {
			if _, e = p.DB.ExecContext(ctx, `UPDATE runs SET `+guard.change+` WHERE id=$1`, usecase.ID); e != nil {
				t.Fatal(e)
			}
			blocked, e := p.PlanService.StageRetry(ctx, plan.ID, stage.ID)
			if e != nil || blocked.Eligible {
				t.Fatal("invalid Compose proof admitted", guard.change, e)
			}
			if _, e = p.DB.ExecContext(ctx, `UPDATE runs SET `+guard.restore+` WHERE id=$1`, usecase.ID); e != nil {
				t.Fatal(e)
			}
		}
		if _, e = p.DB.ExecContext(ctx, `UPDATE runs SET draft_revision=draft_revision+1 WHERE id=$1`, usecase.ID); e == nil {
			t.Fatal("immutable Compose snapshot changed")
		}
		if _, e = p.DB.ExecContext(ctx, `UPDATE plans SET validation_run_id=$2 WHERE id=$1`, plan.ID, validation.ID); e != nil {
			t.Fatal(e)
		}
		wrong, e := p.PlanService.StageRetry(ctx, plan.ID, stage.ID)
		if e != nil || wrong.Eligible {
			t.Fatal("foreign validation admitted", e)
		}
		if _, e = p.DB.ExecContext(ctx, `UPDATE plans SET validation_run_id=$2 WHERE id=$1`, plan.ID, usecase.ID); e != nil {
			t.Fatal(e)
		}
		retry, e := p.PlanService.StageRetry(ctx, plan.ID, stage.ID)
		if e != nil || !retry.Eligible {
			t.Fatal("last ready Stage cannot repair failed Compose", e, core.StringValue(retry.Reason))
		}
		body := plandomain.StageRetryRequest{PlanRevision: retry.PlanRevision, ModuleRevision: retry.Source.ModuleRevision, ModuleContextRevision: retry.Source.ModuleContextRevision, Confirmed: true, Content: "Repair integration assertion without weakening it"}
		repaired, e := p.PlanService.RetryPlanStage(ctx, plan.ID, stage.ID, body)
		if e != nil || repaired.Status != "running" || repaired.ValidationRunID != nil || repaired.Stages[0].ValidationRunID != nil {
			t.Fatal("old Compose evidence retained", e)
		}
		next, e := claimFixtureAssignment(ctx, p, "m10-stage", 1)
		if e != nil || next == nil || next.Author.Validation == nil || next.Author.Validation.RunID != usecase.ID || next.Author.Validation.Status != "failed" {
			t.Fatal("Compose failure feedback missing from repair author", e)
		}
		replay, e := p.PlanService.RetryPlanStage(ctx, plan.ID, stage.ID, body)
		if e != nil || *replay.Stages[0].AuthorRunID != *repaired.Stages[0].AuthorRunID {
			t.Fatal("retry duplicated", e)
		}
		return
	}
	automatic, e := p.PlanService.PlanSummary(ctx, composed.ID)
	if e != nil || automatic == nil || automatic.Status != "queued" || automatic.Stale {
		t.Fatal("automatic summary missing", automatic, e)
	}
	if mode == "create_budget" {
		checkSummaryRetry(t, p, ctx, composed)
		return
	}
	summary, err := p.PlanService.CreatePlanSummary(ctx, composed.ID, composed.Revision, usecase.ID)
	if err != nil || summary.ID != automatic.RunID {
		t.Fatal("create batch summary", err)
	}
	repeat, err := p.PlanService.CreatePlanSummary(ctx, composed.ID, composed.Revision, usecase.ID)
	if err != nil || repeat.ID != summary.ID {
		t.Fatal("duplicate batch summary", err)
	}
	summaryAssignment, err := claimFixtureAssignment(ctx, p, "m10-stage", 1)
	if err != nil || summaryAssignment == nil || summaryAssignment.Author.Batch == nil || len(summaryAssignment.Author.Batch.Modules) != 1 || summaryAssignment.Author.Batch.Modules[0].VersionID != candidate {
		t.Fatal("batch snapshot missing", err)
	}
	if mode == "create_recover" || mode == "create_race" {
		checkRunningSummary(t, p, ctx, composed, summary.ID)
	}
	if mode == "create_image_late" {
		workerHello(t, p, ctx, "m10-stage", "b")
	}
	if mode == "create_late" {
		target := summaryAssignment.Author.Batch.Modules[0]
		if _, err = p.TestcaseService.SaveDraft(ctx, target.TestID, *target.EditingSessionID, target.Revision, m10BundleModule+"\n// edited while summarizing"); err != nil {
			t.Fatal(err)
		}
	}
	if bridge != nil {
		bridge(t, p, summaryAssignment, files)
	} else {
		summaryBody := core.JSONText(author.SummaryOutput{Message: "batch", Description: "synthetic flow and candidate", BackgroundSummary: "synthetic verification only", SuggestedTags: []string{"流程", "整合"}})
		artifact, err = files.Save(summaryAssignment.ID, summaryAssignment.AttemptID, "author.json", strings.NewReader(summaryBody))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.RunService.SaveArtifact(ctx, artifact); err != nil {
			t.Fatal(err)
		}
	}
	if err = p.RunService.Complete(ctx, "m10-stage", summaryAssignment.ID, summaryAssignment.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	view, err := p.PlanService.PlanSummary(ctx, composed.ID)
	if err != nil || view.PublishReady {
		t.Fatal("batch view before reclaim", view, err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "m10-stage", nil); err != nil {
		t.Fatal(err)
	}
	view, err = p.PlanService.PlanSummary(ctx, composed.ID)
	if mode == "create_image_publish" || mode == "create_image_missing" {
		if err != nil || view == nil || !view.PublishReady {
			t.Fatal("summary was never eligible", err)
		}
		digit := "b"
		if mode == "create_image_missing" {
			digit = ""
		}
		workerHello(t, p, ctx, "m10-stage", digit)
		view, err = p.PlanService.PlanSummary(ctx, composed.ID)
	}
	if mode == "create_late" || mode == "create_image_late" || mode == "create_image_publish" || mode == "create_image_missing" {
		if err != nil || view == nil || view.PublishReady || !view.Stale {
			t.Fatal("late summary accepted", view, err)
		}
		_, err = p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID)
		if !errors.Is(err, core.ErrConflict) {
			t.Fatal("unexpected stale summary publication result", err)
		}
		if err = p.DB.QueryRowContext(ctx, "SELECT count(*) FROM test_versions WHERE summary_run_id=$1", summary.ID).Scan(&count); err != nil || count != 0 {
			t.Fatal("partial publication", count, err)
		}
		return
	}
	if err != nil || view.Status != "succeeded" || view.Stale || len(view.Candidates) != 1 || !view.PublishReady {
		t.Fatal("batch view unavailable", err)
	}
	if bridge == nil && strings.Join(view.SuggestedTags, ",") != "流程,整合" {
		t.Fatal("batch summary omitted tag suggestions")
	}
	if mode == "create_stale" {
		target := summaryAssignment.Author.Batch.Modules[0]
		if _, err = p.TestcaseService.SaveDraft(ctx, target.TestID, *target.EditingSessionID, target.Revision, m10BundleModule+"\n// revised"); err != nil {
			t.Fatal(err)
		}
		if _, err = p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID); err == nil {
			t.Fatal("stale candidate published")
		}
		if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM test_versions WHERE id=$1 OR test_id=$2`, candidate, item.ID).Scan(&count); err != nil || count != 0 {
			t.Fatal("partial batch published", err)
		}
		stale, err := p.PlanService.PlanSummary(ctx, composed.ID)
		if err != nil || !stale.Stale || stale.PublishReady {
			t.Fatal("stale batch UI gate", err)
		}
		return
	}
	if mode == "create_atomic_rollback" {
		if _, err = p.DB.ExecContext(ctx, `CREATE FUNCTION reject_usecase_fixture() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.test_id='`+item.ID+`'::uuid THEN RAISE EXCEPTION 'synthetic atomic failure'; END IF;RETURN NEW;END;$$; CREATE TRIGGER reject_usecase_fixture BEFORE INSERT ON test_versions FOR EACH ROW EXECUTE FUNCTION reject_usecase_fixture()`); err != nil {
			t.Fatal(err)
		}
		if _, err = p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID); err == nil {
			t.Fatal("synthetic failure ignored")
		}
		if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM test_versions WHERE id=$1 OR test_id=$2`, candidate, item.ID).Scan(&count); err != nil || count != 0 {
			t.Fatal("candidate insert did not roll back", err)
		}
		return
	}
	if mode == "create_revoked" {
		if _, err = p.DB.ExecContext(ctx, "UPDATE workspaces SET authorization_revision=authorization_revision+1 WHERE id=$1", item.WorkspaceID); err != nil {
			t.Fatal(err)
		}
		if _, err = p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID); err == nil {
			t.Fatal("obsolete authorization accepted")
		}
		return
	}
	if mode == "create_report" {
		checkSummaryPublication(t, p, ctx, composed, summary.ID)
		return
	}
	if mode == "create_missing" {
		p.WithRun(nil)
		if _, e := p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID); !errors.Is(e, core.ErrConflict) {
			t.Fatal("missing report at publication", e)
		}
		p.WithRun(files)
	}
	var concurrent chan publishResult
	if mode == "create_race" {
		concurrent = make(chan publishResult, 1)
		go func() {
			v, e := p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID)
			concurrent <- publishResult{v.UseCaseVersion.ID, e}
		}()
	}
	published, err := p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID)
	if concurrent != nil {
		other := <-concurrent
		if other.err != nil || other.id != published.UseCaseVersion.ID {
			t.Fatal("concurrent publication", other)
		}
	}
	if err != nil || published.UseCaseVersion.HasCustomReport || len(published.ModuleVersions) != 1 || published.ModuleVersions[0].ID != candidate {
		t.Fatal("atomic publish", err)
	}
	if bridge == nil && (strings.Join(published.UseCaseVersion.SuggestedTags, ",") != "流程,整合" || len(published.ModuleVersions[0].SuggestedTags) != 0) {
		t.Fatal("batch tag suggestions were not scoped to the Use Case")
	}
	retry, err := p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, summary.ID)
	if err != nil || retry.UseCaseVersion.ID != published.UseCaseVersion.ID {
		t.Fatal("publish retry duplicated", err)
	}
	if _, err = p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, core.NewID()); err == nil {
		t.Fatal("different publish body accepted")
	}
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM version_dependencies WHERE version_id=$1 AND module_version_id=$2`, published.UseCaseVersion.ID, candidate).Scan(&count); err != nil || count != 1 {
		t.Fatal("atomic fixed dependency absent", err)
	}
	execution, err := p.RunService.CreateRun(ctx, item.ID)
	if err != nil {
		t.Fatal("published bundle execution", err)
	}
	assignment, err := claimFixtureAssignment(ctx, p, "m10-stage", 1)
	if err != nil || assignment == nil || assignment.ID != execution.ID || len(assignment.Files) != 2 || assignment.ScriptOrigin != "ai" {
		t.Fatal("published bundle snapshot missing", err)
	}

}

func TestM10PostgresPlanConfirmDispatchCancel(t *testing.T) {
	p, ctx, item, editing, _ := m10PlanFixture(t)
	config, err := workspacedomain.NormalizeConfig(workspacedomain.WorkspaceConfig{Name: "scope", Purpose: "test", BackgroundSummary: "synthetic", TimeoutMS: 60000, Targets: []workspacedomain.WorkspaceOrigin{{Name: "target", Origin: "https://example.test", Purpose: "test"}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',canonical_config=$2,authorization_revision=1 WHERE id=$1`, item.WorkspaceID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	plan, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []plandomain.PlanStageInput{{ID: "build", Title: "Build", Action: "create", Module: &plandomain.PlannedModule{Slug: "created", ModuleKind: "step", Description: "synthetic"}, Args: map[string]testcase.StageArgument{}}})
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil || confirmed.Status != "running" || confirmed.Stages[0].AuthorRunID == nil {
		t.Fatal("confirm did not dispatch", err)
	}
	repeated, err := p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil || core.StringValue(repeated.Stages[0].AuthorRunID) != *confirmed.Stages[0].AuthorRunID {
		t.Fatal("confirm retry redispatched", err)
	}
	if err = p.Nodes.RegisterManager(ctx, "m10-cancel-stage", 1); err != nil {
		t.Fatal(err)
	}
	a, err := claimFixtureAssignment(ctx, p, "m10-cancel-stage", 1)
	if err != nil || a == nil {
		t.Fatal(err)
	}
	stopped, err := p.PlanService.CancelPlan(ctx, plan.ID, confirmed.Revision)
	if err != nil || stopped.Status != "stopped" {
		t.Fatal("cancel plan", err)
	}
	if err = completeFixtureAssignment(ctx, p, "m10-cancel-stage", a.ID, a.AttemptID, rundomain.Result{Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	run, err := p.RunService.Run(ctx, a.ID)
	if err != nil || run.Status != "cancelled" {
		t.Fatal("late Module result accepted", err)
	}
	if err = p.managerWork().ReleaseSlots(ctx, "m10-cancel-stage", nil); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM plan_module_candidates WHERE plan_id=$1`, plan.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("cancelled Plan advanced", err)
	}
}

func TestPlanStageAuthorReceivesValidatedCandidateContext(t *testing.T) {
	runM10PlanModuleFlow(t, "create_context", nil)
}

func TestComposeFailureAllowsLastStageRepair(t *testing.T) {
	runM10PlanModuleFlow(t, "create_compose_repair", nil)
}

func TestCancelledComposeDoesNotAllowLastStageRepair(t *testing.T) {
	runM10PlanModuleFlow(t, "create_compose_cancel", nil)
}

func TestPlanConfirmThroughPausesAfterValidation(t *testing.T) {
	runM10PlanModuleFlow(t, "create_pause", nil)
}
