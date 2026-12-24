//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/kywk/rudy/rudytest"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

// AA-13 wiring on real PostgreSQL and the real author pipeline. The Gateway is
// a stand-in here: this test is
// about acceptance routing, the task snapshot, refusals and the result applier.

type stubRuntime struct{ sends *int }

func (r stubRuntime) Acquire(context.Context, string, corgi.Progress) (corgi.DispatchLease, error) {
	return stubLease{r.sends}, nil
}

type stubLease struct{ sends *int }

func (l stubLease) SendMessage(_ context.Context, progress corgi.Progress) (*corgi.RemoteTask, error) {
	*l.sends++
	if progress.Alias == "qa-author" {
		return &corgi.RemoteTask{ID: "task-draft", State: "TASK_STATE_COMPLETED", Executor: corgi.Executor{Verified: true}, Output: map[string]any{"candidate": map[string]any{"message": "已加入標題檢查。", "script": "await page.title();", "requestValidation": false}}}, nil
	}
	return &corgi.RemoteTask{ID: "task-stub", State: "TASK_STATE_COMPLETED", Executor: corgi.Executor{Verified: true},
		Output: map[string]any{"proposal": map[string]any{"message": "範圍已確認。"}}}, nil
}

func (stubLease) Snapshot(context.Context, corgi.Progress, bool) (*corgi.RemoteTask, error) {
	panic("unexpected task lookup")
}

