//go:build integration

package assembly

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// AA-11 T12/T13 against real PostgreSQL: the bridge Service, evidence acceptor, artifact quarantine and the
// publication gate run for real. The Bridge's executor is not involved here; evidence documents are built by
// the test the way the collector builds them (the collector itself is tested against real Chromium in TS).

const evScript = `{"steps":[{"op":"goto","path":"/"},{"op":"expectVisible","id":"total","selector":"#t"},{"op":"expectText","id":"title","selector":"h1","text":"x"}]}`

type evEnv struct {
	t        *testing.T
	f        *bridgeFlow
	ctx      context.Context
	in       bridge.Instance
	cred     string
	files    *rundomain.LocalArtifacts
	settings *workspacedomain.WorkspaceSettings
	testID   string
	script   string
	hash     string
	seq      int
}

func newEvEnv(t *testing.T, recheck bool) *evEnv {
	t.Helper()
	return newEvEnvOn(t, newBridgeFlow(t), recheck)
}

func newEvEnvOn(t *testing.T, f *bridgeFlow, recheck bool) *evEnv {
	t.Helper()
	files, err := rundomain.NewLocalArtifacts(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.p.WithRun(files)
	f.svc = f.p.bridgeService()
	in, cred := f.pairBridge(t)
	must(t, f.p.DB, `UPDATE execution_policies SET environment_hash='sha256:seed',scope_revision=5,account_revision=2,require_managed_recheck=$3 WHERE workspace_id=$1 AND instance_id=$2`, f.ws.ID, in.ID, recheck)
	// the seeded probe was written for scope revision 0; reseed it for the revision now in force
	must(t, f.p.DB, `DELETE FROM execution_probes`)
	if err := agentaccess.TestSeedValidProbe(f.ctx, f.p.DB, f.ws.ID, in.ID); err != nil {
		t.Fatal(err)
	}
	e := &evEnv{t: t, f: f, ctx: f.ctx, in: in, cred: cred, files: files, script: evScript, hash: core.ScriptHash(evScript),
		settings: &workspacedomain.WorkspaceSettings{Revision: 1, Sites: []workspacedomain.WorkspaceSite{}, TimeoutMS: 60000}}
	e.testID = core.NewID()
	must(t, f.p.DB, `INSERT INTO tests(id,workspace_id,name) VALUES($1,$2,'t')`, e.testID, f.ws.ID)
	if _, err := f.svc.CheckIn(e.ctx, in, bridge.CheckInRequest{InstanceID: in.ID, Version: "0.1.0", EnvironmentHash: "sha256:seed", Skills: []string{}, Browsers: []string{"chromium"}, Capacity: 1}); err != nil {
		t.Fatal(err)
	}
	return e
}

func must(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func nowMinus(sec int) string {
	return time.Now().UTC().Add(-time.Duration(sec) * time.Second).Format(time.RFC3339)
}

func (e *evEnv) sql(q string, args ...any) {
	e.t.Helper()
	if _, err := e.f.p.DB.ExecContext(e.ctx, q, args...); err != nil {
		e.t.Fatal(err)
	}
}

// issue seals a new validation run for revision rev and returns its id.
func (e *evEnv) issue(rev int) string {
	e.t.Helper()
	id := core.NewID()
	e.sql(`INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,script_origin) VALUES($1,$2,$3,$4,60000,$5,'ai') ON CONFLICT DO NOTHING`, e.testID, rev, e.script, e.hash, workspacedomain.SettingsJSON(e.settings))
	e.sql(`INSERT INTO runs(id,test_id,kind,draft_revision,script_snapshot,script_hash,timeout_ms,workspace_settings,workspace_id,script_origin)
 VALUES($1,$2,'validation',$3,$4,$5,60000,$6,$7,'ai')`, id, e.testID, rev, e.script, e.hash, workspacedomain.SettingsJSON(e.settings), e.f.ws.ID)
	tx, err := e.f.p.DB.BeginTx(e.ctx, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if err = (rundomain.DelegatedValidation{Router: e.f.p.AgentRouter}).Issue(e.ctx, tx, id, e.in.ID); err != nil {
		tx.Rollback()
		e.t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		e.t.Fatal(err)
	}
	return id
}

type evJob struct {
	run, attempt, lease, challenge string
	revision                       int
	expected                       []rundomain.ExpectedTest
	bundle, script                 string
}

func (e *evEnv) claim() evJob {
	e.t.Helper()
	e.seq++
	cl, err := e.f.svc.Claim(e.ctx, e.in, bridge.ClaimRequest{RequestID: "claim-ev-" + string(rune('a'+e.seq)) + core.NewID()[:8], AvailableSlots: 1})
	if err != nil || cl.Lease == nil {
		e.t.Fatalf("claim: %+v %v", cl, err)
	}
	var task struct {
		Kind, Challenge, ScriptKind string
		Revision                    int
		ExpectedTests               []rundomain.ExpectedTest
		Independent                 bool
		BundleHash, ScriptHash      string
		Script                      string
	}
	if err = json.Unmarshal(cl.Task, &task); err != nil || task.Kind != "validation" || task.Challenge == "" || cl.Lease.Challenge != task.Challenge || (cl.Lease.Stage != "validate" && cl.Lease.Stage != "release_run") {
		e.t.Fatalf("task %s %v", cl.Task, err)
	}
	return evJob{run: cl.Lease.RunID, attempt: cl.Lease.AttemptID, lease: cl.Lease.LeaseID, challenge: task.Challenge, revision: task.Revision,
		expected: task.ExpectedTests, bundle: task.BundleHash, script: task.ScriptHash}
}

func sha(b []byte) string { s := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(s[:]) }

type evDoc map[string]any

func (e *evEnv) doc(j evJob) evDoc {
	// Every test and required assertion Whippet froze for the job, all passed.
	tests := []any{}
	if len(j.expected) == 0 {
		// a script Whippet cannot compare on its own: the Agent reports the tests Playwright really ran
		j.expected = []rundomain.ExpectedTest{{ID: "t1", Assertions: []string{"a1"}}}
	}
	for _, t := range j.expected {
		as := []any{}
		for _, a := range t.Assertions {
			as = append(as, map[string]any{"id": a, "status": "passed"})
		}
		tests = append(tests, map[string]any{"id": t.ID, "status": "passed", "assertions": as})
	}
	return evDoc{
		"workspaceId": e.f.ws.ID, "runId": j.run, "instanceId": e.in.ID, "stage": "validate", "revision": j.revision,
		"bundleHash": "sha256:" + j.bundle, "scriptHash": "sha256:" + j.script, "environmentHash": "sha256:seed", "scopeRevision": 5, "policyRevision": 1,
		"challenge": j.challenge, "playwright": "1.55.0", "browser": "chromium", "browserVersion": "140",
		"startedAt": nowMinus(20), "endedAt": nowMinus(1), "status": "passed", "tests": tests, "artifacts": []any{},
	}
}

func (e *evEnv) report(j evJob, d evDoc) []byte {
	b, _ := json.Marshal(map[string]any{"schema": 1, "runId": d["runId"], "challenge": j.challenge, "bundleHash": d["bundleHash"], "scriptHash": d["scriptHash"], "tests": d["tests"]})
	return b
}

// upload stores body as a report attachment and appends it to the evidence artifacts.
func (e *evEnv) upload(j evJob, d evDoc, id, kind, ctype string, body []byte) error {
	_, err := e.f.svc.PutArtifact(e.ctx, e.in, j.attempt, id, bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: kind, SHA256: sha(body), ContentType: ctype}, body)
	if err == nil {
		d["artifacts"] = append(d["artifacts"].([]any), map[string]any{"id": id, "kind": kind, "sha256": sha(body), "bytes": len(body)})
	}
	return err
}

func (e *evEnv) good(j evJob) evDoc {
	d := e.doc(j)
	if err := e.upload(j, d, "report", "report", "application/json", e.report(j, d)); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *evEnv) submit(j evJob, sid string, d evDoc) (bridge.SubmitResult, error) {
	raw, _ := json.Marshal(d)
	return e.f.svc.Submit(e.ctx, e.in, j.attempt, bridge.SubmitRequest{SubmitID: sid, LeaseID: j.lease, Generation: 1, Kind: "evidence", Evidence: raw})
}

func (e *evEnv) verdict(j evJob, d evDoc) (status, reason, run string) {
	e.t.Helper()
	res, err := e.submit(j, "sub-"+core.NewID()[:8], d)
	if err != nil {
		e.t.Fatalf("submit: %v", err)
	}
	return res.EvidenceStatus, res.Reason, e.runStatus(j.run)
}

func (e *evEnv) runStatus(id string) (s string) {
	e.f.p.DB.QueryRowContext(e.ctx, `SELECT status FROM runs WHERE id=$1`, id).Scan(&s)
	return
}

// canPublish runs the real publication proof read for the run at the given draft revision.
func (e *evEnv) canPublish(run string, rev int) error {
	e.t.Helper()
	tx, err := e.f.p.DB.BeginTx(e.ctx, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	defer tx.Rollback()
	d := testcase.DraftState{Draft: testcase.Draft{TestID: e.testID, Revision: rev, Script: e.script, ValidationRunID: &run, WorkspaceSettings: e.settings, ScriptOrigin: "ai"}, Hash: e.hash, TimeoutMS: 60000}
	proof, err := e.f.p.RunService.ReadValidationProof(e.ctx, tx, d, true)
	if err != nil {
		return err
	}
	return testcase.CheckPublication(rev, true, d, proof)
}

func gateReason(t *testing.T, err error) string {
	t.Helper()
	var g *rundomain.GateError
	if !errors.As(err, &g) || !errors.Is(err, core.ErrConflict) {
		t.Fatalf("expected a gate refusal, got %v", err)
	}
	return g.Reason
}

func TestFormalEvidenceAcceptedPublishesWithoutSecondRun(t *testing.T) {
	e := newEvEnv(t, false)
	run := e.issue(1)
	if e.f.p.AgentRouter == nil || e.runStatus(run) != "queued" {
		t.Fatal("queued")
	}
	// the sealed job is delegated and so invisible to a Manager's queue
	var exec string
	e.f.p.DB.QueryRowContext(e.ctx, `SELECT execution FROM agent_dispatches WHERE run_id=$1`, run).Scan(&exec)
	if exec != "delegated" {
		t.Fatalf("dispatch %s", exec)
	}
	j := e.claim()
	if err := e.canPublish(run, 1); err == nil {
		t.Fatal("a run that has not been validated must not publish")
	} else {
		gateReason(t, err)
	}
	d := e.good(j)
	res, err := e.submit(j, "sub-1", d)
	if err != nil || res.EvidenceStatus != "accepted" || res.State != "accepted" {
		t.Fatalf("%+v %v", res, err)
	}
	if again, err := e.submit(j, "sub-1", d); err != nil || !again.Replayed || again.EvidenceStatus != "accepted" {
		t.Fatalf("replay %+v %v", again, err)
	}
	if _, err = e.submit(j, "sub-other", d); err == nil {
		t.Fatal("a different submitId after the first commit must conflict")
	}
	if got := e.runStatus(run); got != "succeeded" {
		t.Fatalf("run %s", got)
	}
	if err := e.canPublish(run, 1); err != nil {
		t.Fatalf("accepted evidence must publish without a second test: %v", err)
	}
	var runs int
	e.f.p.DB.QueryRowContext(e.ctx, `SELECT count(*) FROM runs WHERE kind='validation' AND test_id=$1`, e.testID).Scan(&runs)
	if runs != 1 {
		t.Fatalf("no second test expected, runs=%d", runs)
	}
	var state string
	e.f.p.DB.QueryRowContext(e.ctx, `SELECT state FROM evidence_artifacts WHERE attempt_id=$1`, j.attempt).Scan(&state)
	if state != "released" {
		t.Fatalf("verified report must be released, %s", state)
	}
	// other revisions never publish with this evidence
	gateRev := e.canPublish(run, 2)
	if gateRev == nil {
		t.Fatal("revision 2 must not publish")
	}
	// a newer revision invalidates the earlier success
	e.issue(2)
	if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateInvalidated {
		t.Fatalf("superseded: %s", reason)
	}
}

func TestFormalEvidenceIsRefused(t *testing.T) {
	type tc struct {
		name         string
		mutate       func(*evEnv, evJob, evDoc)
		wantStatus   string
		wantReason   string
		skipArtifact bool
	}
	cases := []tc{
		{name: "missing attachment", skipArtifact: true, mutate: func(e *evEnv, j evJob, d evDoc) {
			d["artifacts"] = []any{map[string]any{"id": "report", "kind": "report", "sha256": sha([]byte("x")), "bytes": 1}}
		}, wantStatus: "rejected", wantReason: "artifact_missing"},
		{name: "wrong declared hash", mutate: func(e *evEnv, j evJob, d evDoc) {
			d["artifacts"].([]any)[0].(map[string]any)["sha256"] = sha([]byte("other"))
		}, wantStatus: "rejected", wantReason: "artifact_hash_mismatch"},
		{name: "no report", skipArtifact: true, mutate: func(e *evEnv, j evJob, d evDoc) {}, wantStatus: "rejected", wantReason: "report_missing"},
		{name: "empty tests", mutate: func(e *evEnv, j evJob, d evDoc) { d["tests"] = []any{} }, wantStatus: "rejected", wantReason: "empty_tests"},
		{name: "skipped required assertion", mutate: func(e *evEnv, j evJob, d evDoc) {
			d["tests"].([]any)[0].(map[string]any)["assertions"].([]any)[0].(map[string]any)["status"] = "skipped"
		}, wantStatus: "rejected", wantReason: "assertion_skipped"},
		{name: "missing required assertion", mutate: func(e *evEnv, j evJob, d evDoc) {
			a := d["tests"].([]any)[0].(map[string]any)
			a["assertions"] = a["assertions"].([]any)[:1]
		}, wantStatus: "rejected", wantReason: "assertion_missing"},
		{name: "missing test", mutate: func(e *evEnv, j evJob, d evDoc) {
			d["tests"] = []any{map[string]any{"id": "other", "status": "passed", "assertions": []any{}}}
		}, wantStatus: "rejected", wantReason: "test_missing"},
		{name: "wrong revision", mutate: func(e *evEnv, j evJob, d evDoc) { d["revision"] = 9 }, wantStatus: "rejected", wantReason: "version_mismatch"},
		{name: "wrong bundle", mutate: func(e *evEnv, j evJob, d evDoc) { d["bundleHash"] = sha([]byte("other bundle")) }, wantStatus: "rejected", wantReason: "version_mismatch"},
		{name: "wrong script", mutate: func(e *evEnv, j evJob, d evDoc) { d["scriptHash"] = sha([]byte("other script")) }, wantStatus: "rejected", wantReason: "version_mismatch"},
		{name: "foreign challenge", mutate: func(e *evEnv, j evJob, d evDoc) { d["challenge"] = "c1.not-issued" }, wantStatus: "rejected", wantReason: "challenge_mismatch"},
		{name: "other run", mutate: func(e *evEnv, j evJob, d evDoc) { d["runId"] = core.NewID() }, wantStatus: "rejected", wantReason: "identity_mismatch"},
		{name: "unknown field", mutate: func(e *evEnv, j evJob, d evDoc) { d["validated"] = true }, wantStatus: "rejected", wantReason: "malformed"},
		{name: "self reported proof", mutate: func(e *evEnv, j evJob, d evDoc) { d["proof"] = "ok" }, wantStatus: "rejected", wantReason: "malformed"},
		{name: "summary contradicts tests", mutate: func(e *evEnv, j evJob, d evDoc) {
			d["tests"].([]any)[0].(map[string]any)["status"] = "failed"
		}, wantStatus: "rejected", wantReason: "status_inconsistent"},
		{name: "undeclared extra attachment", mutate: func(e *evEnv, j evJob, d evDoc) {
			if err := e.upload(j, evDoc{"artifacts": []any{}}, "extra", "report", "application/json", []byte(`{"a":1}`)); err != nil {
				t.Fatal(err)
			}
		}, wantStatus: "rejected", wantReason: "artifact_undeclared"},
		{name: "report disagrees with summary", skipArtifact: true, mutate: func(e *evEnv, j evJob, d evDoc) {
			// the summary says passed; the attached report (the executor's own record) says title failed
			rep := map[string]any{"schema": 1, "runId": j.run, "challenge": j.challenge, "bundleHash": d["bundleHash"], "scriptHash": d["scriptHash"], "tests": []any{map[string]any{"id": "main", "status": "failed", "assertions": []any{
				map[string]any{"id": "title", "status": "failed"}, map[string]any{"id": "total", "status": "passed"}}}}}
			b, _ := json.Marshal(rep)
			if err := e.upload(j, d, "report", "report", "application/json", b); err != nil {
				t.Fatal(err)
			}
		}, wantStatus: "rejected", wantReason: "report_mismatch"},
		{name: "scope changed after issue", mutate: func(e *evEnv, j evJob, d evDoc) {
			e.sql(`UPDATE execution_policies SET scope_revision=scope_revision+1 WHERE workspace_id=$1`, e.f.ws.ID)
		}, wantStatus: "stale", wantReason: "scope_or_policy_changed"},
		{name: "environment changed", mutate: func(e *evEnv, j evJob, d evDoc) { d["environmentHash"] = sha([]byte("other env")) }, wantStatus: "stale", wantReason: "environment_changed"},
		{name: "failed tests are kept as failed", mutate: func(e *evEnv, j evJob, d evDoc) {
			d["status"] = "failed"
			d["tests"].([]any)[0].(map[string]any)["status"] = "failed"
			d["tests"].([]any)[0].(map[string]any)["assertions"].([]any)[1].(map[string]any)["status"] = "failed"
			rep := e.report(j, d)
			d["artifacts"] = []any{}
			if err := e.upload(j, d, "report", "report", "application/json", rep); err != nil {
				t.Fatal(err)
			}
		}, wantStatus: "failed", wantReason: "tests_failed", skipArtifact: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEvEnv(t, false)
			run := e.issue(1)
			j := e.claim()
			var d evDoc
			if c.skipArtifact {
				d = e.doc(j)
			} else {
				d = e.good(j)
			}
			c.mutate(e, j, d)
			status, reason, runStatus := e.verdict(j, d)
			if status != c.wantStatus || reason != c.wantReason {
				t.Fatalf("got %s/%s want %s/%s", status, reason, c.wantStatus, c.wantReason)
			}
			if runStatus != "failed" {
				t.Fatalf("a refused result must fail the run, got %s", runStatus)
			}
			if err := e.canPublish(run, 1); err == nil {
				t.Fatal("refused evidence must never publish")
			}
			var kept int
			e.f.p.DB.QueryRowContext(e.ctx, `SELECT count(*) FROM execution_evidence WHERE run_id=$1 AND status=$2`, run, c.wantStatus).Scan(&kept)
			if kept != 1 {
				t.Fatalf("the non-passing record must be kept, rows=%d", kept)
			}
		})
	}
}

func TestFormalEvidenceNonceReplayAcrossJobs(t *testing.T) {
	e := newEvEnv(t, false)
	runA := e.issue(1)
	a := e.claim()
	da := e.good(a)
	if st, _, _ := e.verdict(a, da); st != "accepted" {
		t.Fatal(st)
	}
	runB := e.issue(2)
	b := e.claim()
	// evidence of job A, replayed under job B's lease: A's challenge, A's report
	replay := evDoc{}
	for k, v := range da {
		replay[k] = v
	}
	replay["runId"] = b.run
	st, reason, _ := e.verdict(b, replay)
	if st != "rejected" || reason != "nonce_replayed" {
		t.Fatalf("%s/%s", st, reason)
	}
	if e.canPublish(runB, 2) == nil {
		t.Fatal("replayed evidence must not publish")
	}
	_ = runA
}

func TestFormalEvidenceUploadGuards(t *testing.T) {
	e := newEvEnv(t, false)
	e.issue(1)
	j := e.claim()
	d := e.doc(j)
	good := e.report(j, d)
	bad := []struct {
		name  string
		id    string
		meta  bridge.ArtifactMeta
		body  []byte
		check string
	}{
		{"header digest differs from bytes", "r1", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "report", SHA256: sha([]byte("other")), ContentType: "application/json"}, good, "evidence_invalid"},
		{"wrong content type", "r2", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "report", SHA256: sha(good), ContentType: "text/html"}, good, "evidence_invalid"},
		{"screenshot that is not a png", "s1", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "screenshot", SHA256: sha([]byte("nope")), ContentType: "image/png"}, []byte("nope"), "evidence_invalid"},
		{"credential in report", "r3", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "report", SHA256: sha([]byte(`{"x":"Bearer abcdefghijklmnopqrstuvwxyz0123"}`)), ContentType: "application/json"}, []byte(`{"x":"Bearer abcdefghijklmnopqrstuvwxyz0123"}`), "evidence_invalid"},
		{"stale lease", "r4", bridge.ArtifactMeta{LeaseID: core.NewID(), Generation: 1, Kind: "report", SHA256: sha(good), ContentType: "application/json"}, good, "lease_stale"},
		{"unknown kind", "r5", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "url", SHA256: sha(good), ContentType: "application/json"}, good, "evidence_invalid"},
		{"id traversal", "../x", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "report", SHA256: sha(good), ContentType: "application/json"}, good, "invalid_request"},
	}
	for _, c := range bad {
		_, err := e.f.svc.PutArtifact(e.ctx, e.in, j.attempt, c.id, c.meta, c.body)
		var ae *agentaccess.Error
		if err == nil || !errors.As(err, &ae) || ae.Code != c.check {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	if _, err := e.f.svc.PutArtifact(e.ctx, e.in, j.attempt, "ok", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "report", SHA256: sha(good), ContentType: "application/json"}, good); err != nil {
		t.Fatal(err)
	}
	// the same id with other bytes is a conflict; the same bytes replay
	other := append([]byte(nil), good...)
	other[len(other)-1] = '}'
	other = []byte(strings.Replace(string(other), `"schema":1`, `"schema":1 `, 1))
	if _, err := e.f.svc.PutArtifact(e.ctx, e.in, j.attempt, "ok", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "report", SHA256: sha(other), ContentType: "application/json"}, other); err == nil {
		t.Fatal("same id with different bytes must conflict")
	}
	if r, err := e.f.svc.PutArtifact(e.ctx, e.in, j.attempt, "ok", bridge.ArtifactMeta{LeaseID: j.lease, Generation: 1, Kind: "report", SHA256: sha(good), ContentType: "application/json"}, good); err != nil || !r.Replayed {
		t.Fatalf("%+v %v", r, err)
	}
	// nothing is readable while quarantined
	var released int
	e.f.p.DB.QueryRowContext(e.ctx, `SELECT count(*) FROM evidence_artifacts WHERE state='released'`).Scan(&released)
	if released != 0 {
		t.Fatal("uploads must stay quarantined until accepted")
	}
}

