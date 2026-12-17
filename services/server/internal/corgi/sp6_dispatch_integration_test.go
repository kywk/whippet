//go:build integration

package corgi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// AA-13 integration. The Gateway is the real Corgi 3d126ef with its real Worker
// node protocol and an isolated PostgreSQL (testdata/upstream/whippet_dispatch_harness_test.go.txt,
// injected with go test -overlay). What the tests do NOT have: a Whippet author
// pipeline behind the loader/applier (fakes stand in) and any way to read or
// cancel a Corgi task from Whippet (G1) — those assertions say "blocked".

type dispatchInfo struct {
	upstreamInfo
	OtherToken string `json:"otherToken"`
	Control    string `json:"control"`
}

// startDispatchUpstream starts one Gateway harness for one test and stops it
// afterwards. Every subproject the fixture enables opens another Gateway
// instance with its own connection pool, so a harness shared by all tests would
// exhaust the shared test PostgreSQL.
func startDispatchUpstream(t *testing.T) dispatchInfo {
	t.Helper()
	src := os.Getenv("CORGI_SRC")
	if src == "" || adminDB == nil {
		t.Skip("CORGI_SRC and TEST_DATABASE_URL required")
	}
	if real, err := filepath.EvalSymlinks(src); err == nil {
		src = real
	}
	sha, err := exec.Command("git", "-C", src, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(sha)) != upstreamSHA {
		t.Fatalf("CORGI_SRC must be at %s (got %q)", upstreamSHA, strings.TrimSpace(string(sha)))
	}
	dir, err := os.MkdirTemp("", "whippet-aa13-upstream-")
	if err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	harness, err := os.ReadFile("testdata/upstream/whippet_dispatch_harness_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	hp := filepath.Join(dir, "whippet_dispatch_harness_test.go")
	_ = os.WriteFile(hp, harness, 0o600)
	overlay, _ := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(src, "integration", "whippet_dispatch_harness_test.go"): hp}})
	op := filepath.Join(dir, "overlay.json")
	_ = os.WriteFile(op, overlay, 0o600)
	info, stop := filepath.Join(dir, "info.json"), filepath.Join(dir, "stop")
	goBin := os.Getenv("CORGI_GO")
	if goBin == "" {
		goBin = "/opt/homebrew/bin/go"
	}
	cmd := exec.Command(goBin, "test", "-overlay", op, "-count=1", "-timeout", "30m", "-run", "TestWhippetDispatchHarness", "-v", "./integration")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "PWD="+src, "GATEWAY_TEST_DATABASE_URL="+os.Getenv("TEST_DATABASE_URL"), "WHIPPET_HARNESS_INFO="+info, "WHIPPET_HARNESS_STOP="+stop)
	logf, _ := os.Create(filepath.Join(dir, "harness.log"))
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = os.WriteFile(stop, []byte("stop"), 0o600)
		select {
		case <-exited:
		case <-time.After(60 * time.Second):
			_ = cmd.Process.Kill()
		}
		if !t.Failed() {
			os.RemoveAll(dir)
		}
	})
	var d dispatchInfo
	for i := 0; i < 240; i++ {
		select {
		case <-exited:
			t.Fatalf("dispatch harness exited; see %s", logf.Name())
		default:
		}
		if raw, err := os.ReadFile(info); err == nil {
			if err := json.Unmarshal(raw, &d); err != nil {
				t.Fatal(err)
			}
			return d
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("dispatch harness did not start; see %s", logf.Name())
	return d
}

// ---- fixtures ---------------------------------------------------------------

type fakeLoader struct {
	mu    sync.Mutex
	tools map[string][]string
	refs  map[string][]string
}

func (l *fakeLoader) Load(_ context.Context, _ *sql.Tx, ref RunRef) (Task, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Task{Payload: json.RawMessage(`{"fixture":true}`), AllowedTools: l.tools[ref.RunID], AccountRefs: l.refs[ref.RunID], MaxDuration: 10 * time.Minute}, nil
}

type fakeApplier struct {
	mu   sync.Mutex
	got  map[string]json.RawMessage
	fail bool
}

func (a *fakeApplier) Apply(ctx context.Context, tx *sql.Tx, ref RunRef, output json.RawMessage) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail {
		return errors.New("applier refused")
	}
	if a.got == nil {
		a.got = map[string]json.RawMessage{}
	}
	a.got[ref.RunID] = output
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='succeeded',finished_at=now() WHERE id=$1`, ref.RunID)
	return err
}

type denv struct {
	*env
	d      dispatchInfo
	mgr    *Subprojects
	disp   *Dispatcher
	loader *fakeLoader
	apply  *fakeApplier
}

func newDenv(t *testing.T) *denv {
	t.Helper()
	d := startDispatchUpstream(t)
	db, ctx := newDB(t)
	vault, err := workspace.NewSecretVault(testKeyB64)
	if err != nil || vault == nil {
		t.Fatal("test vault", err)
	}
	e := &env{db: db, ctx: ctx, svc: agentaccess.NewService(db), vault: vault, up: d.upstreamInfo, proxy: newFaultProxy(t, d.Endpoint)}
	e.aad = func(sourceID, ref string) []byte {
		return []byte("whippet.agent-source-key.v1:" + sourceID + ":" + ref)
	}
	e.skills, _ = filepath.Abs("../../../../runtimes/worker/skills")
	ref := core.NewID()
	extra, _ := json.Marshal(ParentExtra{Project: d.Parent, AccessClient: d.AccessClient})
	if e.corgi, err = e.svc.CreateSource(ctx, superActor, agentaccess.CreateSourceInput{Kind: agentaccess.KindCorgi, Name: "corgi-sp6", Enabled: true, Roles: agentaccess.Roles,
		Config: agentaccess.SourceConfig{Endpoint: e.proxy.URL, CredentialRef: ref, Extra: extra}}); err != nil {
		t.Fatal(err)
	}
	nonce, sealed, err := vault.SealModelKey(e.aad(e.corgi.ID, ref), d.Token)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO agent_source_secrets(secret_ref,source_id,secret_version,nonce,ciphertext) VALUES($1,$2,1,$3,$4)`, ref, e.corgi.ID, nonce, sealed)
	if e.ext, err = e.svc.CreateSource(ctx, superActor, agentaccess.CreateSourceInput{Kind: agentaccess.KindExternal, Name: "ext", Enabled: true, Roles: agentaccess.Roles}); err != nil {
		t.Fatal(err)
	}
	x := &denv{env: e, d: d, loader: &fakeLoader{tools: map[string][]string{}, refs: map[string][]string{}}, apply: &fakeApplier{}}
	x.mgr = e.manager()
	t.Cleanup(x.mgr.Close)
	x.disp = x.newDispatcher(x.mgr)
	return x
}

