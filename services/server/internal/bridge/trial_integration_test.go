//go:build integration

package bridge

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

func trialEnv(t *testing.T) *env {
	e := setup(t, func(c *Config) {
		c.Tasks = ScopedTasks{Inner: stubTasks{}}
		c.Applier = TrialApplier{Inner: &stubApply{}}
	})
	mustExec(t, e.db, `UPDATE execution_policies SET stages=ARRAY['explore','login_check','script_trial','module_trial','usecase_integration','repair','validate','release_run'],
 origins=ARRAY['http://127.0.0.1:9001'],directory='{"mode":"existing","rootId":"qa","relativePath":"shop","access":"read"}'`)
	return e
}
func (e *env) queueStage(ws, stage string) string { return e.queueStageWith(ws, stage, "") }

// queueStageWith extra is merged into author_payload (immutable after insert).
func (e *env) queueStageWith(ws, stage, extra string) string {
	e.t.Helper()
	run := newRun(e.t, e.db, ws)
	if extra != "" {
		mustExec(e.t, e.db, `DELETE FROM runs WHERE id=$1`, run)
		run = core.NewID()
		mustExec(e.t, e.db, `INSERT INTO runs(id,script_snapshot,timeout_ms,kind,workspace_settings,workspace_id,script_origin,author_payload)
VALUES($1,'',60000,'author','{}',$2,'manual',('{"skillId":"workspace-author","skillVersion":"1","repairBaseline":'||$3||'}')::jsonb)`, run, ws, extra)
	}
	pol := e.policy
	if ws == e.ws2 {
		pol = e.policy2
	}
	mustExec(e.t, e.db, `INSERT INTO agent_dispatches(run_id,workspace_id,role,source_id,source_version,source_kind,assignment_revision,execution,stage,instance_id,policy_id,policy_revision,request_digest)
VALUES($1,$2,'qa-author',$3,1,'external',1,'delegated',$6,$4,$5,3,'sha256:'||repeat('a',64))`, run, ws, e.srcID, e.inst.ID, pol, stage)
	return run
}

var hx = func(c string) string { return "sha256:" + strings.Repeat(c, 64) }

func report(stage string, over func(map[string]any)) json.RawMessage {
	r := map[string]any{"schema": 1, "trial": true, "publishable": false, "stage": stage, "environmentHash": "sha256:seed", "scopeRevision": 5, "policyRevision": 3,
		"status": "passed", "counters": map[string]any{"localActions": 6, "planBatches": 1, "platformBrowserToolCalls": 0, "blockedRequests": 0},
		"steps": []any{}, "assertions": []any{map[string]any{"id": "a1", "fingerprint": hx("a"), "status": "passed"}},
		"browser": map[string]any{"name": "chromium", "version": "1", "closed": true}, "startedAt": "2026-12-17T00:00:00Z", "endedAt": "2026-12-17T00:00:01Z"}
	if over != nil {
		over(r)
	}
	b, _ := json.Marshal(r)
	return b
}
func (e *env) submit(l *Lease, id string, out map[string]any) (SubmitResult, error) {
	b, _ := json.Marshal(out)
	return e.svc.Submit(e.ctx, e.inst, l.AttemptID, SubmitRequest{SubmitID: id, LeaseID: l.LeaseID, Generation: 1, Kind: "candidate", Output: b})
}

