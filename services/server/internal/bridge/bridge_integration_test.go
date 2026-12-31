//go:build integration

package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

type stubTasks struct{}

func (stubTasks) Load(_ context.Context, _ *sql.Tx, c ClaimInfo) (Task, error) {
	return Task{Payload: json.RawMessage(`{"runId":"` + c.RunID + `","contextBundle":{}}`), AllowedTools: []string{"read_draft", "browser_navigate"}, MaxToolCalls: 3, Challenge: "nonce-" + c.AttemptID[:8]}, nil
}

type countTools struct {
	calls   atomic.Int32
	unknown atomic.Bool
}

func (c *countTools) Execute(_ context.Context, _ Lease, _, tool string, _ json.RawMessage) (json.RawMessage, error) {
	c.calls.Add(1)
	if c.unknown.Load() {
		return nil, ErrUnknownResult
	}
	return json.RawMessage(`{"ok":true}`), nil
}

type stubApply struct{ n atomic.Int32 }

func (a *stubApply) Apply(_ context.Context, _ *sql.Tx, _ Lease, _ string, _ json.RawMessage) (json.RawMessage, error) {
	a.n.Add(1)
	return json.RawMessage(`{}`), nil
}

type env struct {
	t       *testing.T
	db      *sql.DB
	ctx     context.Context
	svc     *Service
	tools   *countTools
	apply   *stubApply
	ws      string
	srcID   string
	policy  string
	ws2     string
	policy2 string
	inst    Instance
	cred    string
	seq     int
	service *agentaccess.Service
}

