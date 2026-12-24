//go:build integration

package assembly

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

type stopTransport struct {
	sends, cancels, queries int
	lost                    bool
}

func (g *stopTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	const agent = "/v1/projects/prj_stub/agents/workspace-setup"
	const canceled = `{"id":"t","status":{"state":"TASK_STATE_CANCELED"}}`
	body := canceled
	switch r.Method + " " + r.URL.Path {
	case "GET " + agent:
		status := "available"
		if g.sends > 0 {
			status = "paused"
		}
		body = `{"alias":"workspace-setup","status":"` + status + `","cardUrl":"http://127.0.0.1:9` + agent + `/.well-known/agent-card.json"}`
	case "POST " + agent + "/http/v1/message:send":
		g.sends++
		body = `{"task":{"id":"t","status":{"state":"TASK_STATE_WORKING"}}}`
	case "POST " + agent + "/http/v1/tasks/t:cancel":
		g.cancels++
		if g.lost {
			return nil, io.ErrUnexpectedEOF
		}
	case "GET " + agent + "/http/v1/tasks/t":
		extra := ""
		switch g.queries {
		case -1:
			g.queries++
			return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
		case 0:
			g.queries++
			return nil, context.DeadlineExceeded
		case 1:
			g.queries++
		default:
			if g.queries >= 4 {
				extra = `,"releasedAtMs":3`
			}
			g.queries++
			body = `{"id":"t","status":{"state":"TASK_STATE_CANCELED"},"metadata":{"https://corgi.internal/ext/stop/v1":{"taskId":"t","attemptId":"a","agentId":"n","canceledAtMs":1,"stoppedAtMs":2` + extra + `}}}`
		}
	default:
		return nil, errors.New("unexpected request")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

func TestCorgiStopReconciliation(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "ack", true: "lost"}[lost], func(t *testing.T) {
			f, src := newCorgiFlow(t)
			ctx, db := f.ctx, f.p.DB
			g := &stopTransport{lost: lost, queries: -1}
			f.p.Subprojects = corgi.NewSubprojects(db, func(context.Context, string, string) (string, error) { return core.NewID(), nil })
			f.p.Subprojects.HTTPClient = &http.Client{Transport: g}
			run := f.interview(t, "確認設定範圍")
			d := f.p.corgiDispatcher()
			v, err := d.Dispatch(ctx, run)
			if err != nil || v.Progress.TaskID != "t" {
				t.Fatal(err, v.Progress.Reason)
			}
			key := v.Progress.MessageID
			v, err = d.Cancel(ctx, run, "user_cancelled")
			if err != nil || v.State != "cancelling" || v.Progress.CancelAccepted == lost {
				t.Fatal(err, v.State, v.Progress.Reason)
			}
			// A new dispatcher must query the original ID, including after a lost ACK.
			d = f.p.corgiDispatcher()
			query := func(reason string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, `UPDATE dispatch_attempts SET corgi_due=now() WHERE run_id=$1`, run); err != nil {
					t.Fatal(err)
				}
				v, err = d.Query(ctx, run)
				if err != nil || v.Progress.Reason != reason || v.Progress.MessageID != key || v.State != "cancelling" || g.cancels != 1 || g.sends != 1 || f.assistantMessages(t) != 0 {
					t.Fatal(err, v.State, v.Progress.Reason, reason, g.cancels, g.sends)
				}
			}
			query("corgi_stop_query_failed")
			if v.Progress.HTTPStatus != 403 {
				t.Fatal("missing denial audit", v.Progress.HTTPStatus)
			}
			query("corgi_stop_query_failed")
			query("corgi_stop_missing")
			query("corgi_stop_unbound")
			r := corgi.Reconciliation{Action: "bind", Ticket: "TEST-1", WorkspaceID: f.ws.ID, SourceID: src, SourceVersion: v.Progress.SourceVersion, ProjectID: "prj_stub", RunID: run, MessageID: key, TaskID: "t", ExecutionBinding: corgi.ExecutionBinding{AttemptID: "a", NodeID: "n"}}
			if err = corgi.Reconcile(ctx, db, r); err != nil {
				t.Fatal(err)
			}
			if err = corgi.Reconcile(ctx, db, r); !errors.Is(err, core.ErrConflict) {
				t.Fatal("duplicate binding")
			}
			query("corgi_release_pending")
			r.Action = "settle"
			if !errors.Is(corgi.Reconcile(ctx, db, r), core.ErrConflict) {
				t.Fatal("early release")
			}
			query("corgi_stop_confirmed")
			if v.Progress.Stop.Released != 3 || !errors.Is(corgi.Reconcile(ctx, db, r), core.ErrConflict) {
				t.Fatal("unreviewed effects")
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.p.AgentRouter.ResolveRoute(ctx, tx, agentaccess.RouteRequest{WorkspaceID: f.ws.ID, Role: agentaccess.RoleWorkspaceSetup})
			tx.Rollback()
			if agentaccess.CodeOf(err) != "corgi_reconciliation_required" {
				t.Fatal("route not fenced", err)
			}
			assignments, err := agentaccess.NewService(db).GetAssignments(ctx, f.ws.ID)
			if err != nil {
				t.Fatal(err)
			}
			other := core.NewID()
			_, err = agentaccess.NewService(db).SetAssignments(ctx, f.super, f.ws.ID, assignments.Revision, []agentaccess.AssignmentInput{{Role: agentaccess.RoleWorkspaceSetup, SourceID: &other}})
			if agentaccess.CodeOf(err) != "corgi_reconciliation_required" {
				t.Fatal("provider switch not fenced", err)
			}
			r.ChildrenSettled, r.EffectsSettled, r.ResultsReviewed = true, true, true
			if err = corgi.Reconcile(ctx, db, r); err != nil || f.runState(t, run) != "cancelled" {
				t.Fatal(err)
			}
			if v, err = d.Dispatch(ctx, run); err != nil || v.State != "closed" || g.sends != 1 {
				t.Fatal("replayed after settlement", err)
			}
		})
	}
}