func newCorgiFlow(t *testing.T) (*bridgeFlow, string) {
	return corgiFlowAt(t, "http://127.0.0.1:9", "prj_stub")
}
func corgiFlowAt(t *testing.T, endpoint, project string) (*bridgeFlow, string) {
	t.Helper()
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})
	ws, err := p.WorkspaceService.CreateWorkspace(ctx, "Corgi flow")
	if err != nil {
		t.Fatal(err)
	}
	router := agentaccess.NewService(p.DB)
	p.AgentRouter = router
	p.WithAuthor()
	p.Subprojects = corgi.NewSubprojects(p.DB, nil)
	super := agentaccess.Actor{ID: "fx-super", Site: core.SuperAdmin}
	extra, _ := json.Marshal(corgi.ParentExtra{Project: "testing", AccessClient: "ac_erp"})
	src, err := router.CreateSource(ctx, super, agentaccess.CreateSourceInput{Kind: agentaccess.KindCorgi, Name: "corgi", Enabled: true, Roles: agentaccess.Roles,
		Config: agentaccess.SourceConfig{Endpoint: endpoint, CredentialRef: core.NewID(), Extra: extra}})
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"workspace-setup", "qa-author"} {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,$3)`, src.ID, ws.ID, role); err != nil {
			t.Fatal(err)
		}
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO role_assignments(workspace_id,role,source_id,state) VALUES($1,$2,$3,'assigned')`, ws.ID, role, src.ID); err != nil {
			t.Fatal(err)
		}
	}
	// The workspace's subproject mapping (AA-12 creates it for real).
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO corgi_links(workspace_id,source_id,parent_project_id,external_project_id,create_key,create_payload,project_id,status)
 VALUES($1,$2,'testing',$3,$4,'{}',$5,'available')`, ws.ID, src.ID, corgi.ExternalProjectID(ws.ID), core.NewID(), project); err != nil {
		t.Fatal(err)
	}
	return &bridgeFlow{p: p, ctx: ctx, ws: ws, src: src.ID, super: super}, src.ID
}

func TestCorgiRouteIsAcceptedAndQueuedForTheDispatcher(t *testing.T) {
	f, _ := newCorgiFlow(t)
	run := f.interview(t, "請確認設定範圍。")
	var kind, exec string
	var inst sql.NullString
	if err := f.p.DB.QueryRowContext(f.ctx, `SELECT source_kind,execution,instance_id::text FROM agent_dispatches WHERE run_id=$1`, run).Scan(&kind, &exec, &inst); err != nil {
		t.Fatal(err)
	}
	if kind != "corgi" || exec != "managed" || inst.Valid || f.runState(t, run) != "queued" {
		t.Fatalf("route %s %s %v status=%s", kind, exec, inst, f.runState(t, run))
	}
	sends := 0
	d := f.p.corgiDispatcher()
	d.Runtime = stubRuntime{&sends}

	v, err := d.Dispatch(f.ctx, run)
	if err != nil || v.State != "closed" || v.Outcome != "succeeded" || sends != 1 || v.Progress.TaskID != "task-stub" || v.Progress.A2AState != "TASK_STATE_COMPLETED" {
		t.Fatalf("%+v %v sends=%d", v, err, sends)
	}
	if st := f.runState(t, run); st != "succeeded" || f.assistantMessages(t) != 1 {
		t.Fatalf("run %s messages=%d", st, f.assistantMessages(t))
	}
	// Dispatching again neither sends nor applies a second time.
	again, err := d.Dispatch(f.ctx, run)
	if err != nil || again.AttemptID != v.AttemptID || sends != 1 || f.assistantMessages(t) != 1 {
		t.Fatalf("%+v %v sends=%d messages=%d", again, err, sends, f.assistantMessages(t))
	}
}

// Rudy's signed fixture publishes only "summary". Keep the business role on
// the attempt and select that fixture alias at the test runtime boundary.
type fixtureRuntime struct {
	corgi.DispatchRuntime
	alias string
}

func (r fixtureRuntime) Acquire(ctx context.Context, ws string, p corgi.Progress) (corgi.DispatchLease, error) {
	p.Alias = r.alias
	return r.DispatchRuntime.Acquire(ctx, ws, p)
}
func managedFlow(t *testing.T) (*bridgeFlow, *corgi.Dispatcher, *rudytest.Corgi, string) {
	t.Helper()
	g := rudytest.NewCorgi(t)
	s := g.Source()
	f, _ := corgiFlowAt(t, s.Endpoint, s.Corgi.ProjectID)
	f.p.Subprojects = corgi.NewSubprojects(f.p.DB, func(ctx context.Context, _, _ string) (string, error) {
		return s.Runtime.Credentials.Resolve(ctx, s.CredentialRef)
	})
	d := f.p.corgiDispatcher()
	d.Runtime = fixtureRuntime{d.Runtime, s.Corgi.Alias}
	return f, d, g, f.interview(t, "確認測試範圍")
}

func TestCorgiPauseAfterLastRefreshBlocksSend(t *testing.T) {
	f, d, g, run := managedFlow(t)
	g.Pause()
	v, err := d.Dispatch(f.ctx, run)
	if err != nil || v.Progress.Phase != corgi.PhaseRefused || v.Progress.Reason != corgi.ReasonUnavailable+":alias_paused" || g.Count(rudytest.Send) != 0 {
		t.Fatal(err, v.Progress.Phase, v.Progress.Reason)
	}
}

func TestCorgiRejectedTaskNeverResent(t *testing.T) {
	for _, name := range []string{"accepted", "lost"} {
		t.Run(name, func(t *testing.T) {
			f, d, g, run := managedFlow(t)
			g.Reply(rudytest.CorgiReply{TaskReply: rudytest.TaskReply{State: "TASK_STATE_REJECTED"}})
			lookups := 0
			if name == "lost" {
				lookups = 1
				g.Fail(rudytest.Send, rudytest.LoseResponse())
			}
			v, err := d.Dispatch(f.ctx, run)
			if err != nil || v.Progress.MessageID == "" || g.Count(rudytest.Send) != 1 {
				t.Fatal("initial send", err, v.Progress.Phase, v.Progress.Reason)
			}
			if lookups == 1 && (v.Progress.Phase != corgi.PhaseUnknown || !v.Progress.Exposed || v.Progress.RetryAt != nil) {
				t.Fatal("expected lookup only", v.Progress.Phase)
			}
			g.Pause()
			if _, err := f.p.DB.ExecContext(f.ctx, `UPDATE corgi_links SET status='unavailable' WHERE workspace_id=$1`, f.ws.ID); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := d.Tick(f.ctx); err != nil {
					t.Fatal(err)
				}
			}
			again, err := d.Dispatch(f.ctx, run)
			if err != nil || again.State != "closed" || again.Progress.Phase != corgi.PhaseRejected || again.Progress.MessageID != v.Progress.MessageID || again.Progress.TaskID != g.TaskIDs()[0] || g.Count(rudytest.Send) != 1 || g.Count(rudytest.Lookup) != lookups || f.runState(t, run) != "failed" || f.assistantMessages(t) != 0 {
				t.Fatal("rejection must be terminal", err, again.State, again.Progress.Phase, g.Count(rudytest.Send), g.Count(rudytest.Lookup))
			}
		})
	}
}

func TestCorgiRudyResume(t *testing.T) {
	f, d, g, run := managedFlow(t)
	g.Reply(rudytest.CorgiReply{TaskReply: rudytest.TaskReply{Data: []byte(`{"proposal":{"message":"範圍已確認。"}}`)}})
	v, err := d.Dispatch(f.ctx, run)
	if err != nil || v.Progress.TaskID == "" || v.Progress.ContextID != "" {
		t.Fatal(err, v.Progress.Phase)
	}
	var id string
	if err = f.p.DB.QueryRowContext(f.ctx, `UPDATE dispatch_attempts SET progress=jsonb_set(progress,'{corgi,contextId}','"legacy"') WHERE attempt_id=$1 RETURNING remote_task_id`, v.AttemptID).Scan(&id); err != nil || id != v.Progress.TaskID {
		t.Fatal(err, id)
	}
	before := len(g.Requests())
	for _, field := range []string{"version", "child"} {
		p := v.Progress
		p.TaskID = ""
		p.Exposed = false
		if field == "version" {
			p.SourceVersion++
		} else {
			p.ProjectID += "x"
		}
		if _, err := d.Runtime.Acquire(f.ctx, f.ws.ID, p); err == nil || err.Error() != corgi.ReasonPrincipal || len(g.Requests()) != before {
			t.Fatal("invalid binding", field, err)
		}
	}
	g.Pause()
	g.Fail(rudytest.Keys, rudytest.Unavailable(), rudytest.Unavailable())
	for _, delay := range []time.Duration{time.Second, 2 * time.Second} {
		start := time.Now()
		v, err = d.Query(f.ctx, run)
		if err != nil || v.Progress.Phase != corgi.PhaseAccepted || v.Progress.RetryAt == nil || v.Progress.RetryAt.Before(start.Add(delay)) || v.Progress.Reason != "receipt_keys_unavailable" || v.Progress.Executor.Verified {
			t.Fatal("key outage", err, v.Progress.Phase)
		}
		if _, err = f.p.DB.ExecContext(f.ctx, `UPDATE dispatch_attempts SET corgi_due=now() WHERE attempt_id=$1`, v.AttemptID); err != nil {
			t.Fatal(err)
		}
	}
	v, err = d.Query(f.ctx, run)
	if err != nil || v.Outcome != "succeeded" || !v.Progress.Executor.Verified || g.Count(rudytest.Send) != 1 {
		t.Fatal("resume", err, v.Outcome, v.Progress.Reason)
	}
	var old string
	if err = f.p.DB.QueryRowContext(f.ctx, `SELECT progress#>>'{corgi,contextId}' FROM dispatch_attempts WHERE attempt_id=$1`, v.AttemptID).Scan(&old); err != nil || old != "legacy" {
		t.Fatal(err, old)
	}
}