func setup(t *testing.T, mut ...func(*Config)) *env {
	db, ctx := newDB(t)
	e := &env{t: t, db: db, ctx: ctx, tools: &countTools{}, apply: &stubApply{}, service: agentaccess.NewService(db)}
	cfg := Config{DB: db, Tasks: stubTasks{}, Tools: e.tools, Applier: e.apply}
	for _, m := range mut {
		m(&cfg)
	}
	e.svc = New(cfg)
	e.ws = newWorkspace(t, db, "ws-"+core.NewID()[:6])
	src, err := e.service.CreateSource(ctx, super, agentaccess.CreateSourceInput{Kind: agentaccess.KindExternal, Name: "ext-" + core.NewID()[:6], Enabled: true, Roles: []agentaccess.Role{agentaccess.RoleQAAuthor}})
	if err != nil {
		t.Fatal(err)
	}
	e.srcID = src.ID
	e.ws2 = newWorkspace(t, db, "ws2-"+core.NewID()[:6])
	for _, w := range []string{e.ws, e.ws2} {
		mustExec(t, db, `INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,'qa-author')`, e.srcID, w)
	}
	e.inst, e.cred = e.pair(1)
	e.policy, e.policy2 = core.NewID(), core.NewID()
	mustExec(t, db, `INSERT INTO execution_policies(id,workspace_id,instance_id,revision,stages,scope_revision) VALUES($1,$2,$3,3,ARRAY['script_trial','repair'],5),($4,$5,$3,3,ARRAY['script_trial','repair'],5)`, e.policy, e.ws, e.inst.ID, e.policy2, e.ws2)
	for _, w := range []string{e.ws, e.ws2} { // delegated claim needs a valid probe (R5)
		if err := agentaccess.TestSeedValidProbe(ctx, db, w, e.inst.ID); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e *env) pair(capacity int) (Instance, string) {
	e.t.Helper()
	e.seq++
	p, err := e.svc.CreatePairing(e.ctx, super, e.srcID, "", "https://w.example.test", PairingRequest{RequestID: "rq-" + core.NewID(), Roles: []string{"qa-author"}, WorkspaceIDs: []string{e.ws, e.ws2}})
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := e.svc.Pair(e.ctx, "10.0.0.1", PairRequest{Code: p.Code, InstallationID: "inst-" + core.NewID(), Version: "0.1.0", Capacity: capacity,
		Capabilities: Capabilities{Skills: []string{"test-author"}, Browsers: []string{"chromium"}}})
	if err != nil {
		e.t.Fatal(err)
	}
	in, err := e.svc.Authenticate(e.ctx, res.Credential)
	if err != nil {
		e.t.Fatal(err)
	}
	return in, res.Credential
}

// queue adds a queued delegated Run bound to the instance.
func (e *env) queue(ws string) string {
	e.t.Helper()
	run := newRun(e.t, e.db, ws)
	pol := e.policy
	if ws == e.ws2 {
		pol = e.policy2
	}
	mustExec(e.t, e.db, `INSERT INTO agent_dispatches(run_id,workspace_id,role,source_id,source_version,source_kind,assignment_revision,execution,stage,instance_id,policy_id,policy_revision,request_digest)
VALUES($1,$2,'qa-author',$3,1,'external',1,'delegated','script_trial',$4,$5,3,'sha256:'||repeat('a',64))`, run, ws, e.srcID, e.inst.ID, pol)
	return run
}

func (e *env) claim(req string) ClaimResult {
	e.t.Helper()
	r, err := e.svc.Claim(e.ctx, e.inst, ClaimRequest{RequestID: req, AvailableSlots: 1})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func code(err error) string {
	var ra *RetryAfterError
	if errors.As(err, &ra) {
		return agentaccess.CodeOf(ra.Err)
	}
	return agentaccess.CodeOf(err)
}

func wantCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || code(err) != want {
		t.Fatalf("want %s, got %v", want, err)
	}
}

func runStatus(t *testing.T, db *sql.DB, run string) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT status FROM runs WHERE id=$1`, run).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func attemptState(t *testing.T, db *sql.DB, id string) (state, outcome string) {
	t.Helper()
	var o sql.NullString
	if err := db.QueryRow(`SELECT state,outcome FROM dispatch_attempts WHERE attempt_id=$1`, id).Scan(&state, &o); err != nil {
		t.Fatal(err)
	}
	return state, o.String
}

// ---- pairing ----

func TestPairingOneTimeConcurrentAndRotate(t *testing.T) {
	e := setup(t)
	p, err := e.svc.CreatePairing(e.ctx, super, e.srcID, "", "https://w.example.test", PairingRequest{RequestID: "rq-conc", Roles: []string{"qa-author"}, WorkspaceIDs: []string{e.ws}})
	if err != nil {
		t.Fatal(err)
	}
	var plain int
	e.db.QueryRow(`SELECT count(*) FROM pairing_codes WHERE code_hash=convert_to($1,'UTF8') OR position(convert_to($1,'UTF8') in code_hash)>0`, p.Code).Scan(&plain)
	if plain != 0 {
		t.Fatal("plaintext code stored")
	}
	_, err = e.svc.CreatePairing(e.ctx, super, e.srcID, "", "https://w.example.test", PairingRequest{RequestID: "rq-conc", Roles: []string{"qa-author"}, WorkspaceIDs: []string{e.ws}})
	wantCode(t, err, "idempotency_conflict") // a one-time secret is not replayed
	var wg sync.WaitGroup
	var ok, bad atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := e.svc.Pair(e.ctx, "10.0.1."+string(rune('a'+i)), PairRequest{Code: p.Code, InstallationID: "same-" + core.NewID(), Version: "1", Capacity: 1})
			if err == nil {
				ok.Add(1)
			} else if code(err) == "invalid_identity" {
				bad.Add(1)
			} else {
				t.Errorf("unexpected %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok.Load() != 1 || bad.Load() != 7 {
		t.Fatalf("ok=%d bad=%d", ok.Load(), bad.Load())
	}
	// rotate: old credential dies immediately, new one works, generation advances.
	r, err := e.svc.Rotate(e.ctx, e.inst, "rot-0001")
	if err != nil || r.CredentialGeneration != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	_, err = e.svc.Authenticate(e.ctx, e.cred)
	wantCode(t, err, "invalid_identity")
	if _, err = e.svc.Authenticate(e.ctx, r.Credential); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Rotate(e.ctx, e.inst, "rot-0002") // the Instance value still carries generation 1
	wantCode(t, err, "invalid_identity")
}

func TestPairingExpiredWrongAndRateLimited(t *testing.T) {
	e := setup(t, func(c *Config) { c.PairLimit = 3 })
	p, _ := e.svc.CreatePairing(e.ctx, super, e.srcID, "", "https://w", PairingRequest{RequestID: "rq-exp", Roles: []string{"qa-author"}, WorkspaceIDs: []string{e.ws}})
	mustExec(t, e.db, `UPDATE pairing_codes SET expires_at=now()-interval '1 second' WHERE id=$1`, p.ID)
	req := PairRequest{Code: p.Code, InstallationID: "x", Version: "1", Capacity: 1}
	_, err := e.svc.Pair(e.ctx, "9.9.9.9", req)
	wantCode(t, err, "invalid_identity")
	req.Code = "WHP-AAAA-BBBB-CCCC-DDDD"
	_, err = e.svc.Pair(e.ctx, "9.9.9.9", req)
	wantCode(t, err, "invalid_identity")
	e.svc.Pair(e.ctx, "9.9.9.9", req)
	_, err = e.svc.Pair(e.ctx, "9.9.9.9", req)
	wantCode(t, err, "rate_limited")
	var ra *RetryAfterError
	if !errors.As(err, &ra) || ra.After <= 0 {
		t.Fatal("missing Retry-After")
	}
	// scope rules: grant missing, foreign workspace source, non-external
	other := newWorkspace(t, e.db, "other")
	_, err = e.svc.CreatePairing(e.ctx, super, e.srcID, "", "https://w", PairingRequest{RequestID: "rq-g", Roles: []string{"qa-author"}, WorkspaceIDs: []string{other}})
	wantCode(t, err, "forbidden")
	_, err = e.svc.CreatePairing(e.ctx, wsAdm, e.srcID, "", "https://w", PairingRequest{RequestID: "rq-s", Roles: []string{"qa-author"}, WorkspaceIDs: []string{e.ws}})
	wantCode(t, err, "forbidden") // site source needs Superadmin
	_, err = e.svc.CreatePairing(e.ctx, wsAdm, e.srcID, other, "https://w", PairingRequest{RequestID: "rq-w", Roles: []string{"qa-author"}})
	wantCode(t, err, "not_found") // another workspace cannot see a site source through its own route
}

// ---- claim ----

func TestClaimOnlyOneWinsAndReplayNeverTakesSecond(t *testing.T) {
	e := setup(t)
	runA, runB := e.queue(e.ws), e.queue(e.ws2)
	var wg sync.WaitGroup
	var leased, busy atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := e.svc.Claim(e.ctx, e.inst, ClaimRequest{RequestID: "claim-" + string(rune('a'+i)) + "-xx", AvailableSlots: 1})
			switch {
			case err == nil && r.Lease != nil:
				leased.Add(1)
			case err != nil && code(err) == "capacity_busy":
				busy.Add(1)
			default:
				t.Errorf("unexpected %+v %v", r, err)
			}
		}(i)
	}
	wg.Wait()
	if leased.Load() != 1 || busy.Load() != 7 {
		t.Fatalf("leased=%d busy=%d", leased.Load(), busy.Load())
	}
	var running int
	e.db.QueryRow(`SELECT count(*) FROM runs WHERE id IN ($1,$2) AND status='running'`, runA, runB).Scan(&running)
	if running != 1 {
		t.Fatalf("running=%d", running)
	}
	var req, att string
	e.db.QueryRow(`SELECT claim_request_id,attempt_id FROM dispatch_attempts`).Scan(&req, &att)
	again, err := e.svc.Claim(e.ctx, e.inst, ClaimRequest{RequestID: req, AvailableSlots: 1})
	if err != nil || again.Lease == nil || again.Lease.AttemptID != att {
		t.Fatalf("replay must return the original lease: %+v %v", again, err)
	}
	var n int
	e.db.QueryRow(`SELECT count(*) FROM dispatch_attempts`).Scan(&n)
	if n != 1 {
		t.Fatalf("attempts=%d", n)
	}
}

func TestClaimRejectsOutOfScopeAndExpiredWait(t *testing.T) {
	e := setup(t, func(c *Config) { c.ClaimWait = 400 * time.Millisecond })
	other := newWorkspace(t, e.db, "other")
	mustExec(t, e.db, `INSERT INTO execution_policies(workspace_id,instance_id,revision,stages,id) VALUES($1,$2,3,ARRAY['script_trial'],$3)`, other, e.inst.ID, core.NewID())
	if err := agentaccess.TestSeedValidProbe(e.ctx, e.db, other, e.inst.ID); err != nil {
		t.Fatal(err)
	}
	foreign := newRun(t, e.db, other) // dispatch exists but the instance is not paired for this workspace
	mustExec(t, e.db, `INSERT INTO agent_dispatches(run_id,workspace_id,role,source_id,source_version,source_kind,assignment_revision,execution,stage,instance_id,policy_id,policy_revision,request_digest)
SELECT $1,$2,'qa-author',$3,1,'external',1,'delegated','script_trial',$4,id,3,'sha256:'||repeat('a',64) FROM execution_policies WHERE workspace_id=$2`, foreign, other, e.srcID, e.inst.ID)
	late := e.queue(e.ws)
	time.Sleep(600 * time.Millisecond)
	r := e.claim("claim-none-1")
	if r.Lease != nil || r.RetryAfter <= 0 {
		t.Fatalf("nothing claimable, got %+v", r)
	}
	var fa int
	e.db.QueryRow(`SELECT count(*) FROM dispatch_attempts WHERE run_id=$1`, foreign).Scan(&fa)
	if fa != 0 || runStatus(t, e.db, foreign) == "running" {
		t.Fatal("cross-workspace run must never be leased")
	}
	if runStatus(t, e.db, late) != "timed_out" {
		t.Fatalf("unclaimed run past the wait limit must time out, got %s", runStatus(t, e.db, late))
	}
	// a removed grant stops new claims
	q := e.queue(e.ws)
	e.svc.ClaimWait = 5 * time.Minute
	mustExec(t, e.db, `DELETE FROM source_grants WHERE source_id=$1`, e.srcID)
	if r = e.claim("claim-none-2"); r.Lease != nil {
		t.Fatal("grant removed: must not claim")
	}
	if runStatus(t, e.db, q) != "queued" {
		t.Fatal("run changed")
	}
}

// ---- lease, revoke, stale ----

func TestRevocationStopsLeaseToolsAndSubmit(t *testing.T) {
	e := setup(t)
	run := e.queue(e.ws)
	l := e.claim("claim-rev-1").Lease
	if l == nil || l.Generation != 1 || len(l.AllowedTools) != 2 {
		t.Fatalf("%+v", l)
	}
	if _, err := e.svc.Heartbeat(e.ctx, e.inst, l.AttemptID, HeartbeatRequest{LeaseID: l.LeaseID, Generation: 1}); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Revoke(e.ctx, super, e.srcID, "", e.inst.ID, "rv-0001")
	if err != nil || res.CancelledAttempts != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	for _, call := range []func() error{
		func() error { _, err := e.svc.Authenticate(e.ctx, e.cred); return err },
	} {
		wantCode(t, call(), "invalid_identity")
	}
	if st, _ := attemptState(t, e.db, l.AttemptID); st != "cancelling" || runStatus(t, e.db, run) != "cancelling" {
		t.Fatalf("attempt/run must be cancelling: %s %s", st, runStatus(t, e.db, run))
	}
	// the revoked individual cannot even reconnect to claim
	_, err = e.svc.Claim(e.ctx, e.inst, ClaimRequest{RequestID: "claim-rev-2", AvailableSlots: 1})
	wantCode(t, err, "invalid_identity")
}

func TestGrantRemovedMidLeaseCancelsAndBlocksTool(t *testing.T) {
	e := setup(t)
	run := e.queue(e.ws)
	l := e.claim("claim-g-1").Lease
	mustExec(t, e.db, `DELETE FROM source_grants WHERE source_id=$1`, e.srcID)
	_, err := e.svc.Tool(e.ctx, e.inst, l.AttemptID, ToolRequest{LeaseID: l.LeaseID, Generation: 1, CallID: "call-g-1", Tool: "read_draft", Arguments: json.RawMessage(`{}`)})
	wantCode(t, err, "grant_revoked")
	if e.tools.calls.Load() != 0 {
		t.Fatal("tool executed after revocation")
	}
	if st, _ := attemptState(t, e.db, l.AttemptID); st != "cancelling" {
		t.Fatalf("state=%s", st)
	}
	hb, err := e.svc.Heartbeat(e.ctx, e.inst, l.AttemptID, HeartbeatRequest{LeaseID: l.LeaseID, Generation: 1})
	if err != nil || !hb.CancelRequested {
		t.Fatalf("%+v %v", hb, err)
	}
	ci, err := e.svc.CheckIn(e.ctx, e.inst, CheckInRequest{InstanceID: e.inst.ID, Version: "1", Skills: []string{}, Browsers: []string{}, Capacity: 1})
	if err != nil || len(ci.Cancel) != 1 || ci.Cancel[0].AttemptID != l.AttemptID {
		t.Fatalf("%+v %v", ci, err)
	}
	// late result after cancellation: stale, kept only as audit, Run untouched
	_, err = e.svc.Submit(e.ctx, e.inst, l.AttemptID, SubmitRequest{SubmitID: "sub-late-1", LeaseID: l.LeaseID, Generation: 1, Kind: "candidate", Output: json.RawMessage(`{"script":"x"}`)})
	wantCode(t, err, "lease_stale")
	if runStatus(t, e.db, run) != "cancelling" || e.apply.n.Load() != 0 {
		t.Fatal("late result must not touch the Run")
	}
	var audits int
	e.db.QueryRow(`SELECT count(*) FROM agent_audit WHERE action='bridge.late_submit'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("late audit=%d", audits)
	}
	// stopping releases and settles as cancelled
	rel, err := e.svc.Release(e.ctx, e.inst, l.AttemptID, ReleaseRequest{LeaseID: l.LeaseID, Generation: 1, Stopped: true, Cleanup: "clean"})
	if err != nil || rel.Outcome != "cancelled" || runStatus(t, e.db, run) != "cancelled" {
		t.Fatalf("%+v %v %s", rel, err, runStatus(t, e.db, run))
	}
}

