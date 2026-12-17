//go:build integration

package assembly

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// pubFlow is the real human path: an editing session with a draft, a delegated formal validation, the
// acceptance summary through the same Bridge, and the publish transaction.
type pubFlow struct {
	*evEnv
	test    testcase.Test
	session testcase.EditingSession
	draft   testcase.Draft
}

func newPubFlow(t *testing.T, recheck bool) *pubFlow {
	t.Helper()
	e := newEvEnv(t, recheck)
	p := e.f.p
	must(t, p.DB, `UPDATE execution_policies SET stages=(SELECT array_agg(DISTINCT s) FROM unnest(stages||ARRAY['usecase_integration','release_run']) s) WHERE workspace_id=$1`, e.f.ws.ID)
	test, err := p.TestcaseService.CreateTest(e.ctx, e.f.ws.ID, "publish flow", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, _, err := p.TestcaseService.StartEditingSession(e.ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	d, err := p.TestcaseService.SaveDraft(e.ctx, test.ID, sess.ID, sess.Draft.Revision, evScript)
	if err != nil {
		t.Fatal(err)
	}
	e.testID = test.ID
	return &pubFlow{evEnv: e, test: test, session: sess, draft: d}
}

// validate queues the formal validation through the real draft path and returns the run id.
func (f *pubFlow) validate() string {
	f.t.Helper()
	r, err := (testcaseHTTP{f.f.p.TestcaseService}).ValidateDraft(f.ctx, f.test.ID, f.session.ID, f.draft.Revision)
	if err != nil {
		f.t.Fatal(err)
	}
	var exec string
	if err = f.f.p.DB.QueryRowContext(f.ctx, `SELECT execution FROM agent_dispatches WHERE run_id=$1`, r.ID).Scan(&exec); err != nil || exec != "delegated" {
		f.t.Fatalf("the draft validation must be delegated: %q %v", exec, err)
	}
	return r.ID
}

// summarize runs the acceptance summary author through the Bridge and returns its run id.
func (f *pubFlow) summarize(validation string) string {
	f.t.Helper()
	sum, err := f.f.p.AuthorService.CreateSummary(f.ctx, f.test.ID, f.session.ID, f.draft.Revision, validation)
	if err != nil {
		f.t.Fatalf("summary: %v", err)
	}
	cl, err := f.f.svc.Claim(f.ctx, f.in, bridge.ClaimRequest{RequestID: "claim-sum-" + core.NewID()[:8], AvailableSlots: 1})
	if err != nil || cl.Lease == nil || cl.Lease.RunID != sum.ID {
		f.t.Fatalf("summary claim: %+v %v", cl, err)
	}
	out := json.RawMessage(`{"message":"請確認","description":"Purpose; prerequisites; steps; assertions; limitations","backgroundSummary":"Non-secret context"}`)
	res, err := f.f.svc.Submit(f.ctx, f.in, cl.Lease.AttemptID, bridge.SubmitRequest{SubmitID: "sum-" + core.NewID()[:8], LeaseID: cl.Lease.LeaseID, Generation: cl.Lease.Generation, Kind: "candidate", Output: out})
	if err != nil || res.State != "accepted" {
		f.t.Fatalf("summary submit: %+v %v", res, err)
	}
	return sum.ID
}

func (f *pubFlow) publish(summary string) error {
	_, err := f.f.p.TestcaseService.Publish(f.ctx, f.test.ID, f.session.ID, f.draft.Revision, summary, true)
	return err
}

// summaryRefused asserts that the acceptance summary (which re-reads the publication proof) and the publish
// transaction both refuse, and returns nothing published.
func (f *pubFlow) refused(why string, run string) {
	f.t.Helper()
	if _, err := f.f.p.AuthorService.CreateSummary(f.ctx, f.test.ID, f.session.ID, f.draft.Revision, run); !errors.Is(err, core.ErrConflict) {
		f.t.Fatalf("%s: the summary must not be created: %v", why, err)
	}
	if err := f.publish(core.NewID()); err == nil {
		f.t.Fatalf("%s: publish must be refused", why)
	}
	var versions int
	f.f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM test_versions WHERE test_id=$1`, f.test.ID).Scan(&versions)
	if versions != 0 {
		f.t.Fatalf("%s: a version was published", why)
	}
}

func TestHumanPublishAfterAcceptedDelegatedEvidence(t *testing.T) {
	f := newPubFlow(t, false)
	run := f.validate()
	j := f.claim()
	if st, reason, rs := f.verdict(j, f.good(j)); st != "accepted" || reason != "" || rs != "succeeded" {
		t.Fatalf("%s %s %s", st, reason, rs)
	}
	sum := f.summarize(run)
	version, err := f.f.p.TestcaseService.Publish(f.ctx, f.test.ID, f.session.ID, f.draft.Revision, sum, true)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	var validations int
	f.f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM runs WHERE test_id=$1 AND kind='validation'`, f.test.ID).Scan(&validations)
	if validations != 1 || version.ID == "" {
		t.Fatalf("accepted evidence means no second test: %d", validations)
	}
	if again, err := f.f.p.TestcaseService.Publish(f.ctx, f.test.ID, f.session.ID, f.draft.Revision, sum, true); err != nil || again.ID != version.ID {
		t.Fatalf("confirmation must be idempotent: %v", err)
	}

	// after the human confirmation the published version runs on the Agent (release_run), through the same evidence path
	rel, err := f.f.p.RunService.CreateRun(f.ctx, f.test.ID)
	if err != nil {
		t.Fatal(err)
	}
	var exec, stage string
	if err = f.f.p.DB.QueryRowContext(f.ctx, `SELECT execution,stage FROM agent_dispatches WHERE run_id=$1`, rel.ID).Scan(&exec, &stage); err != nil || exec != "delegated" || stage != "release_run" {
		t.Fatalf("the published run must be delegated at release_run: %q %q %v", exec, stage, err)
	}
	if a, err := claimFixtureAssignment(f.ctx, f.f.p, "mgr-x", 1); err == nil && a != nil {
		t.Fatal("a Manager must never claim a delegated run")
	}
	rj := f.claim()
	if rj.run != rel.ID {
		t.Fatalf("claimed %s want %s", rj.run, rel.ID)
	}
	d := f.good(rj)
	d["stage"] = "release_run"
	if st, reason, rs := f.verdict(rj, d); st != "accepted" || reason != "" || rs != "succeeded" {
		t.Fatalf("release run: %s %s %s", st, reason, rs)
	}
	var stored string
	f.f.p.DB.QueryRowContext(f.ctx, `SELECT stage FROM execution_evidence WHERE run_id=$1`, rel.ID).Scan(&stored)
	if stored != "release_run" {
		t.Fatal(stored)
	}
	// a validate-stage document cannot stand in for a release_run result
	rel2, err := f.f.p.RunService.CreateRun(f.ctx, f.test.ID)
	if err != nil {
		t.Fatal(err)
	}
	r2 := f.claim()
	if r2.run != rel2.ID {
		t.Fatal("second release run not claimed")
	}
	if st, reason, _ := f.verdict(r2, f.good(r2)); st != "rejected" || reason != "stage_mismatch" {
		t.Fatalf("%s %s", st, reason)
	}
	view, err := f.f.p.RunService.EvidenceView(f.ctx, rel.ID)
	if err != nil || !view.Delegated || view.Evidence == nil || view.Evidence.Status != "accepted" {
		t.Fatalf("%+v %v", view, err)
	}
}

func TestHumanPublishRefusedWithoutAcceptedEvidence(t *testing.T) {
	t.Run("text claim and candidate never count", func(t *testing.T) {
		f := newPubFlow(t, false)
		run := f.validate()
		j := f.claim()
		out := json.RawMessage(`{"message":"all tests passed","validated":true,"proof":{"status":"passed"}}`)
		if _, err := f.f.svc.Submit(f.ctx, f.in, j.attempt, bridge.SubmitRequest{SubmitID: "text-1", LeaseID: j.lease, Generation: 1, Kind: "candidate", Output: out}); err == nil {
			t.Fatal("a candidate at the validate stage must be refused")
		}
		f.refused("text claim", run)
	})
	t.Run("cancelled before the result", func(t *testing.T) {
		f := newPubFlow(t, false)
		run := f.validate()
		j := f.claim()
		d := f.good(j)
		if _, err := f.f.p.RunService.Cancel(f.ctx, run); err != nil {
			t.Fatal(err)
		}
		if _, err := f.submit(j, "late-1", d); err == nil {
			if f.runStatus(run) == "succeeded" {
				t.Fatal("a cancelled run must not succeed")
			}
		}
		f.refused("cancelled", run)
	})
	t.Run("expired lease", func(t *testing.T) {
		f := newPubFlow(t, false)
		run := f.validate()
		j := f.claim()
		d := f.good(j)
		f.sql(`UPDATE dispatch_attempts SET deadline_at=now()-interval '1 minute',lease_expires_at=now()-interval '1 minute' WHERE attempt_id=$1`, j.attempt)
		if res, err := f.submit(j, "late-2", d); err == nil && res.EvidenceStatus == "accepted" {
			t.Fatal("an expired lease must not produce accepted evidence")
		}
		f.refused("expired", run)
	})
	t.Run("a different revision never counts", func(t *testing.T) {
		f := newPubFlow(t, false)
		run := f.validate()
		j := f.claim()
		if st, _, _ := f.verdict(j, f.good(j)); st != "accepted" {
			t.Fatal(st)
		}
		// the human edits the draft after the evidence was accepted: the new revision has no proof of its own
		changed, err := f.f.p.TestcaseService.SaveDraft(f.ctx, f.test.ID, f.session.ID, f.draft.Revision, evScript+" ")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.f.p.AuthorService.CreateSummary(f.ctx, f.test.ID, f.session.ID, changed.Revision, run); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("old evidence for a new revision: %v", err)
		}
		if _, err = f.f.p.TestcaseService.Publish(f.ctx, f.test.ID, f.session.ID, changed.Revision, core.NewID(), true); err == nil {
			t.Fatal("publish must be refused for a revision without its own evidence")
		}
	})
	t.Run("rejected evidence keeps the record and blocks publication", func(t *testing.T) {
		f := newPubFlow(t, false)
		run := f.validate()
		j := f.claim()
		d := f.good(j)
		d["tests"].([]any)[0].(map[string]any)["assertions"].([]any)[0].(map[string]any)["status"] = "skipped"
		if st, reason, _ := f.verdict(j, d); st != "rejected" || reason == "" {
			t.Fatalf("%s %s", st, reason)
		}
		f.refused("skipped assertion", run)
	})
}