func TestFormalEvidenceTextAndCandidateNeverCount(t *testing.T) {
	e := newEvEnv(t, false)
	run := e.issue(1)
	j := e.claim()
	for _, body := range []string{`{"message":"all tests passed"}`, `{"validated":true}`, `{"proof":"ok","message":"m"}`} {
		_, err := e.f.svc.Submit(e.ctx, e.in, j.attempt, bridge.SubmitRequest{SubmitID: "cand-" + core.NewID()[:6], LeaseID: j.lease, Generation: 1, Kind: "candidate", Output: json.RawMessage(body)})
		if err == nil {
			t.Fatalf("candidate/text at the validate stage must be refused: %s", body)
		}
	}
	if e.canPublish(run, 1) == nil {
		t.Fatal("text must not publish")
	}
}

func TestFormalEvidenceCancelledAndRevokedNeverPublish(t *testing.T) {
	t.Run("cancelled before submit", func(t *testing.T) {
		e := newEvEnv(t, false)
		run := e.issue(1)
		j := e.claim()
		d := e.good(j)
		e.sql(`UPDATE runs SET status='cancelling',cancel_requested=true WHERE id=$1`, run)
		if _, err := e.submit(j, "late-1", d); err == nil {
			t.Fatal("a cancelled run must refuse the result")
		}
		var rows int
		e.f.p.DB.QueryRowContext(e.ctx, `SELECT count(*) FROM execution_evidence WHERE run_id=$1`, run).Scan(&rows)
		if rows != 0 || e.canPublish(run, 1) == nil {
			t.Fatal("cancelled result must not be adopted")
		}
	})
	t.Run("validate stage removed from the policy", func(t *testing.T) {
		e := newEvEnv(t, false)
		run := e.issue(1)
		j := e.claim()
		d := e.good(j)
		e.sql(`UPDATE execution_policies SET stages=array_remove(stages,'validate') WHERE workspace_id=$1`, e.f.ws.ID)
		if _, err := e.submit(j, "rev-1", d); err == nil {
			t.Fatal("revoked stage must refuse the result")
		}
		if e.canPublish(run, 1) == nil {
			t.Fatal("must not publish")
		}
	})
	t.Run("instance revoked after acceptance", func(t *testing.T) {
		e := newEvEnv(t, false)
		run := e.issue(1)
		j := e.claim()
		if st, _, _ := e.verdict(j, e.good(j)); st != "accepted" {
			t.Fatal(st)
		}
		if err := e.canPublish(run, 1); err != nil {
			t.Fatal(err)
		}
		e.sql(`UPDATE agent_instances SET revoked_at=now() WHERE id=$1`, e.in.ID)
		if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateInstance {
			t.Fatal(reason)
		}
	})
	t.Run("scope or account version moved after acceptance", func(t *testing.T) {
		e := newEvEnv(t, false)
		run := e.issue(1)
		j := e.claim()
		e.verdict(j, e.good(j))
		e.sql(`UPDATE execution_policies SET account_revision=account_revision+1 WHERE workspace_id=$1`, e.f.ws.ID)
		if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateScope {
			t.Fatal(reason)
		}
	})
}