func TestStaleTripleCrossInstanceAndOtherTokens(t *testing.T) {
	e := setup(t)
	e.queue(e.ws)
	l := e.claim("claim-s-1").Lease
	_, err := e.svc.Heartbeat(e.ctx, e.inst, l.AttemptID, HeartbeatRequest{LeaseID: core.NewID(), Generation: 1})
	wantCode(t, err, "lease_stale")
	_, err = e.svc.Heartbeat(e.ctx, e.inst, l.AttemptID, HeartbeatRequest{LeaseID: l.LeaseID, Generation: 2})
	wantCode(t, err, "lease_stale")
	// another instance cannot see this attempt
	other, _ := e.pair(1)
	_, err = e.svc.Heartbeat(e.ctx, other, l.AttemptID, HeartbeatRequest{LeaseID: l.LeaseID, Generation: 1})
	wantCode(t, err, "not_found")
	// an MCP-style interactive token or garbage is never a Bridge credential
	for _, tok := range []string{"whp_" + strings.Repeat("a", 40), strings.Repeat("a", 64), "wbi1." + e.inst.ID + ".short", "wbi1." + core.NewID() + "." + strings.Repeat("b", 43), ""} {
		_, err = e.svc.Authenticate(e.ctx, tok)
		wantCode(t, err, "invalid_identity")
	}
	// the secret half of one instance does not authenticate another id
	secret := e.cred[strings.LastIndex(e.cred, ".")+1:]
	_, err = e.svc.Authenticate(e.ctx, "wbi1."+other.ID+"."+secret)
	wantCode(t, err, "invalid_identity")
}

