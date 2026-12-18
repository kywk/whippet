//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

// AA-13 wiring on real PostgreSQL and the real author pipeline. The Gateway is
// a stand-in here (the real one is exercised in internal/corgi): this test is
// about acceptance routing, the task snapshot, refusals and the result applier.

type stubRuntime struct{ sends *int }

func (r stubRuntime) Acquire(context.Context, string, corgi.Progress) (corgi.DispatchLease, error) {
	return stubLease{r.sends}, nil
}

type stubLease struct{ sends *int }

func (stubLease) Binding(context.Context, string) (corgi.Binding, error) {
	return corgi.Binding{ID: "bind_stub", Revision: 1}, nil
}
func (l stubLease) Invoke(_ context.Context, name string, _ corgisdk.SendMessageRequest) (*corgisdk.Task, error) {
	*l.sends++
	if name == "qa-author" {
		return &corgisdk.Task{ID: "task-draft", ContextID: "ctx-draft", Status: corgisdk.TaskStatus{State: "completed"}, Output: map[string]any{"candidate": map[string]any{"message": "已加入標題檢查。", "script": "await page.title();", "requestValidation": false}}}, nil
	}
	return &corgisdk.Task{ID: "task-stub", ContextID: "ctx-stub", Status: corgisdk.TaskStatus{State: "completed"},
		Output: map[string]any{"proposal": map[string]any{"message": "範圍已確認。"}}}, nil
}
func (stubLease) Release() {}

func (stubLease) Snapshot(context.Context, corgi.Progress, bool) (*corgisdk.Task, error) {
	panic("unexpected task lookup")
}

func newCorgiFlow(t *testing.T) (*bridgeFlow, string) {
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
	p.Subprojects = corgi.NewSubprojects(p.DB, nil, "")
	t.Cleanup(p.Subprojects.Close)
	super := agentaccess.Actor{ID: "fx-super", Site: core.SuperAdmin}
	extra, _ := json.Marshal(corgi.ParentExtra{Project: "testing", AccessClient: "ac_erp"})
	src, err := router.CreateSource(ctx, super, agentaccess.CreateSourceInput{Kind: agentaccess.KindCorgi, Name: "corgi", Enabled: true, Roles: agentaccess.Roles,
		Config: agentaccess.SourceConfig{Endpoint: "http://127.0.0.1:9", CredentialRef: core.NewID(), Extra: extra}})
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
 VALUES($1,$2,'testing',$3,$4,'{}','prj_stub','available')`, ws.ID, src.ID, corgi.ExternalProjectID(ws.ID), core.NewID()); err != nil {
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
	if err != nil || v.State != "closed" || v.Outcome != "succeeded" || sends != 1 || v.Progress.TaskID != "task-stub" || v.Progress.NativeState != "completed" {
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