func TestHumanPublishNeedsManagedRecheckWhenRequired(t *testing.T) {
	f := newPubFlow(t, true)
	run := f.validate()
	j := f.claim()
	if st, reason, _ := f.verdict(j, f.good(j)); st != "requires_recheck" || reason != "managed_recheck_required" {
		t.Fatalf("%s %s", st, reason)
	}
	var recheck string
	f.f.p.DB.QueryRowContext(f.ctx, `SELECT recheck_run_id FROM execution_evidence WHERE run_id=$1`, run).Scan(&recheck)
	f.refused("recheck queued (the managed Worker unreachable)", run)
	f.sql(`UPDATE runs SET status='failed' WHERE id=$1`, recheck)
	f.refused("recheck failed", run)
	// the managed recheck passes: same bundle, report saved
	f.sql(`INSERT INTO managers(id,worker_revision) VALUES('mgr-pub',NULL)`)
	att := core.NewID()
	f.sql(`UPDATE runs SET status='succeeded',manager_id='mgr-pub',attempt_id=$2,slot_released=true WHERE id=$1`, recheck, att)
	saved, err := f.files.Save(recheck, att, "report.html", strings.NewReader("<html>recheck</html>"))
	if err != nil {
		t.Fatal(err)
	}
	f.sql(`INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256) VALUES($1,'report.html',$2,$3,$4,$5)`, recheck, att, saved.StorageKey, saved.Size, saved.SHA256)
	sum := f.summarize(run)
	if err := f.publish(sum); err != nil {
		t.Fatalf("a passing managed recheck must allow the human publication: %v", err)
	}
}