func TestLeaseExpiryDeadlineAndSweep(t *testing.T) {
	e := setup(t)
	run := e.queue(e.ws)
	l := e.claim("claim-x-1").Lease
	// heartbeat never extends beyond the hard deadline
	mustExec(t, e.db, `UPDATE dispatch_attempts SET deadline_at=now()+interval '10 seconds' WHERE attempt_id=$1`, l.AttemptID)
	hb, err := e.svc.Heartbeat(e.ctx, e.inst, l.AttemptID, HeartbeatRequest{LeaseID: l.LeaseID, Generation: 1})
	if err != nil || hb.ExpiresAt.After(hb.DeadlineAt) {
		t.Fatalf("%+v %v", hb, err)
	}
	// lease lapse -> not renewable, reconciles
	mustExec(t, e.db, `UPDATE dispatch_attempts SET lease_expires_at=now()-interval '1 second' WHERE attempt_id=$1`, l.AttemptID)
	_, err = e.svc.Heartbeat(e.ctx, e.inst, l.AttemptID, HeartbeatRequest{LeaseID: l.LeaseID, Generation: 1})
	wantCode(t, err, "lease_stale")
	if err = e.svc.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := attemptState(t, e.db, l.AttemptID); st != "reconciling" {
		t.Fatalf("state=%s", st)
	}
	rc, err := e.svc.Reconcile(e.ctx, e.inst, ReconcileRequest{Attempts: []ReconcileRef{{AttemptID: l.AttemptID, LeaseID: l.LeaseID, Generation: 1}, {AttemptID: core.NewID()}}})
	if err != nil || rc.Items[0].Action != "stop" || rc.Items[1].State != "unknown" {
		t.Fatalf("%+v %v", rc, err)
	}
	// hard deadline passed -> closed timed_out, Run timed_out; no new work through reconcile
	mustExec(t, e.db, `UPDATE dispatch_attempts SET deadline_at=now()-interval '1 second' WHERE attempt_id=$1`, l.AttemptID)
	e.svc.Sweep(e.ctx)
	if st, out := attemptState(t, e.db, l.AttemptID); st != "closed" || out != "timed_out" || runStatus(t, e.db, run) != "timed_out" {
		t.Fatalf("%s %s %s", st, out, runStatus(t, e.db, run))
	}
	_, err = e.svc.Submit(e.ctx, e.inst, l.AttemptID, SubmitRequest{SubmitID: "sub-late-2", LeaseID: l.LeaseID, Generation: 1, Kind: "candidate", Output: json.RawMessage(`{"script":"x"}`)})
	wantCode(t, err, "lease_stale")
	if runStatus(t, e.db, run) != "timed_out" {
		t.Fatal("late result overwrote the timeout")
	}
}