func TestManagedRecheckGate(t *testing.T) {
	e := newEvEnv(t, true)
	run := e.issue(1)
	j := e.claim()
	d := e.good(j)
	res, err := e.submit(j, "rc-1", d)
	if err != nil || res.EvidenceStatus != "requires_recheck" || res.Reason != "managed_recheck_required" {
		t.Fatalf("%+v %v", res, err)
	}
	var recheck string
	e.f.p.DB.QueryRowContext(e.ctx, `SELECT recheck_run_id FROM execution_evidence WHERE run_id=$1`, run).Scan(&recheck)
	var delegated bool
	e.f.p.DB.QueryRowContext(e.ctx, `SELECT EXISTS(SELECT 1 FROM agent_dispatches WHERE run_id=$1)`, recheck).Scan(&delegated)
	if recheck == "" || delegated || e.runStatus(recheck) != "queued" {
		t.Fatalf("recheck %q delegated=%v", recheck, delegated)
	}
	// unreachable (still queued): no publication
	if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateRecheckWait {
		t.Fatal(reason)
	}
	// failed recheck: no publication
	e.sql(`UPDATE runs SET status='failed' WHERE id=$1`, recheck)
	if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateRecheckFailed {
		t.Fatal(reason)
	}
	// a successful managed recheck of the same bundle with a saved report allows it
	e.sql(`INSERT INTO managers(id,worker_revision) VALUES('mgr-1',NULL)`)
	att := core.NewID()
	e.sql(`UPDATE runs SET status='succeeded',manager_id='mgr-1',attempt_id=$2,slot_released=true WHERE id=$1`, recheck, att)
	saved, err := e.files.Save(recheck, att, "report.html", strings.NewReader("<html>recheck</html>"))
	if err != nil {
		t.Fatal(err)
	}
	e.sql(`INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256) VALUES($1,'report.html',$2,$3,$4,$5)`, recheck, att, saved.StorageKey, saved.Size, saved.SHA256)
	if err := e.canPublish(run, 1); err != nil {
		t.Fatalf("a passing managed recheck of the same bundle must allow publication: %v", err)
	}
	// a succeeded managed run of a different bundle does not count as the recheck
	other := core.NewID()
	oatt := core.NewID()
	e.sql(`INSERT INTO runs(id,test_id,kind,draft_revision,script_snapshot,script_hash,timeout_ms,workspace_settings,workspace_id,script_origin,status,manager_id,attempt_id)
 VALUES($1,$2,'validation',1,'other',$3,60000,$4,$5,'ai','succeeded','mgr-1',$6)`, other, e.testID, core.ScriptHash("other"), workspacedomain.SettingsJSON(e.settings), e.f.ws.ID, oatt)
	saved, err = e.files.Save(other, oatt, "report.html", strings.NewReader("<html>other</html>"))
	if err != nil {
		t.Fatal(err)
	}
	e.sql(`INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256) VALUES($1,'report.html',$2,$3,$4,$5)`, other, oatt, saved.StorageKey, saved.Size, saved.SHA256)
	e.sql(`UPDATE execution_evidence SET recheck_run_id=$2 WHERE run_id=$1`, run, other)
	if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateRecheckFailed {
		t.Fatal(reason)
	}
}

