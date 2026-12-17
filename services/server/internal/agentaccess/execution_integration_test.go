//go:build integration

package agentaccess

import (
	"context"
	"database/sql"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
)

type execEnv struct {
	t    *testing.T
	db   *sql.DB
	ctx  context.Context
	s    *Service
	a, b string
	inst string
}

func newExecEnv(t *testing.T) *execEnv {
	db, ctx := newDB(t)
	s := NewService(db)
	e := &execEnv{t: t, db: db, ctx: ctx, s: s, a: newWorkspace(t, db, "A"), b: newWorkspace(t, db, "B"), inst: core.NewID()}
	src := extSource(t, s, ctx, "qa", RoleQAAuthor)
	mustExec(t, db, `INSERT INTO agent_instances(id,source_id,installation_id,credential_hash,roles,workspace_ids,environment_hash,capabilities)
VALUES($1,$2,'i1','\x01',ARRAY['qa-author'],ARRAY[$3,$4]::uuid[],'sha256:env1','{"browsers":["chromium"],"skills":[]}')`, e.inst, src.ID, e.a, e.b)
	return e
}

func (e *execEnv) policy(ws string, rev int64, mut ...func(*ExecutionPolicyInput)) (ExecutionPolicy, error) {
	in := ExecutionPolicyInput{ExpectedRevision: rev, Directory: Directory{Mode: "existing", RootID: "qa", RelativePath: "shop", Access: "read"},
		Origins: []string{"https://shop.example.test"}, Stages: []Stage{"script_trial", "explore"}}
	for _, m := range mut {
		m(&in)
	}
	return e.s.PutExecutionPolicy(e.ctx, wsAdm, ws, e.inst, in)
}

func (e *execEnv) passingResult(ch ProbeChallenge) ProbeResult {
	r := goodResult(ch.Directory.Access)
	r.Challenge, r.EnvironmentHash, r.ScopeRevision = ch.Challenge, ch.EnvironmentHash, ch.ScopeRevision
	r.Sites = nil
	for _, s := range ch.Sites {
		r.Sites = append(r.Sites, ProbeSiteResult{Origin: s.Origin, FinalOrigin: s.Origin, Status: 200, MarkerChecked: s.Marker != "", MarkerFound: s.Marker != ""})
	}
	return r
}

func (e *execEnv) issue(ws string) (ProbeChallenge, ProbeView) {
	e.t.Helper()
	v, err := e.s.StartProbe(e.ctx, wsAdm, ws, e.inst)
	if err != nil {
		e.t.Fatal(err)
	}
	tx := tx(e.t, e.db, e.ctx)
	list, err := PendingProbes(e.ctx, tx, e.inst)
	if err != nil || len(list) != 1 || list[0].ProbeID != v.ID {
		e.t.Fatalf("pending: %+v %v", list, err)
	}
	tx.Commit()
	return list[0], v
}

func (e *execEnv) elig(ws string) Eligibility {
	e.t.Helper()
	el, err := e.s.Eligibility(e.ctx, ws, e.inst, "script_trial")
	if err != nil {
		e.t.Fatal(err)
	}
	return el
}

func wantReason(t *testing.T, el Eligibility, reason string) {
	t.Helper()
	if el.Eligible {
		t.Fatalf("must not be eligible, want %s", reason)
	}
	for _, r := range el.Reasons {
		if r == reason {
			return
		}
	}
	t.Fatalf("want reason %s, got %v", reason, el.Reasons)
}