// A Plan batch (Use Case from reused Modules) whose formal validation ran on the Agent: the delegated result
// advances the Plan by itself, a failed one stops it, and PublishPlan accepts only accepted evidence.
func newPlanFlow(t *testing.T, recheck bool) (*evEnv, *plandomain.Plan, testcase.Test, testcase.EditingSession) {
	t.Helper()
	p, ctx, item, editing, stage := m10PlanFixture(t)
	w, err := p.WorkspaceService.Workspace(ctx, item.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	config, err := workspacedomain.NormalizeConfig(workspacedomain.WorkspaceConfig{Name: "scope", Purpose: "test", BackgroundSummary: "synthetic", TimeoutMS: 60000, Targets: []workspacedomain.WorkspaceOrigin{{Name: "target", Origin: "https://example.test", Purpose: "test"}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	must(t, p.DB, `UPDATE workspaces SET lifecycle='active',canonical_config=$2,authorization_revision=1 WHERE id=$1`, item.WorkspaceID, core.JSONText(config))
	f := bridgeFlowOn(t, p, ctx, w)
	e := newEvEnvOn(t, f, recheck)
	must(t, p.DB, `UPDATE execution_policies SET stages=(SELECT array_agg(DISTINCT s) FROM unnest(stages||ARRAY['usecase_integration','release_run']) s) WHERE workspace_id=$1`, item.WorkspaceID)
	if _, err = p.TestcaseService.DiscardEditingSession(ctx, item.ID, editing.ID, editing.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	editing, _, err = p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []plandomain.PlanStageInput{stage})
	if err != nil {
		t.Fatal(err)
	}
	e.testID = item.ID
	return e, plan, item, editing
}

func TestPlanBatchUseCaseGateAfterDelegatedEvidence(t *testing.T) {
	e, plan, _, _ := newPlanFlow(t, false)
	p, ctx := e.f.p, e.ctx
	composed, err := p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil || composed.Status != "composed" || composed.ValidationRunID == nil {
		t.Fatalf("compose: %+v %v", composed, err)
	}
	run := *composed.ValidationRunID
	var exec string
	if err = p.DB.QueryRowContext(ctx, `SELECT execution FROM agent_dispatches WHERE run_id=$1`, run).Scan(&exec); err != nil || exec != "delegated" {
		t.Fatalf("the Use Case validation must be delegated: %q %v", exec, err)
	}
	j := e.claim()
	// this composed script keeps its assertions inside the Module, so Whippet cannot fix them from the source:
	// the Agent's result is real evidence but the batch needs the managed recheck before it can be published
	if st, reason, rs := e.verdict(j, e.good(j)); st != "requires_recheck" || reason != "not_independently_comparable" || rs != "succeeded" {
		t.Fatalf("%s %s %s", st, reason, rs)
	}
	if auto, _ := p.PlanService.PlanSummary(ctx, composed.ID); auto != nil && auto.PublishReady {
		t.Fatal("the batch must not be publish-ready while the recheck is pending")
	}
	if _, err = p.PlanService.PublishPlan(ctx, composed.ID, composed.Revision, core.NewID()); err == nil {
		t.Fatal("publish must be refused while the recheck is pending")
	}
	e.passRecheck(run)
	// the Use Case half of the batch now passes the same publication gate a human publication uses; the reused
	// Module versions of this fixture have no validation Run of their own, so the batch itself stays a documented gap
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	d, err := testcase.ReadDraftState(ctx, tx, e.testID)
	if err != nil {
		t.Fatal(err)
	}
	if ev, hash, err := p.PlanService.BatchEvidence(ctx, tx, d); err != nil || hash == "" || ev.RunID == "" || ev.Status != "succeeded" {
		t.Fatalf("a passed managed recheck must let the Use Case through the gate: %+v %v", ev, err)
	}
}

func TestPlanBatchStopsOrWaitsWithoutAcceptedDelegatedEvidence(t *testing.T) {
	t.Run("failed evidence stops the Plan", func(t *testing.T) {
		e, plan, item, session := newPlanFlow(t, false)
		composed, err := e.f.p.PlanService.ConfirmPlan(e.ctx, plan.ID, plan.Revision)
		if err != nil {
			t.Fatal(err)
		}
		j := e.claim()
		d := e.good(j)
		d["status"] = "failed"
		d["tests"].([]any)[0].(map[string]any)["status"] = "failed"
		d["tests"].([]any)[0].(map[string]any)["assertions"].([]any)[0].(map[string]any)["status"] = "failed"
		// the attached report must tell the same story
		if st, _, _ := e.verdict(j, d); st == "accepted" || st == "requires_recheck" {
			t.Fatal("inconsistent evidence accepted")
		}
		stopped, err := e.f.p.PlanService.Plan(e.ctx, item.ID, session.ID)
		if err != nil || stopped.Status != "stopped" || stopped.ID != composed.ID {
			t.Fatalf("a failed delegated validation must stop the Plan: %+v %v", stopped, err)
		}
		if _, err = e.f.p.PlanService.PublishPlan(e.ctx, composed.ID, composed.Revision, core.NewID()); err == nil {
			t.Fatal("a stopped Plan must not publish")
		}
	})
	t.Run("recheck required and pending refuses the batch", func(t *testing.T) {
		e, plan, _, _ := newPlanFlow(t, true)
		composed, err := e.f.p.PlanService.ConfirmPlan(e.ctx, plan.ID, plan.Revision)
		if err != nil {
			t.Fatal(err)
		}
		j := e.claim()
		if st, reason, _ := e.verdict(j, e.good(j)); st != "requires_recheck" {
			t.Fatalf("%s %s", st, reason)
		}
		auto, _ := e.f.p.PlanService.PlanSummary(e.ctx, composed.ID)
		if auto != nil && auto.PublishReady {
			t.Fatal("a batch waiting for its managed recheck must not be publish-ready")
		}
		if _, err = e.f.p.PlanService.PublishPlan(e.ctx, composed.ID, composed.Revision, core.NewID()); err == nil {
			t.Fatal("publish must be refused while the recheck is pending")
		}
	})
}