// ---- tool receipts ----

func TestToolExecutesOnceAndConflicts(t *testing.T) {
	e := setup(t)
	e.queue(e.ws)
	l := e.claim("claim-t-1").Lease
	call := func(id, tool, args string) (ToolResult, error) {
		return e.svc.Tool(e.ctx, e.inst, l.AttemptID, ToolRequest{LeaseID: l.LeaseID, Generation: 1, CallID: id, Tool: tool, Arguments: json.RawMessage(args)})
	}
	var wg sync.WaitGroup
	var replayed atomic.Int32
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := call("call-once-1", "read_draft", `{"a":1,"b":2}`)
			if err != nil {
				t.Error(err)
			} else if r.Replayed {
				replayed.Add(1)
			}
		}()
	}
	wg.Wait()
	if e.tools.calls.Load() != 1 || replayed.Load() != 5 {
		t.Fatalf("calls=%d replayed=%d", e.tools.calls.Load(), replayed.Load())
	}
	r, err := call("call-once-1", "read_draft", `{"b":2,"a":1}`) // key order is not a different body
	if err != nil || !r.Replayed {
		t.Fatalf("%+v %v", r, err)
	}
	_, err = call("call-once-1", "read_draft", `{"a":9}`)
	wantCode(t, err, "idempotency_conflict")
	_, err = call("call-deny-1", "delete_everything", `{}`)
	wantCode(t, err, "forbidden")
	// unknown result: never executed again, even with the same body
	e.tools.unknown.Store(true)
	_, err = call("call-unk-1", "read_draft", `{}`)
	wantCode(t, err, "unknown_result")
	before := e.tools.calls.Load()
	_, err = call("call-unk-1", "read_draft", `{}`)
	wantCode(t, err, "unknown_result")
	if e.tools.calls.Load() != before {
		t.Fatal("unknown call was executed again")
	}
	// budget: MaxToolCalls=3 receipts used (once, unk, + one more allowed)
	e.tools.unknown.Store(false)
	if _, err = call("call-b-1", "browser_navigate", `{}`); err != nil {
		t.Fatal(err)
	}
	_, err = call("call-b-2", "browser_navigate", `{}`)
	wantCode(t, err, "budget_exceeded")
}