func TestCorgiRudyMissing(t *testing.T) {
	f, d, g, run := managedFlow(t)
	g.Fail(rudytest.Send, rudytest.Disconnect())
	v, err := d.Dispatch(f.ctx, run)
	if err != nil || v.Progress.Phase != corgi.PhaseUnknown {
		t.Fatal(err, v.Progress.Phase)
	}
	if err = d.Tick(f.ctx); err != nil || g.Count(rudytest.Lookup) != 1 {
		t.Fatal(err, g.Count(rudytest.Lookup))
	}
	if _, err = f.p.DB.ExecContext(f.ctx, `UPDATE dispatch_attempts SET deadline_at=now(),corgi_due=now() WHERE attempt_id=$1`, v.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err = d.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	v, err = d.Dispatch(f.ctx, run)
	if err != nil || v.Progress.Phase != corgi.PhaseReconciling || !v.Progress.Exposed || g.Count(rudytest.Send) != 1 {
		t.Fatal(err, v.Progress.Phase)
	}
}
func TestCorgiQADraft(t *testing.T) {
	f, _ := newCorgiFlow(t)
	p, ctx := f.p, f.ctx
	test, err := p.TestcaseService.CreateTest(ctx, f.ws.ID, "corgi draft", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, _, err := p.TestcaseService.StartEditingSession(ctx, test.ID)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := p.AuthorService.CreateAuthor(ctx, test.ID, sess.ID, "請把標題檢查寫進腳本。", sess.Draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	d := p.corgiDispatcher()
	sends := 0
	d.Runtime = stubRuntime{&sends}
	if err = d.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var script string
	err = p.DB.QueryRowContext(ctx, `SELECT r.script FROM drafts d JOIN draft_revisions r ON r.test_id=d.test_id AND r.revision=d.current_revision WHERE d.test_id=$1`, test.ID).Scan(&script)
	if err != nil || script != "await page.title();" || sends != 1 || f.runState(t, sub.Run.ID) != "succeeded" {
		t.Fatalf("QA draft: %v sends=%d state=%s", err, sends, f.runState(t, sub.Run.ID))
	}
}

func TestCorgiDispatcherIgnoresOtherSources(t *testing.T) {
	f, src := newCorgiFlow(t)
	// Re-assign both roles to a different (external) source: the Run is not Corgi's.
	ext, err := agentaccess.NewService(f.p.DB).CreateSource(f.ctx, f.super, agentaccess.CreateSourceInput{Kind: agentaccess.KindExternal, Name: "ext", Enabled: true, Roles: agentaccess.Roles})
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"workspace-setup", "qa-author"} {
		f.p.DB.ExecContext(f.ctx, `INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,$3)`, ext.ID, f.ws.ID, role)
		f.p.DB.ExecContext(f.ctx, `UPDATE role_assignments SET source_id=$3 WHERE workspace_id=$1 AND role=$2`, f.ws.ID, role, ext.ID)
	}
	run := f.interview(t, "請確認設定範圍。")
	sends := 0
	d := f.p.corgiDispatcher()
	d.Runtime = stubRuntime{&sends}
	if err := d.Tick(f.ctx); err != nil || sends != 0 || f.runState(t, run) != "queued" {
		t.Fatalf("tick touched an external Run: %v sends=%d status=%s", err, sends, f.runState(t, run))
	}
	if _, err := d.Dispatch(f.ctx, run); err == nil {
		t.Fatal("dispatcher accepted a Run of another source")
	}
	_ = src
}

func TestCorgiRudyDelivery(t *testing.T) {
	for _, name := range []string{"limited", "forbidden", "not_sent"} {
		t.Run(name, func(t *testing.T) {
			f, d, g, run := managedFlow(t)
			switch name {
			case "limited":
				g.Fail(rudytest.Send, rudytest.RateLimited(4*time.Second))
			case "forbidden":
				g.Fail(rudytest.Send, rudytest.Forbidden())
			case "not_sent":
				g.SetInputContract([]byte(`{"type":"object","required":["missing"]}`))
			}
			start := time.Now()
			v, err := d.Dispatch(f.ctx, run)
			if err != nil || v.Progress.Exposed || v.Progress.MessageID == "" {
				t.Fatal(err, v.Progress.Phase)
			}
			if err = d.Tick(f.ctx); err != nil {
				t.Fatal(err)
			}
			if name != "limited" {
				expected := 1
				if name == "not_sent" {
					expected = 0
					if v.Progress.Reason != "local_rejected" {
						t.Fatal(v.Progress.Reason)
					}
				}
				if v.Progress.Phase != corgi.PhaseRejected || v.State != "closed" || g.Count(rudytest.Send) != expected {
					t.Fatal(name, v.Progress.Phase, v.Progress.Reason)
				}
				return
			}
			if v.Progress.Phase != corgi.PhaseRetryWait || v.Progress.RetryAt == nil || v.Progress.RetryAt.Before(start.Add(4*time.Second)) || g.Count(rudytest.Send) != 1 {
				t.Fatal(v.Progress.Phase, v.Progress.RetryAt)
			}
			time.Sleep(time.Until(*v.Progress.RetryAt) + 20*time.Millisecond)
			if err = d.Tick(f.ctx); err != nil {
				t.Fatal(err)
			}
			if g.Count(rudytest.Send) != 2 {
				t.Fatal("retry count", g.Count(rudytest.Send))
			}
			for _, req := range g.Requests(rudytest.Send) {
				var body struct{ Message struct{ MessageID string } }
				if json.Unmarshal(req.Body, &body) != nil || body.Message.MessageID != v.Progress.MessageID {
					t.Fatal("retry changed message ID")
				}
			}
		})
	}
}

func TestCorgiRudySubscription(t *testing.T) {
	for _, events := range []int{0, 1} {
		t.Run([]string{"poll_after_disconnect", "wake_before_poll"}[events], func(t *testing.T) {
			f, d, g, run := managedFlow(t)
			if events == 1 {
				// The dispatcher writes retryAt using its clock. PostgreSQL tests due
				// times against its own clock, so only an event can make the GET due here.
				d.Now = func() time.Time { return time.Now().Add(time.Minute) }
			}
			g.Reply(rudytest.CorgiReply{TaskReply: rudytest.TaskReply{Data: []byte(`{"proposal":{"message":"完成。"}}`)}})
			g.Fail(rudytest.Subscribe, rudytest.Interrupt(events))
			startScheduler(t, f, d, "")
			until := time.Now().Add(6 * time.Second)
			for time.Now().Before(until) && f.runState(t, run) != "succeeded" {
				time.Sleep(20 * time.Millisecond)
			}
			if f.runState(t, run) != "succeeded" || f.assistantMessages(t) != 1 || g.Count(rudytest.Send) != 1 || g.Count(rudytest.Subscribe) != 1 || g.Count(rudytest.Get) != 1 {
				t.Fatal(f.runState(t, run), g.Count(rudytest.Subscribe), g.Count(rudytest.Get))
			}
		})
	}
}

func TestCorgiInvalidReceiptNotApplied(t *testing.T) {
	for name, state := range map[string]rudytest.ReceiptState{"missing": rudytest.ReceiptMissing, "tampered": rudytest.ReceiptTampered} {
		t.Run(name, func(t *testing.T) {
			f, d, g, run := managedFlow(t)
			g.Reply(rudytest.CorgiReply{Receipt: state, TaskReply: rudytest.TaskReply{Data: []byte(`{"proposal":{"message":"不可採用"}}`)}})
			if _, err := d.Dispatch(f.ctx, run); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Query(f.ctx, run); err != nil {
				t.Fatal(err)
			}
			v, err := d.Dispatch(f.ctx, run)
			if err != nil || v.State != "closed" || v.Outcome != "failed" || v.Progress.Phase != corgi.PhaseFailed ||
				v.Progress.Reason != "receipt_invalid" || v.Progress.Executor.Verified || f.runState(t, run) != "failed" || f.assistantMessages(t) != 0 || g.Count(rudytest.Send) != 1 {
				t.Fatal(err, v.State, v.Outcome, v.Progress.Reason, f.assistantMessages(t))
			}
		})
	}
}

func TestCorgiNotSentBackoff(t *testing.T) {
	f, d, g, run := managedFlow(t)
	// Resolve succeeds, but Send cannot complete its own discovery.
	for range 2 {
		g.Fail(rudytest.GetAgent, rudytest.Fault{}, rudytest.Unavailable())
	}
	g.Fail(rudytest.GetAgent, rudytest.Unavailable()) // subsequent Resolve fails before Send
	var id string
	for _, delay := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		start := time.Now()
		if err := d.Tick(f.ctx); err != nil {
			t.Fatal(err)
		}
		v, err := d.Dispatch(f.ctx, run)
		if id == "" {
			id = v.Progress.MessageID
		}
		if err != nil || id == "" || v.Progress.MessageID != id || v.Progress.Phase != corgi.PhaseRetryWait ||
			v.Progress.Reason != "not_sent" || v.Progress.Exposed || v.Progress.RetryAt == nil || v.Progress.RetryAt.Before(start.Add(delay)) || g.Count(rudytest.Send) != 0 {
			t.Fatal(err, v.Progress.Phase, v.Progress.Reason, v.Progress.RetryAt)
		}
		if _, err = f.p.DB.ExecContext(f.ctx, `UPDATE dispatch_attempts SET corgi_due=now() WHERE attempt_id=$1`, v.AttemptID); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	v, err := d.Dispatch(f.ctx, run)
	if err != nil || v.Progress.TaskID == "" || v.Progress.MessageID != id || v.Progress.RetryStep != 0 || g.Count(rudytest.Send) != 1 {
		t.Fatal(err, v.Progress.Phase, g.Count(rudytest.Send))
	}
}

func TestCorgiActionRequired(t *testing.T) {
	for state, phase := range map[string]corgi.Phase{"TASK_STATE_INPUT_REQUIRED": corgi.PhaseInputRequired, "TASK_STATE_AUTH_REQUIRED": corgi.PhaseAuthRequired} {
		t.Run(state, func(t *testing.T) {
			f, d, g, run := managedFlow(t)
			g.Reply(rudytest.CorgiReply{TaskReply: rudytest.TaskReply{State: state}})
			if _, err := d.Dispatch(f.ctx, run); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Query(f.ctx, run); err != nil {
				t.Fatal(err)
			}
			v, err := d.Dispatch(f.ctx, run)
			if err != nil || v.State != "running" || v.Progress.Phase != phase || v.Progress.A2AState != state || g.Count(rudytest.Send) != 1 || f.assistantMessages(t) != 0 {
				t.Fatal(err, v.State, v.Progress.Phase)
			}
		})
	}
}