func TestTrialClaimCarriesFrozenScopeAndClosedStagesAreNotClaimable(t *testing.T) {
	e := trialEnv(t)
	closed := e.queueStage(e.ws, "validate")
	if r := e.claim("claim-closed-1"); r.Lease != nil {
		t.Fatal("an author run in the validate stage must not be claimed")
	}
	if runStatus(t, e.db, closed) != "queued" {
		t.Fatal("run changed")
	}
	// AA-11 opens validate and release_run (formal evidence). An author Run can occupy neither stage.
	if el, _ := e.service.Eligibility(e.ctx, e.ws, e.inst.ID, "release_run"); !el.Eligible || hasReason(el.Reasons, agentaccess.ReasonStageNotOpen) {
		t.Fatalf("release_run: %+v", el)
	}
	if _, err := e.db.Exec(`UPDATE agent_dispatches SET stage='release_run' WHERE run_id=$1`, closed); err != nil {
		t.Fatal(err)
	}
	if r := e.claim("claim-closed-2"); r.Lease != nil || runStatus(t, e.db, closed) != "queued" {
		t.Fatal("an author run in the release_run stage must not be claimed")
	}
	if el, _ := e.service.Eligibility(e.ctx, e.ws, e.inst.ID, "validate"); !el.Eligible {
		t.Fatalf("validate: %+v", el)
	}
	if el, _ := e.service.Eligibility(e.ctx, e.ws, e.inst.ID, "script_trial"); !el.Eligible {
		t.Fatalf("open stage must be eligible: %+v", el)
	}
	e.queueStage(e.ws2, "script_trial")
	c := e.claim("claim-scope-1")
	var task struct {
		Scope struct {
			Stage          string   `json:"stage"`
			Origins        []string `json:"origins"`
			ScopeRevision  int64    `json:"scopeRevision"`
			PolicyRevision int64    `json:"policyRevision"`
			Directory      struct{ Mode, RootID, RelativePath, Access string }
		} `json:"executionScope"`
	}
	if err := json.Unmarshal(c.Task, &task); err != nil || task.Scope.Stage != "script_trial" || task.Scope.ScopeRevision != 5 || task.Scope.PolicyRevision != 3 ||
		len(task.Scope.Origins) != 1 || task.Scope.Origins[0] != "http://127.0.0.1:9001" || task.Scope.Directory.RootID != "qa" {
		t.Fatalf("%s %v", c.Task, err)
	}
}