func (x *denv) newDispatcher(m *Subprojects) *Dispatcher {
	return &Dispatcher{DB: x.db, Runtime: NewDispatchRuntime(m), Tasks: x.loader, Applier: x.apply,
		Requirements: map[string]string{"qa-author": "writer", "workspace-setup": "reviewer"},
		// The fixture's agents take {note_id}; Whippet's own Manifest schema is {task,context}.
		BuildInput:  func(string, string, json.RawMessage) any { return map[string]any{"note_id": "welcome"} },
		ResumeAfter: time.Millisecond, SendTimeout: 30 * time.Second}
}

func (x *denv) ctl(t *testing.T, path string, in any, out any) {
	t.Helper()
	body, _ := json.Marshal(in)
	resp, err := http.Post(x.d.Control+path, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

type counts struct{ Tasks, Dispatches, Reservations, Receipts int }

func (x *denv) counts(t *testing.T, child string) counts {
	t.Helper()
	var c counts
	x.ctl(t, "/counts", map[string]any{"child": child}, &c)
	return c
}

// ready creates a workspace choosing Corgi for both roles, lets Whippet create
// its subproject, and has the "Corgi administrator" enable requirement writer.
func (x *denv) ready(t *testing.T, name string) (ws, child string) {
	t.Helper()
	ws = x.workspace(t, name)
	x.assign(t, ws, &x.corgi.ID, &x.corgi.ID)
	if _, _, err := x.mgr.RecordIntent(x.ctx, ws); err != nil {
		t.Fatal(err)
	}
	if err := x.mgr.Process(x.ctx); err != nil {
		t.Fatal(err)
	}
	child = x.link(t, ws).ProjectID
	if child == "" {
		t.Fatal("no subproject created")
	}
	x.ctl(t, "/enable", map[string]any{"child": child, "name": "writer"}, nil)
	l, err := x.mgr.Reconcile(x.ctx, ws)
	if err != nil || (l.Status != LinkPartial && l.Status != LinkAvailable) {
		t.Fatalf("link not usable: %+v %v", l, err)
	}
	return ws, child
}

// linked only creates the workspace's subproject. Refusals that happen before
// any Gateway call do not need an enabled requirement (and an enabled one costs
// another Gateway instance in the fixture).
func (x *denv) linked(t *testing.T, name string) (ws, child string) {
	t.Helper()
	ws = x.workspace(t, name)
	x.assign(t, ws, &x.corgi.ID, &x.corgi.ID)
	if _, _, err := x.mgr.RecordIntent(x.ctx, ws); err != nil {
		t.Fatal(err)
	}
	if err := x.mgr.Process(x.ctx); err != nil {
		t.Fatal(err)
	}
	if child = x.link(t, ws).ProjectID; child == "" {
		t.Fatal("no subproject created")
	}
	return ws, child
}

// finish marks a Run done so the workspace may hold another active author Run
// (one per workspace); the attempt row is left as it is.
func (x *denv) finishRun(t *testing.T, run string) {
	t.Helper()
	mustExec(t, x.db, `UPDATE runs SET status='succeeded',finished_at=now() WHERE id=$1`, run)
}

func (x *denv) run(t *testing.T, ws string, role agentaccess.Role) string {
	t.Helper()
	id := core.NewID()
	mustExec(t, x.db, `INSERT INTO runs(id,script_snapshot,timeout_ms,kind,workspace_settings,workspace_id,script_origin,author_payload)
VALUES($1,'',60000,'author','{}',$2,'manual','{"skillId":"workspace-author","skillVersion":"1"}')`, id, ws)
	stage := agentaccess.Stage("script_trial")
	if role == agentaccess.RoleWorkspaceSetup {
		stage = "explore"
	}
	tx, err := x.db.BeginTx(x.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	snap, err := x.svc.ResolveRoute(x.ctx, tx, agentaccess.RouteRequest{WorkspaceID: ws, Role: role, Stage: stage})
	if err != nil {
		t.Fatal(err)
	}
	if snap.SourceKind != agentaccess.KindCorgi && snap.SourceKind != agentaccess.KindExternal {
		t.Fatalf("route kind %s", snap.SourceKind)
	}
	if _, err = x.svc.RecordDispatch(x.ctx, tx, id, snap, "sha256:"+core.ScriptHash(id)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return id
}

func (x *denv) sendPath(child string) string { return "POST /v1/projects/" + child + "/messages:send" }
func (x *denv) sends(child string) int       { return x.proxy.count(x.sendPath(child)) }

func (x *denv) runState(t *testing.T, id string) (status, errText string) {
	t.Helper()
	if err := x.db.QueryRowContext(x.ctx, `SELECT status,error FROM runs WHERE id=$1`, id).Scan(&status, &errText); err != nil {
		t.Fatal(err)
	}
	return
}

func (x *denv) auditCount(t *testing.T, action string) int {
	var n int
	if err := x.db.QueryRowContext(x.ctx, `SELECT count(*) FROM agent_audit WHERE action=$1`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func must(t *testing.T) func(AttemptView, error) AttemptView {
	return func(v AttemptView, err error) AttemptView {
		t.Helper()
		if err != nil {
			t.Fatalf("view %+v: %v", v, err)
		}
		return v
	}
}

func wantRefused(t *testing.T, x *denv, run, child, reason, gap string) {
	t.Helper()
	v, err := x.disp.Dispatch(x.ctx, run)
	v = must(t)(v, err)
	if v.State != "closed" || v.Outcome != "failed" || !strings.HasPrefix(v.Progress.Reason, reason) || v.Progress.Gap != gap || v.Progress.TaskID != "" {
		t.Fatalf("want refusal %s/%s, got %+v", reason, gap, v)
	}
	if status, e := x.runState(t, run); status != "failed" || !strings.HasPrefix(e, reason) {
		t.Fatalf("run %s %q", status, e)
	}
	if x.sends(child) != 0 || x.counts(t, child) != (counts{}) {
		t.Fatalf("a refusal must not send: sends=%d counts=%+v", x.sends(child), x.counts(t, child))
	}
	// A second pass neither sends nor opens another attempt.
	if err := x.disp.Tick(x.ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = x.db.QueryRowContext(x.ctx, `SELECT count(*) FROM dispatch_attempts WHERE run_id=$1`, run).Scan(&n)
	if n != 1 || x.sends(child) != 0 {
		t.Fatalf("attempts=%d sends=%d", n, x.sends(child))
	}
}

// ---- T15: dispatch, binding, tasks, no cross-case --------------------------------

func TestT15DifferentSubprojectsDifferentAgents(t *testing.T) {
	x := newDenv(t)
	wsA, a := x.ready(t, "alpha")
	wsB, b := x.ready(t, "beta")
	// Subproject B serves requirement writer through another publication on another provider.
	x.ctl(t, "/rebind", map[string]any{"child": b, "name": "writer", "alias": "alternate"}, nil)
	runA, runB := x.run(t, wsA, agentaccess.RoleQAAuthor), x.run(t, wsB, agentaccess.RoleQAAuthor)
	va := must(t)(x.disp.Dispatch(x.ctx, runA))
	vb := must(t)(x.disp.Dispatch(x.ctx, runB))
	for _, v := range []AttemptView{va, vb} {
		p := v.Progress
		if p.Phase != PhaseAccepted || p.TaskID == "" || p.ContextID == "" || p.BindingID == "" || p.NativeState == "" || p.A2AState != "" || v.State != "running" {
			t.Fatalf("accepted view: %+v", v)
		}
		if p.Requirement != "writer" || p.SourceID != x.corgi.ID || p.Executor.Verified || p.Executor.Gap != GapG4 {
			t.Fatalf("source identity / executor: %+v", p)
		}
	}
	if va.Progress.BindingID == vb.Progress.BindingID || va.Progress.TaskID == vb.Progress.TaskID || va.Progress.MessageID == vb.Progress.MessageID {
		t.Fatalf("subprojects must not share binding/task/message: %+v %+v", va.Progress, vb.Progress)
	}
	if va.Progress.ProjectID != a || vb.Progress.ProjectID != b {
		t.Fatalf("stored subproject: %s %s", va.Progress.ProjectID, vb.Progress.ProjectID)
	}
	for _, child := range []string{a, b} {
		if c := x.counts(t, child); c.Tasks != 1 || c.Dispatches != 1 {
			t.Fatalf("%s gateway counts %+v", child, c)
		}
	}
	// The stored row: task, context, source identity and transport state.
	var taskID, transport, remote string
	if err := x.db.QueryRowContext(x.ctx, `SELECT a.remote_task_id,d.transport_state,d.remote::text FROM dispatch_attempts a JOIN agent_dispatches d USING(run_id) WHERE a.run_id=$1`, runA).Scan(&taskID, &transport, &remote); err != nil {
		t.Fatal(err)
	}
	if taskID != va.Progress.TaskID || transport != "sent" || !strings.Contains(remote, va.Progress.ContextID) {
		t.Fatalf("stored: %s %s %s", taskID, transport, remote)
	}
	if status, _ := x.runState(t, runA); status != "running" {
		t.Fatalf("run %s", status)
	}
	// Same messageId in two subprojects: two tasks. Replay in one: the same task, no second dispatch.
	same := corgisdk.SendMessageRequest{Message: corgisdk.Message{MessageID: "same-message", Role: corgisdk.RoleUser, Parts: []corgisdk.Part{corgisdk.NewDataPart(map[string]any{"note_id": "welcome"})}}}
	ids := map[string]string{}
	for _, c := range [][2]string{{wsA, a}, {wsB, b}} {
		lease, err := x.disp.Runtime.Acquire(x.ctx, c[0])
		if err != nil {
			t.Fatal(err)
		}
		task, err := lease.Invoke(x.ctx, "writer", same)
		if err != nil {
			t.Fatal(err)
		}
		again, err := lease.Invoke(x.ctx, "writer", same)
		lease.Release()
		if err != nil || again.ID != task.ID {
			t.Fatalf("replay: %v %v", again, err)
		}
		ids[c[1]] = task.ID
	}
	if ids[a] == ids[b] {
		t.Fatal("same messageId crossed subprojects")
	}
	for _, child := range []string{a, b} {
		if c := x.counts(t, child); c.Tasks != 2 || c.Dispatches != 2 {
			t.Fatalf("replay created a second task: %s %+v", child, c)
		}
	}
	// G1 live: only the publication alias reads the task. Whippet has no alias and does not guess one.
	var r struct{ Status int }
	x.ctl(t, "/task", map[string]any{"child": b, "alias": "writer", "task": vb.Progress.TaskID}, &r)
	if r.Status != 404 {
		t.Fatalf("by requirement name: %d", r.Status)
	}
	x.ctl(t, "/task", map[string]any{"child": b, "alias": "alternate", "task": vb.Progress.TaskID}, &r)
	if r.Status != 200 {
		t.Fatalf("by alias: %d", r.Status)
	}
	// Real Worker finishes the task; Whippet cannot read it back (G1) and says so.
	x.ctl(t, "/finish", map[string]any{"child": a, "task": va.Progress.TaskID}, nil)
	q, err := x.disp.Query(x.ctx, runA)
	if err != nil || q.Blocked == nil || q.Blocked.Gap != GapG1 || q.Blocked.Reason != ReasonTaskQueryBlocked || q.State == "closed" {
		t.Fatalf("query must be blocked, not guessed: %+v %v", q, err)
	}
	// Dispatching the same Run again returns the same attempt and does not send.
	before := x.sends(a)
	again, err := x.disp.Dispatch(x.ctx, runA)
	if err != nil || again.AttemptID != va.AttemptID || x.sends(a) != before {
		t.Fatalf("re-dispatch: %+v %v sends %d→%d", again, err, before, x.sends(a))
	}
}

// Binding refresh: a requirement moved to another publication is picked up by
// the next Run; the accepted task keeps its binding.
func TestT15BindingRefresh(t *testing.T) {
	x := newDenv(t)
	ws, child := x.ready(t, "refresh")
	first := must(t)(x.disp.Dispatch(x.ctx, x.run(t, ws, agentaccess.RoleQAAuthor)))
	x.finishRun(t, first.RunID)
	x.ctl(t, "/rebind", map[string]any{"child": child, "name": "writer", "alias": "alternate"}, nil)
	second := must(t)(x.disp.Dispatch(x.ctx, x.run(t, ws, agentaccess.RoleQAAuthor)))
	f, s := first.Progress, second.Progress
	if s.Phase != PhaseAccepted || f.TaskID == s.TaskID || (f.BindingID == s.BindingID && f.BindingRevision >= s.BindingRevision) {
		t.Fatalf("binding not refreshed: %+v → %+v", f, s)
	}
	stored := must(t)(x.disp.Query(x.ctx, first.RunID))
	if stored.Progress.BindingRevision != f.BindingRevision {
		t.Fatal("accepted task lost its original binding")
	}
}

// ---- budget and price: never resent, traceId kept ---------------------------------

func TestT15BudgetAndPrice(t *testing.T) {
	x := newDenv(t)
	for _, c := range []struct {
		name, currency, reason string
		status                 int
		limit                  string
	}{
		{"budget", "", ReasonBudget, 409, "124"},
		{"price", "USD", ReasonPrice, 403, "10000"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ws, child := x.ready(t, c.name)
			x.ctl(t, "/budget", map[string]any{"scope": "child", "subject": child, "mode": "hard", "limit": c.limit, "currency": c.currency, "version": 0}, nil)
			run := x.run(t, ws, agentaccess.RoleQAAuthor)
			v, err := x.disp.Dispatch(x.ctx, run)
			v = must(t)(v, err)
			p := v.Progress
			if v.State != "closed" || v.Outcome != "failed" || p.Reason != c.reason || p.HTTPStatus != c.status || p.Phase != PhaseRejected || p.TaskID != "" || p.Exposed {
				t.Fatalf("rejection: %+v", v)
			}
			t.Logf("traceId=%q status=%d reason=%s", p.TraceID, p.HTTPStatus, p.Reason)
			if p.TraceID == "" {
				t.Errorf("traceId lost")
			}
			if status, e := x.runState(t, run); status != "failed" || e != c.reason {
				t.Fatalf("run %s %q", status, e)
			}
			// No resend, no new attempt, nothing on the Gateway.
			for i := 0; i < 2; i++ {
				if err := x.disp.Tick(x.ctx); err != nil {
					t.Fatal(err)
				}
			}
			if x.sends(child) != 1 || x.counts(t, child) != (counts{}) {
				t.Fatalf("sends=%d counts=%+v", x.sends(child), x.counts(t, child))
			}
		})
	}
}

// ---- unknown result, 429, restart ------------------------------------------------

func TestUnknownResultReplaysSameMessage(t *testing.T) {
	x := newDenv(t)
	ws, child := x.ready(t, "lost")
	run := x.run(t, ws, agentaccess.RoleQAAuthor)
	x.proxy.set(x.sendPath(child), &fault{drop: true, left: 1}) // Gateway accepts, response is cut
	v := must(t)(x.disp.Dispatch(x.ctx, run))
	if v.Progress.Phase != PhaseUnknown || !v.Progress.Exposed || v.State != "leased" || v.Progress.TaskID != "" {
		t.Fatalf("unknown result: %+v", v)
	}
	if c := x.counts(t, child); c.Tasks != 1 {
		t.Fatalf("the Gateway should have accepted the first request: %+v", c)
	}
	// Query/cancel of this attempt are blocked, not guessed.
	if q, _ := x.disp.Query(x.ctx, run); q.Blocked == nil || q.Blocked.Gap != GapG1 {
		t.Fatalf("query: %+v", q)
	}
	// "Restart": a second manager and dispatcher replay with the stored messageId.
	m2 := x.manager()
	defer m2.Close()
	d2 := x.newDispatcher(m2)
	time.Sleep(20 * time.Millisecond)
	if err := d2.ResumeStale(x.ctx); err != nil {
		t.Fatal(err)
	}
	after := must(t)(d2.Query(x.ctx, run))
	if after.Progress.Phase != PhaseAccepted || after.Progress.MessageID != v.Progress.MessageID || after.Progress.TaskID == "" {
		t.Fatalf("replay: %+v", after)
	}
	if c := x.counts(t, child); c.Tasks != 1 || c.Dispatches != 1 {
		t.Fatalf("replay must not create a second task: %+v", c)
	}
	if x.sends(child) != 2 {
		t.Fatalf("sends=%d", x.sends(child))
	}
	// Binding moved after an unknown result: never resend under the new binding.
	x.ctl(t, "/finish", map[string]any{"child": child, "task": after.Progress.TaskID}, nil) // free the worker slot
	x.finishRun(t, run)
	run2 := x.run(t, ws, agentaccess.RoleQAAuthor)
	x.proxy.set(x.sendPath(child), &fault{drop: true, left: 1})
	v2 := must(t)(x.disp.Dispatch(x.ctx, run2))
	x.ctl(t, "/rebind", map[string]any{"child": child, "name": "writer", "alias": "alternate"}, nil)
	time.Sleep(20 * time.Millisecond)
	sent := x.sends(child)
	if err := x.disp.ResumeStale(x.ctx); err != nil {
		t.Fatal(err)
	}
	r := must(t)(x.disp.Query(x.ctx, run2))
	if r.Progress.Phase != PhaseReconciling || r.Progress.Reason != ReasonBindingChanged || r.Progress.Gap != GapG1 || r.State != "reconciling" || x.sends(child) != sent {
		t.Fatalf("binding moved: %+v (sends %d→%d) first=%+v", r, sent, x.sends(child), v2.Progress)
	}
}

func TestRateLimitedWaitsThenReusesMessage(t *testing.T) {
	x := newDenv(t)
	ws, child := x.ready(t, "limited")
	run := x.run(t, ws, agentaccess.RoleQAAuthor)
	x.proxy.set(x.sendPath(child), &fault{status: 429, retryAfter: "2", left: 1})
	v := must(t)(x.disp.Dispatch(x.ctx, run))
	if v.Progress.Phase != PhaseRetryWait || v.Progress.RetryAt == nil || v.Progress.Exposed || x.counts(t, child).Tasks != 0 {
		t.Fatalf("429: %+v", v)
	}
	time.Sleep(20 * time.Millisecond)
	if err := x.disp.ResumeStale(x.ctx); err != nil || x.sends(child) != 1 {
		t.Fatalf("resent before Retry-After: sends=%d err=%v", x.sends(child), err)
	}
	time.Sleep(2200 * time.Millisecond)
	if err := x.disp.ResumeStale(x.ctx); err != nil {
		t.Fatal(err)
	}
	after := must(t)(x.disp.Query(x.ctx, run))
	if after.Progress.Phase != PhaseAccepted || after.Progress.MessageID != v.Progress.MessageID || x.counts(t, child).Tasks != 1 || x.sends(child) != 2 {
		t.Fatalf("after wait: %+v sends=%d", after, x.sends(child))
	}
}

func TestRestartSendsPreparedAttemptOnce(t *testing.T) {
	x := newDenv(t)
	ws, child := x.ready(t, "restart")
	run := x.run(t, ws, agentaccess.RoleQAAuthor)
	att, view, err := x.disp.prepare(x.ctx, run) // process dies right after the attempt is stored
	if err != nil || att == nil || view.Progress.Phase != PhasePrepared || x.sends(child) != 0 {
		t.Fatalf("prepare: %+v %v", view, err)
	}
	m2 := x.manager()
	defer m2.Close()
	d2 := x.newDispatcher(m2)
	time.Sleep(20 * time.Millisecond)
	for i := 0; i < 2; i++ {
		if err := d2.ResumeStale(x.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if x.sends(child) != 1 || x.counts(t, child).Tasks != 1 {
		t.Fatalf("sends=%d counts=%+v", x.sends(child), x.counts(t, child))
	}
	if q := must(t)(d2.Query(x.ctx, run)); q.Progress.MessageID != view.Progress.MessageID || q.Progress.Phase != PhaseAccepted {
		t.Fatalf("after restart: %+v", q)
	}
}

// ---- refusals: nothing is sent, no secret is handed over ---------------------------

func TestRefusalsNeverSend(t *testing.T) {
	x := newDenv(t)

	t.Run("tools need a Corgi grant (G3)", func(t *testing.T) {
		ws, child := x.linked(t, "tools")
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		x.loader.tools[run] = []string{"read_draft"}
		wantRefused(t, x, run, child, ReasonToolsBlocked, GapG3)
	})
	t.Run("credentials for the agent (G4)", func(t *testing.T) {
		ws, child := x.linked(t, "creds")
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		x.loader.refs[run] = []string{"account-1"}
		wantRefused(t, x, run, child, ReasonCredentialsBlocked, GapG4)
	})
	t.Run("assignment moved to another source", func(t *testing.T) {
		ws, child := x.linked(t, "moved")
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		x.assign(t, ws, &x.corgi.ID, &x.ext.ID)
		wantRefused(t, x, run, child, ReasonAssignmentChanged, "")
	})
	t.Run("grant revoked", func(t *testing.T) {
		ws, child := x.linked(t, "revoked")
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		if err := x.svc.SetGrants(x.ctx, superActor, x.corgi.ID, ws, nil); err != nil {
			t.Fatal(err)
		}
		wantRefused(t, x, run, child, ReasonGrantRevoked, "")
	})
	mainWS, mainChild := x.ready(t, "main")
	t.Run("wrong principal", func(t *testing.T) {
		ws, child := mainWS, mainChild
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		other := NewSubprojects(x.db, func(context.Context, string, string) (string, error) { return x.d.OtherToken, nil }, x.skills)
		defer other.Close()
		d2 := x.newDispatcher(other)
		v, err := d2.Dispatch(x.ctx, run)
		t.Logf("other key: %+v %v", v.Progress, err)
		if err != nil || v.State != "closed" || !strings.HasPrefix(v.Progress.Reason, ReasonNoAccess) {
			t.Fatalf("other principal must be refused: %+v %v", v, err)
		}
		if x.sends(child) != 0 || x.counts(t, child) != (counts{}) {
			t.Fatal("the wrong principal reached the subproject")
		}
	})
	t.Run("requirement not configured", func(t *testing.T) {
		run := x.run(t, mainWS, agentaccess.RoleWorkspaceSetup) // requirement reviewer was never enabled
		wantRefused(t, x, run, mainChild, ReasonUnavailable, "")
	})
	t.Run("subproject disabled by Corgi", func(t *testing.T) {
		run := x.run(t, mainWS, agentaccess.RoleQAAuthor)
		x.ctl(t, "/toggle", map[string]any{"child": mainChild, "alias": "", "enabled": false}, nil)
		wantRefused(t, x, run, mainChild, ReasonUnavailable, "")
	})
	t.Run("evidence and credential paths", func(t *testing.T) {
		for _, err := range []error{RefuseEvidence(), RefuseCredentials()} {
			b, ok := IsBlocked(err)
			if !ok || b.Gap != GapG4 {
				t.Fatalf("%v", err)
			}
		}
	})
	if n, m := x.auditCount(t, "corgi.dispatch_refused"), x.auditCount(t, "corgi.attempt_closed"); n < 4 || m < 3 {
		t.Fatalf("refusals must be audited: refused=%d closed=%d", n, m)
	}
}

// ---- cancel -----------------------------------------------------------------

func TestCancel(t *testing.T) {
	x := newDenv(t)
	ws, child := x.ready(t, "cancel")
	t.Run("not sent yet", func(t *testing.T) {
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		att, _, err := x.disp.prepare(x.ctx, run)
		if err != nil || att == nil {
			t.Fatal(err)
		}
		v, err := x.disp.Cancel(x.ctx, run, "user")
		if err != nil || v.State != "closed" || v.Outcome != "cancelled" || v.Blocked != nil {
			t.Fatalf("%+v %v", v, err)
		}
		time.Sleep(20 * time.Millisecond)
		if err := x.disp.ResumeStale(x.ctx); err != nil || x.sends(child) != 0 {
			t.Fatalf("sent after cancel: %d %v", x.sends(child), err)
		}
		if s, _ := x.runState(t, run); s != "cancelled" {
			t.Fatalf("run %s", s)
		}
		// The send step itself also stops on a recorded intent.
		run2 := x.run(t, ws, agentaccess.RoleQAAuthor)
		att2, _, _ := x.disp.prepare(x.ctx, run2)
		mustExec(t, x.db, `UPDATE dispatch_attempts SET progress=jsonb_set(progress,'{corgi,cancelIntent}','"race"') WHERE attempt_id=$1`, att2.ID)
		v2, err := x.disp.send(x.ctx, *att2)
		if err != nil || v2.Outcome != "cancelled" || x.sends(child) != 0 {
			t.Fatalf("send after intent: %+v %v sends=%d", v2, err, x.sends(child))
		}
	})
	t.Run("after Corgi accepted it (G1)", func(t *testing.T) {
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		v := must(t)(x.disp.Dispatch(x.ctx, run))
		c, err := x.disp.Cancel(x.ctx, run, "user")
		if err != nil || c.Blocked == nil || c.Blocked.Gap != GapG1 || c.Blocked.Reason != ReasonCancelBlocked || c.State != "cancelling" || c.Progress.CancelIntent != "user" {
			t.Fatalf("cancel: %+v %v", c, err)
		}
		if s, _ := x.runState(t, run); s != "cancelling" {
			t.Fatalf("run %s", s)
		}
		// The worker still finishes the remote task; a later result never overrides the cancel.
		x.ctl(t, "/finish", map[string]any{"child": child, "task": v.Progress.TaskID}, nil)
		mustExec(t, x.db, `UPDATE dispatch_attempts SET deadline_at=now()-interval '1 second' WHERE run_id=$1`, run)
		if err := x.disp.Tick(x.ctx); err != nil {
			t.Fatal(err)
		}
		q := must(t)(x.disp.Query(x.ctx, run))
		if q.State != "closed" || q.Outcome != "cancelled" {
			t.Fatalf("after deadline: %+v", q)
		}
		if s, _ := x.runState(t, run); s != "cancelled" {
			t.Fatalf("run %s", s)
		}
	})
	t.Run("cancel before any attempt", func(t *testing.T) {
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		v, err := x.disp.Cancel(x.ctx, run, "user")
		if err != nil || v.Outcome != "cancelled" {
			t.Fatalf("%+v %v", v, err)
		}
		if err := x.disp.Tick(x.ctx); err != nil || x.counts(t, child).Tasks > 1 {
			t.Fatalf("a cancelled Run was sent: %v", err)
		}
	})
}

// ---- collection, synthetic: the real Gateway cannot be read back (G1) ------------------

func TestCollectWithSyntheticTerminalTask(t *testing.T) {
	x := newDenv(t)
	ws, _ := x.ready(t, "collect")
	mk := func(t *testing.T) (attemptRow, string) {
		run := x.run(t, ws, agentaccess.RoleQAAuthor)
		att, _, err := x.disp.prepare(x.ctx, run)
		if err != nil || att == nil {
			t.Fatal(err)
		}
		return *att, run
	}
	done := func(state string, out any) *corgisdk.Task {
		return &corgisdk.Task{ID: "task-" + core.NewID(), ContextID: "ctx-1", Status: corgisdk.TaskStatus{State: corgisdk.TaskState(state)}, Output: out}
	}
	t.Run("completed candidate reaches the applier", func(t *testing.T) {
		att, run := mk(t)
		v, err := x.disp.accepted(x.ctx, att, done("completed", map[string]any{"candidate": map[string]any{"n": 1}}))
		if err != nil || v.Outcome != "succeeded" || string(x.apply.got[run]) != `{"n":1}` {
			t.Fatalf("%+v %v %s", v, err, x.apply.got[run])
		}
	})
	t.Run("A2A vocabulary is converted apart from native", func(t *testing.T) {
		att, _ := mk(t)
		v, err := x.disp.accepted(x.ctx, att, done("TASK_STATE_FAILED", nil))
		if err != nil || v.Outcome != "failed" || v.Progress.A2AState != "TASK_STATE_FAILED" || v.Progress.NativeState != "" {
			t.Fatalf("%+v %v", v, err)
		}
	})
	t.Run("invalid output fails", func(t *testing.T) {
		att, _ := mk(t)
		v, err := x.disp.accepted(x.ctx, att, done("completed", map[string]any{"other": 1}))
		if err != nil || v.Outcome != "failed" || v.Progress.Reason != ReasonOutputInvalid {
			t.Fatalf("%+v %v", v, err)
		}
	})
	t.Run("applier refusal fails the attempt", func(t *testing.T) {
		x.apply.fail = true
		defer func() { x.apply.fail = false }()
		att, run := mk(t)
		v, err := x.disp.accepted(x.ctx, att, done("completed", map[string]any{"candidate": map[string]any{"n": 2}}))
		if s, _ := x.runState(t, run); err != nil || v.Outcome != "failed" || s != "failed" {
			t.Fatalf("%+v %v %s", v, err, s)
		}
	})
	t.Run("a cancel intent beats a late success", func(t *testing.T) {
		att, run := mk(t)
		mustExec(t, x.db, `UPDATE dispatch_attempts SET progress=jsonb_set(progress,'{corgi,cancelIntent}','"user"') WHERE attempt_id=$1`, att.ID)
		v, err := x.disp.accepted(x.ctx, att, done("completed", map[string]any{"candidate": map[string]any{"n": 3}}))
		if s, _ := x.runState(t, run); err != nil || v.Outcome != "cancelled" || s != "cancelled" || x.apply.got[run] != nil {
			t.Fatalf("%+v %v %s", v, err, s)
		}
	})
}

// ---- coexistence ---------------------------------------------------------------

func TestCorgiDownDoesNotStopOtherSources(t *testing.T) {
	x := newDenv(t)
	wsC, child := x.ready(t, "corgi")
	wsE := x.workspace(t, "external")
	x.assign(t, wsE, &x.ext.ID, &x.ext.ID)
	runC, runE := x.run(t, wsC, agentaccess.RoleQAAuthor), x.run(t, wsE, agentaccess.RoleQAAuthor)
	x.proxy.set(x.sendPath(child), &fault{status: 503, left: -1})
	v := must(t)(x.disp.Dispatch(x.ctx, runC))
	if v.Progress.Phase != PhaseUnknown || v.State != "leased" {
		t.Fatalf("503: %+v", v)
	}
	if err := x.disp.Tick(x.ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = x.db.QueryRowContext(x.ctx, `SELECT count(*) FROM dispatch_attempts WHERE run_id=$1`, runE).Scan(&n)
	if s, _ := x.runState(t, runE); s != "queued" || n != 0 {
		t.Fatalf("external Run touched by the Corgi dispatcher: %s attempts=%d", s, n)
	}
	// The external source still routes: its Run was admitted above and is left for its own consumer.
	if _, err := x.disp.Dispatch(x.ctx, runE); err == nil || !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("Corgi dispatcher accepted an external Run: %v", err)
	}
}