func TestRecheckDemandedWhenPolicyTightenedAfterAcceptance(t *testing.T) {
	e := newEvEnv(t, false)
	run := e.issue(1)
	j := e.claim()
	e.verdict(j, e.good(j))
	if err := e.canPublish(run, 1); err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE execution_policies SET require_managed_recheck=true WHERE workspace_id=$1`, e.f.ws.ID)
	if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateRecheckWait {
		t.Fatal(reason)
	}
}

func TestNonIndependentScriptNeedsRecheck(t *testing.T) {
	e := newEvEnv(t, false)
	e.script = `test('x', async ({page}) => {});`
	e.hash = core.ScriptHash(e.script)
	run := e.issue(1)
	j := e.claim()
	d := e.doc(j)
	d["tests"] = []any{map[string]any{"id": "x", "status": "passed", "assertions": []any{}}}
	if err := e.upload(j, d, "report", "report", "application/json", e.report(j, d)); err != nil {
		t.Fatal(err)
	}
	res, err := e.submit(j, "ni-1", d)
	if err != nil || res.EvidenceStatus != "requires_recheck" || res.Reason != "not_independently_comparable" {
		t.Fatalf("%+v %v", res, err)
	}
	if reason := gateReason(t, e.canPublish(run, 1)); reason != rundomain.GateRecheckWait {
		t.Fatal(reason)
	}
}

// The admission used when a draft is validated delegates only when the workspace listed validate for an instance;
// otherwise nothing changes and the Run stays on the managed queue.
func TestValidationAdmissionDelegatesOnlyWhenPolicyListsValidate(t *testing.T) {
	e := newEvEnv(t, false)
	tx, err := e.f.p.DB.BeginTx(e.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := e.f.p.admitTestcaseValidation(e.ctx, tx, e.f.ws.ID, testcase.ValidationSource{})
	if err != nil || dispatch == nil {
		t.Fatalf("a workspace that delegates validate must get a dispatch: %v", err)
	}
	tx.Rollback()
	e.sql(`UPDATE execution_policies SET stages=array_remove(stages,'validate') WHERE workspace_id=$1`, e.f.ws.ID)
	tx, _ = e.f.p.DB.BeginTx(e.ctx, nil)
	defer tx.Rollback()
	if dispatch, err = e.f.p.admitTestcaseValidation(e.ctx, tx, e.f.ws.ID, testcase.ValidationSource{}); err != nil || dispatch != nil {
		t.Fatalf("without validate in the policy the run stays managed: %v %v", dispatch != nil, err)
	}
}

func TestEvidenceViewShowsAdoptionAndRecheck(t *testing.T) {
	e := newEvEnv(t, true)
	run := e.issue(1)
	j := e.claim()
	e.verdict(j, e.good(j))
	v, err := e.f.p.RunService.EvidenceView(e.ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Delegated || v.Evidence == nil || v.Evidence.Status != "requires_recheck" || v.Evidence.Reason != "managed_recheck_required" ||
		v.Recheck == nil || v.Recheck.Status != "queued" || v.EvidenceAllowsPublish || v.BlockedReason != rundomain.GateRecheckWait || len(v.Artifacts) != 1 || v.Artifacts[0].State != "released" {
		t.Fatalf("%+v %+v %+v", v, v.Evidence, v.Recheck)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), j.challenge) {
		t.Fatal("the single-use challenge must never be shown")
	}
}

// passRecheck completes the managed recheck Run of an evidence the way a Manager would (same bundle, saved report).
func (e *evEnv) passRecheck(evidenceRun string) {
	e.t.Helper()
	var recheck string
	if err := e.f.p.DB.QueryRowContext(e.ctx, `SELECT recheck_run_id FROM execution_evidence WHERE run_id=$1`, evidenceRun).Scan(&recheck); err != nil {
		e.t.Fatal(err)
	}
	e.sql(`INSERT INTO managers(id,worker_revision) VALUES($1,NULL) ON CONFLICT DO NOTHING`, "mgr-recheck")
	att := core.NewID()
	e.sql(`UPDATE runs SET status='succeeded',manager_id='mgr-recheck',attempt_id=$2,slot_released=true WHERE id=$1`, recheck, att)
	saved, err := e.files.Save(recheck, att, "report.html", strings.NewReader("<html>recheck</html>"))
	if err != nil {
		e.t.Fatal(err)
	}
	e.sql(`INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256) VALUES($1,'report.html',$2,$3,$4,$5)`, recheck, att, saved.StorageKey, saved.Size, saved.SHA256)
}