// ---- submit ----

func TestSubmitReplayConflictAndForbiddenFields(t *testing.T) {
	e := setup(t)
	run := e.queue(e.ws)
	l := e.claim("claim-sub-1").Lease
	sub := func(id, out string) (SubmitResult, error) {
		return e.svc.Submit(e.ctx, e.inst, l.AttemptID, SubmitRequest{SubmitID: id, LeaseID: l.LeaseID, Generation: 1, Kind: "candidate", Output: json.RawMessage(out)})
	}
	_, err := sub("sub-bad-1", `{"script":"x","validated":true}`)
	wantCode(t, err, "invalid_request")
	_, err = e.svc.Submit(e.ctx, e.inst, l.AttemptID, SubmitRequest{SubmitID: "sub-ev-1", LeaseID: l.LeaseID, Generation: 1, Kind: "evidence", Evidence: json.RawMessage(`{}`)})
	// AA-11: evidence is only accepted from a validate-stage lease; an author-stage lease may not claim standing it lacks.
	wantCode(t, err, "evidence_invalid")
	r, err := sub("sub-ok-1", `{"script":"x","message":"m"}`)
	if err != nil || r.State != "accepted" || r.Replayed {
		t.Fatalf("%+v %v", r, err)
	}
	r2, err := sub("sub-ok-1", `{"message":"m","script":"x"}`)
	if err != nil || !r2.Replayed || r2.ReceiptID != r.ReceiptID {
		t.Fatalf("%+v %v", r2, err)
	}
	if e.apply.n.Load() != 1 {
		t.Fatalf("applied %d times", e.apply.n.Load())
	}
	_, err = sub("sub-ok-1", `{"script":"changed"}`)
	wantCode(t, err, "idempotency_conflict")
	_, err = sub("sub-other-1", `{"script":"x","message":"m"}`)
	wantCode(t, err, "idempotency_conflict")
	if st, out := attemptState(t, e.db, l.AttemptID); st != "closed" || out != "succeeded" {
		t.Fatalf("%s %s", st, out)
	}
	_ = run
}