func TestExecutionPolicyWriteRules(t *testing.T) {
	e := newExecEnv(t)
	if _, err := e.s.GetExecutionPolicy(e.ctx, e.a, e.inst); CodeOf(err) != "not_found" {
		t.Fatalf("no policy yet: %v", err)
	}
	if _, err := e.s.PutExecutionPolicy(e.ctx, Actor{ID: "u"}, e.a, e.inst, ExecutionPolicyInput{}); CodeOf(err) != "forbidden" {
		t.Fatalf("non-admin: %v", err)
	}
	p, err := e.policy(e.a, 0)
	if err != nil || p.Revision != 1 || p.ScopeRevision != 1 {
		t.Fatalf("first write: %+v %v", p, err)
	}
	if _, err = e.policy(e.a, 0); CodeOf(err) != "revision_conflict" {
		t.Fatalf("replayed first write: %v", err)
	}
	if _, err = e.policy(e.a, 9); CodeOf(err) != "revision_conflict" {
		t.Fatalf("stale revision: %v", err)
	}
	// stages only: revision moves, scope (and therefore probes) stay
	p, err = e.policy(e.a, 1, func(i *ExecutionPolicyInput) { i.Stages = []Stage{"script_trial"} })
	if err != nil || p.Revision != 2 || p.ScopeRevision != 1 {
		t.Fatalf("stage edit: %+v %v", p, err)
	}
	p, err = e.policy(e.a, 2, func(i *ExecutionPolicyInput) { i.Directory.RelativePath = "shop2" })
	if err != nil || p.ScopeRevision != 2 {
		t.Fatalf("directory edit must bump scope: %+v %v", p, err)
	}
	// instance not paired to this workspace / unknown workspace
	other := newWorkspace(t, e.db, "C")
	if _, err = e.s.PutExecutionPolicy(e.ctx, wsAdm, other, e.inst, ExecutionPolicyInput{Directory: Directory{Mode: "isolated", Access: "read_write"}, Stages: []Stage{"script_trial"}}); CodeOf(err) != "not_found" {
		t.Fatalf("instance outside workspace: %v", err)
	}
	// agent_direct needs explicit disclosure and records who/when/environment
	direct := func(confirm bool) func(*ExecutionPolicyInput) {
		return func(i *ExecutionPolicyInput) {
			i.Accounts = []ExecAccount{{AccountID: "shop-user", Origin: "https://shop.example.test", CredentialMode: "agent_direct"}}
			i.ConfirmDirectDisclosure = confirm
		}
	}
	if _, err = e.policy(e.a, 3, direct(false)); CodeOf(err) != "invalid_request" {
		t.Fatalf("agent_direct without confirmation: %v", err)
	}
	p, err = e.policy(e.a, 3, direct(true))
	if err != nil || p.Accounts[0].Disclosure == nil || p.Accounts[0].Disclosure.ApprovedBy != "fx-wsadmin" || p.Accounts[0].Disclosure.EnvironmentHash != "sha256:env1" || p.AccountRevision != 2 {
		t.Fatalf("disclosure: %+v %v", p, err)
	}
	prior := p.Accounts[0].Disclosure.ApprovedAt
	p, err = e.policy(e.a, 4, direct(false)) // unchanged account keeps its recorded approval
	if err != nil || p.Accounts[0].Disclosure == nil || !p.Accounts[0].Disclosure.ApprovedAt.Equal(prior) || p.AccountRevision != 2 {
		t.Fatalf("kept disclosure: %+v %v", p, err)
	}
}