func TestTrialSubmitIsRecordedAsTrialAndNeverAsPublishable(t *testing.T) {
	e := trialEnv(t)
	e.queueStage(e.ws, "script_trial")
	l := e.claim("claim-sub-t1").Lease
	bad := map[string]func() map[string]any{
		"publishable true": func() map[string]any {
			return map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", func(r map[string]any) { r["publishable"] = true }))}
		},
		"not marked trial": func() map[string]any {
			return map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", func(r map[string]any) { r["trial"] = false }))}
		},
		"other stage": func() map[string]any {
			return map[string]any{"message": "m", "trial": json.RawMessage(report("validate", nil))}
		},
		"unknown field": func() map[string]any {
			return map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", func(r map[string]any) { r["proof"] = "x" }))}
		},
		"publishable at top": func() map[string]any {
			return map[string]any{"message": "m", "publishable": true, "trial": json.RawMessage(report("script_trial", nil))}
		},
		"evidence at top": func() map[string]any {
			return map[string]any{"message": "m", "evidence": map[string]any{}, "trial": json.RawMessage(report("script_trial", nil))}
		},
		"negative counter": func() map[string]any {
			return map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", func(r map[string]any) { r["counters"].(map[string]any)["localActions"] = -1 }))}
		},
		"duplicate assertion": func() map[string]any {
			return map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", func(r map[string]any) { a := r["assertions"].([]any); r["assertions"] = append(a, a[0]) }))}
		},
		"repair outside repair": func() map[string]any {
			return map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", func(r map[string]any) {
				r["repair"] = map[string]any{"baselineDigest": hx("b"), "before": 1, "after": 1, "lowered": false}
			}))}
		},
	}
	n := 0
	for name, f := range bad {
		n++
		_, err := e.submit(l, fmt.Sprintf("sub-bad-%d", n), f())
		if err == nil || (code(err) != "evidence_invalid" && code(err) != "invalid_request") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if st, _ := attemptState(t, e.db, l.AttemptID); st == "closed" {
		t.Fatal("refused submits must not close the attempt")
	}
	// scope changed under the run: the old result is stale
	mustExec(t, e.db, `UPDATE execution_policies SET scope_revision=6 WHERE workspace_id=$1`, e.ws)
	_, err := e.submit(l, "sub-stale-1", map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", nil))})
	wantCode(t, err, "lease_stale")
	mustExec(t, e.db, `UPDATE execution_policies SET scope_revision=5 WHERE workspace_id=$1`, e.ws)
	r, err := e.submit(l, "sub-ok-t1", map[string]any{"message": "m", "trial": json.RawMessage(report("script_trial", func(r map[string]any) { r["counters"].(map[string]any)["platformBrowserToolCalls"] = 0 }))})
	if err != nil || r.State != "accepted" {
		t.Fatalf("%+v %v", r, err)
	}
	var detail []byte
	if err := e.db.QueryRow(`SELECT detail FROM agent_audit WHERE action='bridge.trial_result' AND target_id=$1`, l.AttemptID).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	_ = json.Unmarshal(detail, &d)
	if d["publishable"] != false || d["localActions"].(float64) != 6 || d["platformBrowserToolCalls"].(float64) != 0 || d["stage"] != "script_trial" {
		t.Fatalf("%s", detail)
	}
	// formal evidence stays closed for every stage
	_, err = e.svc.Submit(e.ctx, e.inst, l.AttemptID, SubmitRequest{SubmitID: "sub-ev-t1", LeaseID: l.LeaseID, Generation: 1, Kind: "evidence", Evidence: json.RawMessage(`{}`)})
	if err == nil {
		t.Fatal("evidence must not be accepted")
	}
}

func TestTrialWithoutReportIsStillOnlyATrial(t *testing.T) {
	e := trialEnv(t)
	e.queueStage(e.ws, "explore")
	l := e.claim("claim-nr-1").Lease
	if _, err := e.submit(l, "sub-nr-1", map[string]any{"message": "m"}); err != nil {
		t.Fatal(err)
	}
	var detail []byte
	if err := e.db.QueryRow(`SELECT detail FROM agent_audit WHERE action='bridge.trial_result' AND target_id=$1`, l.AttemptID).Scan(&detail); err != nil || !strings.Contains(string(detail), `"report": "absent"`) && !strings.Contains(string(detail), `"report":"absent"`) {
		t.Fatalf("%s %v", detail, err)
	}
}

func TestRepairCannotLowerAssertions(t *testing.T) {
	e := trialEnv(t)
	base := []BaselineAssertion{{ID: "a1", Fingerprint: hx("a")}, {ID: "a2", Fingerprint: hx("b")}}
	raw, _ := json.Marshal(base)
	e.queueStageWith(e.ws, "repair", string(raw))
	c := e.claim("claim-rep-1")
	var task struct {
		Scope struct {
			Baseline []BaselineAssertion `json:"baseline"`
			Digest   string              `json:"baselineDigest"`
		} `json:"executionScope"`
	}
	if err := json.Unmarshal(c.Task, &task); err != nil || len(task.Scope.Baseline) != 2 || task.Scope.Digest != BaselineDigest(base) {
		t.Fatalf("%s %v", c.Task, err)
	}
	l := c.Lease
	ok := func(r map[string]any) {
		r["assertions"] = []any{map[string]any{"id": "a1", "fingerprint": hx("a"), "status": "passed"}, map[string]any{"id": "a2", "fingerprint": hx("b"), "status": "passed"}}
		r["repair"] = map[string]any{"baselineDigest": BaselineDigest(base), "before": 2, "after": 2, "lowered": false}
	}
	cases := map[string]func(map[string]any){
		"no repair block": func(r map[string]any) { ok(r); delete(r, "repair") },
		"flag lowered":    func(r map[string]any) { ok(r); r["repair"].(map[string]any)["lowered"] = true },
		"wrong digest":    func(r map[string]any) { ok(r); r["repair"].(map[string]any)["baselineDigest"] = hx("e") },
		"fewer assertions": func(r map[string]any) {
			ok(r)
			r["assertions"] = r["assertions"].([]any)[:1]
			r["repair"].(map[string]any)["after"] = 1
		},
		"loosened fingerprint": func(r map[string]any) { ok(r); r["assertions"].([]any)[1].(map[string]any)["fingerprint"] = hx("c") },
		"renamed id":           func(r map[string]any) { ok(r); r["assertions"].([]any)[1].(map[string]any)["id"] = "a9" },
	}
	n := 0
	for name, f := range cases {
		n++
		_, err := e.submit(l, fmt.Sprintf("sub-rep-bad-%d", n), map[string]any{"message": "m", "trial": json.RawMessage(report("repair", f))})
		if code(err) != "evidence_invalid" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// adding an assertion is fine
	_, err := e.submit(l, "sub-rep-ok", map[string]any{"message": "m", "trial": json.RawMessage(report("repair", func(r map[string]any) {
		ok(r)
		r["assertions"] = append(r["assertions"].([]any), map[string]any{"id": "a3", "fingerprint": hx("d"), "status": "passed"})
		r["repair"].(map[string]any)["after"] = 3
	}))})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRepairWithoutBaselineFailsClosed(t *testing.T) {
	e := trialEnv(t)
	e.queueStage(e.ws, "repair")
	l := e.claim("claim-rep-nb").Lease
	_, err := e.submit(l, "sub-nb-1", map[string]any{"message": "m", "trial": json.RawMessage(report("repair", func(r map[string]any) {
		r["repair"] = map[string]any{"baselineDigest": BaselineDigest(nil), "before": 0, "after": 1, "lowered": false}
	}))})
	wantCode(t, err, "evidence_invalid")
}

func TestNoImplicitReassignment(t *testing.T) {
	e := trialEnv(t)
	run := e.queueStage(e.ws, "script_trial")
	other, ocred := e.pair(1)
	_ = ocred
	mustExec(t, e.db, `INSERT INTO execution_policies(id,workspace_id,instance_id,revision,stages,scope_revision) VALUES($1,$2,$3,3,ARRAY['script_trial'],5)`, core.NewID(), e.ws, other.ID)
	if err := agentaccess.TestSeedValidProbe(e.ctx, e.db, e.ws, other.ID); err != nil {
		t.Fatal(err)
	}
	if r, err := e.svc.Claim(e.ctx, other, ClaimRequest{RequestID: "claim-other-1", AvailableSlots: 1}); err != nil || r.Lease != nil {
		t.Fatalf("another eligible instance must not take the run: %+v %v", r, err)
	}
	// the bound instance loses eligibility (scope change => its probe is void): the run waits, it is not rerouted
	mustExec(t, e.db, `UPDATE execution_policies SET scope_revision=scope_revision+1 WHERE workspace_id=$1 AND instance_id=$2`, e.ws, e.inst.ID)
	if r := e.claim("claim-void-1"); r.Lease != nil {
		t.Fatal("void probe: must not claim")
	}
	if r, err := e.svc.Claim(e.ctx, other, ClaimRequest{RequestID: "claim-other-2", AvailableSlots: 1}); err != nil || r.Lease != nil {
		t.Fatalf("%+v %v", r, err)
	}
	var exec, inst, status string
	e.db.QueryRow(`SELECT d.execution,d.instance_id,r.status FROM agent_dispatches d JOIN runs r ON r.id=d.run_id WHERE d.run_id=$1`, run).Scan(&exec, &inst, &status)
	if exec != "delegated" || inst != e.inst.ID || status != "queued" {
		t.Fatalf("%s %s %s", exec, inst, status)
	}
}

func TestRevokingTheStageStopsEveryTrialStage(t *testing.T) {
	for _, st := range agentaccess.TrialStages {
		t.Run(string(st), func(t *testing.T) {
			e := trialEnv(t)
			e.queueStage(e.ws, string(st))
			l := e.claim("claim-rv-" + string(st)).Lease
			if _, err := e.svc.Tool(e.ctx, e.inst, l.AttemptID, ToolRequest{LeaseID: l.LeaseID, Generation: 1, CallID: "call-ok-1", Tool: "read_draft", Arguments: json.RawMessage(`{}`)}); err != nil {
				t.Fatal(err)
			}
			mustExec(t, e.db, `UPDATE execution_policies SET stages=array_remove(stages,$2) WHERE workspace_id=$1`, e.ws, string(st))
			_, err := e.svc.Tool(e.ctx, e.inst, l.AttemptID, ToolRequest{LeaseID: l.LeaseID, Generation: 1, CallID: "call-rv-1", Tool: "read_draft", Arguments: json.RawMessage(`{}`)})
			wantCode(t, err, "grant_revoked")
			hb, err := e.svc.Heartbeat(e.ctx, e.inst, l.AttemptID, HeartbeatRequest{LeaseID: l.LeaseID, Generation: 1})
			if err != nil || !hb.CancelRequested {
				t.Fatalf("%+v %v", hb, err)
			}
			_, err = e.submit(l, "sub-rv-1", map[string]any{"message": "m"})
			wantCode(t, err, "lease_stale")
			rel, err := e.svc.Release(e.ctx, e.inst, l.AttemptID, ReleaseRequest{LeaseID: l.LeaseID, Generation: 1, Stopped: true, Cleanup: "clean"})
			if err != nil || rel.Outcome != "cancelled" {
				t.Fatalf("%+v %v", rel, err)
			}
		})
	}
}

func hasReason(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