// ---- admin ----

func TestInstancesListAndPendingRevoke(t *testing.T) {
	e := setup(t)
	e.queue(e.ws)
	e.claim("claim-l-1")
	p, _ := e.svc.CreatePairing(e.ctx, super, e.srcID, "", "https://w", PairingRequest{RequestID: "rq-list", Roles: []string{"qa-author"}, WorkspaceIDs: []string{e.ws}})
	items, err := e.svc.ListInstances(e.ctx, super, e.srcID, "")
	if err != nil || len(items) != 2 {
		t.Fatalf("%+v %v", items, err)
	}
	var pending, connected *InstanceView
	for i := range items {
		switch items[i].State {
		case "pending":
			pending = &items[i]
		case "connected":
			connected = &items[i]
		}
	}
	if pending == nil || connected == nil || connected.ActiveAttempts != 1 || len(connected.Work) != 1 || connected.Work[0].Phase != "leased" {
		t.Fatalf("%+v", items)
	}
	raw, _ := json.Marshal(items)
	if strings.Contains(string(raw), p.Code) || strings.Contains(string(raw), "wbi1.") {
		t.Fatal("secrets leaked into the instance list")
	}
	if _, err = e.svc.Revoke(e.ctx, super, e.srcID, "", pending.ID, "rv-p1"); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Pair(e.ctx, "1.1.1.1", PairRequest{Code: p.Code, InstallationID: "late", Version: "1", Capacity: 1})
	wantCode(t, err, "invalid_identity")
	_, err = e.svc.Revoke(e.ctx, super, e.srcID, "", core.NewID(), "rv-p2")
	wantCode(t, err, "not_found")
}

// ---- HTTP wire ----

func TestHTTPWire(t *testing.T) {
	e := setup(t)
	srv := httptest.NewServer(e.svc.Handler())
	defer srv.Close()
	do := func(path, cred, body string) (*http.Response, map[string]any) {
		req, _ := http.NewRequest("POST", srv.URL+"/api/agent/v1/"+path, strings.NewReader(body))
		if cred != "" {
			req.Header.Set("Authorization", "Bearer "+cred)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp, m
	}
	p, _ := e.svc.CreatePairing(e.ctx, super, e.srcID, "", "https://w", PairingRequest{RequestID: "rq-http", Roles: []string{"qa-author"}, WorkspaceIDs: []string{e.ws}})
	resp, m := do("pair", "", `{"code":"`+p.Code+`","installationId":"http-1","version":"0.1.0","capabilities":{"skills":[],"browsers":[]},"capacity":1}`)
	if resp.StatusCode != 201 || m["credential"] == nil || m["heartbeatSeconds"].(float64) != 30 || m["leaseSeconds"].(float64) != 90 {
		t.Fatalf("%d %v", resp.StatusCode, m)
	}
	if len(p.InstallSteps) != 3 || p.InstallSteps[0] != "在 Bridge 主機執行安裝指令" || len(p.InstallStepCodes) != 3 || p.InstallStepCodes[0] != "pairing_step_install" {
		t.Fatalf("install steps: %v %v", p.InstallSteps, p.InstallStepCodes)
	}
	cred := m["credential"].(string)
	resp, m = do("pair", "", `{"code":"`+p.Code+`","installationId":"http-2","version":"0.1.0","capabilities":{"skills":[],"browsers":[]},"capacity":1}`)
	if resp.StatusCode != 401 || m["error"].(map[string]any)["code"] != "invalid_identity" {
		t.Fatalf("%d %v", resp.StatusCode, m)
	}
	resp, _ = do("check-in", "", `{}`)
	if resp.StatusCode != 401 {
		t.Fatalf("no bearer: %d", resp.StatusCode)
	}
	resp, m = do("claim", cred, `{"requestId":"http-claim-1","availableSlots":1,"extra":1}`)
	if resp.StatusCode != 400 {
		t.Fatalf("unknown field must be rejected: %d %v", resp.StatusCode, m)
	}
	if body := m["error"].(map[string]any); body["code"] != "invalid_request" || body["message"] != "內容含未知欄位或型別錯誤" || body["reason"] != "body_fields_invalid" {
		t.Fatalf("coded sentence: %v", body)
	}
	resp, _ = do("claim", cred, `{"requestId":"http-claim-1","availableSlots":1}`)
	if resp.StatusCode != 204 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("204 + Retry-After expected: %d %v", resp.StatusCode, resp.Header)
	}
	if resp.Header.Get("Content-Type") != "" && resp.ContentLength > 0 {
		t.Fatal("204 must have no body")
	}
}