func TestProbeLifecycleAndEligibility(t *testing.T) {
	e := newExecEnv(t)
	if _, err := e.s.StartProbe(e.ctx, wsAdm, e.a, e.inst); CodeOf(err) != "not_configured" {
		t.Fatalf("probe before policy: %v", err)
	}
	if _, err := e.policy(e.a, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.policy(e.b, 0); err != nil {
		t.Fatal(err)
	}
	wantReason(t, e.elig(e.a), "probe_missing")
	if _, err := e.s.StartProbe(e.ctx, Actor{ID: "x"}, e.a, e.inst); CodeOf(err) != "forbidden" {
		t.Fatalf("probe needs manager: %v", err)
	}

	ch, view := e.issue(e.a)
	if len(ch.Challenge) < 40 || ch.EnvironmentHash != "sha256:env1" || ch.ScopeRevision != 1 || ch.Directory.RootID != "qa" || len(ch.Sites) != 1 {
		t.Fatalf("challenge: %+v", ch)
	}
	if other, _ := e.s.StartProbe(e.ctx, wsAdm, e.a, e.inst); other.ID == view.ID {
		t.Fatal("new probe expected")
	} else if v, _ := e.s.GetProbe(e.ctx, e.a, e.inst, view.ID); v.Status != "expired" {
		t.Fatalf("superseded probe stays answerable: %s", v.Status)
	}
	ch, view = e.issue(e.a)

	// someone else's instance cannot answer; wrong challenge neither (and does not burn it)
	foreign := core.NewID()
	if _, err := SubmitProbeResult(e.ctx, e.db, foreign, view.ID, e.passingResult(ch)); CodeOf(err) != "not_found" {
		t.Fatalf("foreign instance: %v", err)
	}
	bad := e.passingResult(ch)
	bad.Challenge = "guess"
	if _, err := SubmitProbeResult(e.ctx, e.db, e.inst, view.ID, bad); CodeOf(err) != "forbidden" {
		t.Fatalf("wrong challenge: %v", err)
	}
	res, err := SubmitProbeResult(e.ctx, e.db, e.inst, view.ID, e.passingResult(ch))
	if err != nil || res.Status != "passed" {
		t.Fatalf("pass: %+v %v", res, err)
	}
	if el := e.elig(e.a); !el.Eligible || !el.ManagedAlternative.RequiresExplicitChoice {
		t.Fatalf("A must be eligible: %+v", el)
	}
	wantReason(t, e.elig(e.b), "probe_missing") // same instance, other workspace: not usable
	// stage outside the policy
	if el, _ := e.s.Eligibility(e.ctx, e.a, e.inst, "repair"); el.Eligible || el.Reasons[0] != "stage_not_delegated" {
		t.Fatalf("repair: %+v", el)
	}
	// replay of an answered challenge
	if _, err = SubmitProbeResult(e.ctx, e.db, e.inst, view.ID, e.passingResult(ch)); CodeOf(err) != "probe_stale" {
		t.Fatalf("replay: %v", err)
	}
	var envOnPolicy string
	e.db.QueryRow(`SELECT environment_hash FROM execution_policies WHERE workspace_id=$1`, e.a).Scan(&envOnPolicy)
	if envOnPolicy != "sha256:env1" {
		t.Fatalf("policy env hash: %q", envOnPolicy)
	}

	// scope change (directory) voids the passed result
	if _, err = e.policy(e.a, 1, func(i *ExecutionPolicyInput) { i.Directory.RelativePath = "other" }); err != nil {
		t.Fatal(err)
	}
	wantReason(t, e.elig(e.a), "probe_scope_changed")
	// ...and a probe re-run restores it; stage-only edits keep it
	ch, view = e.issue(e.a)
	if r, err := SubmitProbeResult(e.ctx, e.db, e.inst, view.ID, e.passingResult(ch)); err != nil || r.Status != "passed" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err = e.policy(e.a, 2, func(i *ExecutionPolicyInput) { i.Directory.RelativePath = "other"; i.Stages = []Stage{"script_trial"} }); err != nil || !e.elig(e.a).Eligible {
		t.Fatalf("stage edit must not void the probe: %v", err)
	}

	// version / environment drift after the pass
	mustExec(t, e.db, `UPDATE agent_instances SET environment_hash='sha256:env2' WHERE id=$1`, e.inst)
	wantReason(t, e.elig(e.a), "environment_drift")
	mustExec(t, e.db, `UPDATE agent_instances SET environment_hash='sha256:env1' WHERE id=$1`, e.inst)
	if !e.elig(e.a).Eligible {
		t.Fatal("hash restored")
	}
	// age
	mustExec(t, e.db, `UPDATE execution_probes SET completed_at=now()-interval '13 hours' WHERE workspace_id=$1`, e.a)
	wantReason(t, e.elig(e.a), "probe_expired")
	// capability missing (browser gone)
	mustExec(t, e.db, `UPDATE agent_instances SET capabilities='{"browsers":[]}' WHERE id=$1`, e.inst)
	wantReason(t, e.elig(e.a), "capability_missing")
	// revoked instance
	mustExec(t, e.db, `UPDATE agent_instances SET revoked_at=now() WHERE id=$1`, e.inst)
	wantReason(t, e.elig(e.a), "instance_unavailable")
}

func TestProbeStaleChallenges(t *testing.T) {
	e := newExecEnv(t)
	if _, err := e.policy(e.a, 0); err != nil {
		t.Fatal(err)
	}
	// expired by time
	ch, v := e.issue(e.a)
	mustExec(t, e.db, `UPDATE execution_probes SET expires_at=now()-interval '1 second' WHERE id=$1`, v.ID)
	if _, err := SubmitProbeResult(e.ctx, e.db, e.inst, v.ID, e.passingResult(ch)); CodeOf(err) != "probe_stale" {
		t.Fatalf("expired: %v", err)
	}
	// environment changed between issue and answer (version drift)
	ch, v = e.issue(e.a)
	mustExec(t, e.db, `UPDATE agent_instances SET environment_hash='sha256:env2' WHERE id=$1`, e.inst)
	if _, err := SubmitProbeResult(e.ctx, e.db, e.inst, v.ID, e.passingResult(ch)); CodeOf(err) != "probe_stale" {
		t.Fatalf("drift: %v", err)
	}
	// bridge answers with a hash it did not receive
	mustExec(t, e.db, `UPDATE agent_instances SET environment_hash='sha256:env1' WHERE id=$1`, e.inst)
	ch, v = e.issue(e.a)
	forged := e.passingResult(ch)
	forged.EnvironmentHash = "sha256:other"
	if _, err := SubmitProbeResult(e.ctx, e.db, e.inst, v.ID, forged); CodeOf(err) != "probe_stale" {
		t.Fatalf("env mismatch: %v", err)
	}
	// re-pairing / scope change while a challenge is outstanding: the old challenge is void
	ch, v = e.issue(e.a)
	if _, err := e.policy(e.a, 1, func(i *ExecutionPolicyInput) { i.Origins = []string{"https://shop.example.test", "https://b.example.test"} }); err != nil {
		t.Fatal(err)
	}
	if _, err := SubmitProbeResult(e.ctx, e.db, e.inst, v.ID, e.passingResult(ch)); CodeOf(err) != "probe_stale" {
		t.Fatalf("old challenge after scope change: %v", err)
	}
	tx := tx(t, e.db, e.ctx)
	if list, _ := PendingProbes(e.ctx, tx, e.inst); len(list) != 0 {
		t.Fatalf("void challenges must not be offered: %+v", list)
	}
	// scopeRevision claimed by the bridge must match
	ch, v = e.issue(e.a)
	wrong := e.passingResult(ch)
	wrong.ScopeRevision = ch.ScopeRevision + 1
	if _, err := SubmitProbeResult(e.ctx, e.db, e.inst, v.ID, wrong); CodeOf(err) != "probe_stale" {
		t.Fatalf("scope mismatch: %v", err)
	}
	// a failing report is recorded and blocks delegation
	ch, v = e.issue(e.a)
	r := e.passingResult(ch)
	r.Directory.Escaped = true
	res, err := SubmitProbeResult(e.ctx, e.db, e.inst, v.ID, r)
	if err != nil || res.Status != "failed" || itemsPassed(res.Result.Items) {
		t.Fatalf("failed probe: %+v %v", res, err)
	}
	wantReason(t, e.elig(e.a), "probe_failed")
	if _, err := e.s.StartProbe(e.ctx, wsAdm, e.a, core.NewID()); CodeOf(err) != "not_found" {
		t.Fatalf("unknown instance: %v", err)
	}
}
