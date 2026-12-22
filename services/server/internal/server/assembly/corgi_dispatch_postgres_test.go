//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	corgisdk "github.com/whippet/corgi/sdks/go"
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

func (l stubLease) SendMessage(_ context.Context, name string, _ corgisdk.Object) (*corgi.RemoteTask, error) {
	*l.sends++
	if name == "qa-author" {
		return &corgi.RemoteTask{ID: "task-draft", ContextID: "ctx-draft", State: "TASK_STATE_COMPLETED", Executor: corgi.Executor{Verified: true}, Output: map[string]any{"candidate": map[string]any{"message": "已加入標題檢查。", "script": "await page.title();", "requestValidation": false}}}, nil
	}
	return &corgi.RemoteTask{ID: "task-stub", ContextID: "ctx-stub", State: "TASK_STATE_COMPLETED", Executor: corgi.Executor{Verified: true},
		Output: map[string]any{"proposal": map[string]any{"message": "範圍已確認。"}}}, nil
}

func (stubLease) Snapshot(context.Context, corgi.Progress, bool) (*corgi.RemoteTask, error) {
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
	p.Subprojects = corgi.NewSubprojects(p.DB, nil)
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

// A priced Outbound task can be rejected without a budget-specific code.
// Only the recovery lookup may reuse the message ID after an internal error.
type rejectionTransport struct {
	paused        bool
	internalError bool
	messageID     string
	sends, finds  int
}

func (g *rejectionTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	const agent = "/v1/projects/prj_stub/agents/workspace-setup"
	const rejected = `{"id":"declined","status":{"state":"TASK_STATE_REJECTED"}}`
	const recovery = "https://corgi.internal/ext/recovery/v1"
	reply := &http.Response{StatusCode: 200, Header: http.Header{}}
	var body string
	switch r.Method + " " + r.URL.Path {
	case "GET " + agent:
		status := "available"
		if g.paused || g.sends > 0 {
			status = "paused"
		}
		body = `{"alias":"workspace-setup","status":"` + status + `","cardUrl":"http://127.0.0.1:9` + agent + `/.well-known/agent-card.json"}`
	case "POST " + agent + "/http/v1/message:send":
		g.sends++
		var req struct{ Message struct{ MessageID string } }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		g.messageID = req.Message.MessageID
		body = `{"task":` + rejected + `}`
		if g.internalError {
			reply.StatusCode, body = 500, `{"title":"Internal error"}`
		}
	case "GET " + agent + "/.well-known/agent-card.json":
		body = `{"capabilities":{"extensions":[{"uri":"` + recovery + `","params":{"lookupByMessageId":true,"retention":"taskLifetime"}}]}}`
	case "GET " + agent + "/http/v1/tasks":
		if r.Header.Get("Corgi-Message-Id") != base64.RawURLEncoding.EncodeToString([]byte(g.messageID)) {
			return nil, errors.New("incorrect recovery ID")
		}
		g.finds++
		reply.Header.Set("A2A-Extensions", recovery)
		reply.Header.Set("Corgi-Lookup", "found")
		body = `{"tasks":[` + rejected + `]}`
	default:
		return nil, errors.New("unexpected request")
	}
	reply.Body = io.NopCloser(strings.NewReader(body))
	return reply, nil
}

func TestCorgiPauseAfterLastRefreshBlocksSend(t *testing.T) {
	f, _ := newCorgiFlow(t)
	g := &rejectionTransport{paused: true}
	f.p.Subprojects = corgi.NewSubprojects(f.p.DB, func(context.Context, string, string) (string, error) { return core.NewID(), nil })
	f.p.Subprojects.HTTPClient = &http.Client{Transport: g}
	run := f.interview(t, "確認測試範圍")
	v, err := f.p.corgiDispatcher().Dispatch(f.ctx, run)
	if err != nil || v.Progress.Phase != corgi.PhaseRefused || v.Progress.Reason != corgi.ReasonUnavailable+":alias_paused" || g.sends != 0 {
		t.Fatal("stale availability allowed a send", err, v.Progress.Phase, v.Progress.Reason, g.sends)
	}
}

func TestCorgiRejectedTaskNeverResent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lookups int
	}{{"immediate", 0}, {"internal error then rejected", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := newCorgiFlow(t)
			g := &rejectionTransport{internalError: tc.lookups == 1}
			f.p.Subprojects = corgi.NewSubprojects(f.p.DB, func(context.Context, string, string) (string, error) { return core.NewID(), nil })
			f.p.Subprojects.HTTPClient = &http.Client{Transport: g}
			run := f.interview(t, "確認測試範圍")
			v, err := f.p.corgiDispatcher().Dispatch(f.ctx, run)
			if err != nil || g.messageID == "" || v.Progress.MessageID != g.messageID {
				t.Fatal("expected one initial send", err)
			}
			if g.internalError {
				if v.Progress.Phase != corgi.PhaseUnknown || !v.Progress.Exposed || v.Progress.RetryAt != nil {
					t.Fatal("expected lookup only", v.Progress.Phase)
				}
				if _, err := f.p.DB.ExecContext(f.ctx, `UPDATE corgi_links SET status='unavailable' WHERE workspace_id=$1`, f.ws.ID); err != nil {
					t.Fatal(err)
				}
			}
			d := f.p.corgiDispatcher()
			for range 2 {
				if err := d.Tick(f.ctx); err != nil {
					t.Fatal(err)
				}
			}
			again, err := d.Dispatch(f.ctx, run)
			if err != nil || again.State != "closed" || again.Progress.Phase != corgi.PhaseRejected || again.Progress.MessageID != g.messageID ||
				g.sends != 1 || g.finds != tc.lookups || f.runState(t, run) != "failed" || f.assistantMessages(t) != 0 {
				t.Fatal("rejection must be terminal", err, again.State, again.Progress.Phase, g.sends, g.finds)
			}
		})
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