// The Bridge reaches these three only over HTTP; each must act for the
// authenticated instance alone.
func TestHTTPRotateToolAndReconcile(t *testing.T) {
	e := setup(t)
	srv := httptest.NewServer(e.svc.Handler())
	defer srv.Close()
	post := func(path, cred, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+"/api/agent/v1/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+cred)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s may be cached", path)
		}
		var m map[string]any
		if err = json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, m
	}
	want := func(status int, m map[string]any, wantStatus int, wantCode string) {
		t.Helper()
		body, _ := m["error"].(map[string]any)
		if status != wantStatus || body["code"] != wantCode {
			t.Fatalf("got %d %v, want %d %s", status, m, wantStatus, wantCode)
		}
	}
	_, other := e.pair(1)
	e.queue(e.ws)
	l := e.claim("claim-http-1").Lease
	lease := fmt.Sprintf(`"leaseId":%q,"generation":1`, l.LeaseID)

	tool := "attempts/" + l.AttemptID + "/tool"
	call := `{` + lease + `,"callId":"call-http-1","tool":"read_draft","arguments":{}}`
	status, m := post(tool, other, call)
	if status != 404 || e.tools.calls.Load() != 0 {
		t.Fatalf("another instance used the lease: %d %v", status, m)
	}
	status, m = post(tool, e.cred, call)
	if status != 200 || m["callId"] != "call-http-1" || m["replayed"] != false || m["receiptId"] == "" {
		t.Fatalf("%d %v", status, m)
	}
	if status, m = post(tool, e.cred, call); status != 200 || m["replayed"] != true || e.tools.calls.Load() != 1 {
		t.Fatalf("replay executed again: %d %v", status, m)
	}
	status, m = post(tool, e.cred, `{`+lease+`,"callId":"call-http-2","tool":"read_draft","arguments":{},"url":"x"}`)
	want(status, m, 400, "invalid_request")

	reconcile := `{"attempts":[{"attemptId":"` + l.AttemptID + `",` + lease + `}]}`
	item := func(m map[string]any) map[string]any { return m["items"].([]any)[0].(map[string]any) }
	if status, m = post("reconcile", e.cred, reconcile); status != 200 || item(m)["action"] != "continue" {
		t.Fatalf("%d %v", status, m)
	}
	if status, m = post("reconcile", other, reconcile); status != 200 || item(m)["state"] != "unknown" || item(m)["action"] != "stop" {
		t.Fatalf("another instance learned the attempt: %d %v", status, m)
	}
	status, m = post("reconcile", e.cred, `{"attempts":[]}`)
	want(status, m, 400, "invalid_request")

	status, m = post("rotate", e.cred, `{"requestId":""}`)
	want(status, m, 400, "invalid_request")
	status, m = post("rotate", e.cred, `{"requestId":"rot-http-1"}`)
	next, _ := m["credential"].(string)
	if status != 200 || next == "" || next == e.cred || m["credentialGeneration"] != float64(2) {
		t.Fatalf("%d generation=%v", status, m["credentialGeneration"])
	}
	status, m = post("reconcile", e.cred, reconcile)
	want(status, m, 401, "invalid_identity")
	if status, m = post("reconcile", next, reconcile); status != 200 {
		t.Fatalf("%d %v", status, m)
	}
}
