//go:build integration

package assembly

import (
	"errors"
	"testing"

	"github.com/kywk/rudy/rudytest"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

func TestCorgiStopReconciliation(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "ack", true: "lost"}[lost], func(t *testing.T) {
			f, d, g, run := managedFlow(t)
			ctx, db := f.ctx, f.p.DB
			if lost {
				g.Fail(rudytest.Cancel, rudytest.LoseResponse())
			}
			g.Fail(rudytest.Get, rudytest.Forbidden(), rudytest.Disconnect())
			v, err := d.Dispatch(ctx, run)
			if err != nil || v.Progress.TaskID != "task-1" {
				t.Fatal(err, v.Progress.Reason)
			}
			key := v.Progress.MessageID
			g.Pause()
			v, err = d.Cancel(ctx, run, "user_cancelled")
			if err != nil || v.State != "cancelling" || v.Progress.CancelAccepted == lost {
				t.Fatal(err, v.State, v.Progress.Reason)
			}
			// A new dispatcher must query the original ID, including after a lost ACK.
			d = f.p.corgiDispatcher()
			d.Runtime = fixtureRuntime{d.Runtime, g.Source().Corgi.Alias}
			query := func(reason string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, `UPDATE dispatch_attempts SET corgi_due=now() WHERE run_id=$1`, run); err != nil {
					t.Fatal(err)
				}
				v, err = d.Query(ctx, run)
				if err != nil || v.Progress.Reason != reason || v.Progress.MessageID != key || v.State != "cancelling" || g.Count(rudytest.Cancel) != 1 || g.Count(rudytest.Send) != 1 || f.assistantMessages(t) != 0 {
					t.Fatal(err, v.State, v.Progress.Reason, reason, g.Count(rudytest.Cancel), g.Count(rudytest.Send))
				}
			}
			query("corgi_stop_query_failed")
			if v.Progress.HTTPStatus != 403 {
				t.Fatal("missing denial audit", v.Progress.HTTPStatus)
			}
			query("corgi_stop_query_failed")
			g.ConfirmStop(v.Progress.TaskID, false)
			query("corgi_stop_unbound")
			r := corgi.Reconciliation{Action: "bind", Ticket: "TEST-1", WorkspaceID: f.ws.ID, SourceID: f.src, SourceVersion: v.Progress.SourceVersion, ProjectID: g.Source().Corgi.ProjectID, RunID: run, MessageID: key, TaskID: "task-1", ExecutionBinding: corgi.ExecutionBinding{AttemptID: "attempt-1", NodeID: "agent-1"}}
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
			g.ConfirmStop(v.Progress.TaskID, true)
			query("corgi_stop_confirmed")
			if v.Progress.Stop.Released == 0 || !errors.Is(corgi.Reconcile(ctx, db, r), core.ErrConflict) {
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
			if v, err = d.Dispatch(ctx, run); err != nil || v.State != "closed" || g.Count(rudytest.Send) != 1 {
				t.Fatal("replayed after settlement", err)
			}
		})
	}
}

func TestCorgiCancelRequestDisconnected(t *testing.T) {
	f, d, g, run := managedFlow(t)
	g.Reply(rudytest.CorgiReply{TaskReply: rudytest.TaskReply{Working: 10}})
	sent, err := d.Dispatch(f.ctx, run)
	if err != nil || sent.Progress.TaskID == "" {
		t.Fatal(err)
	}
	g.Fail(rudytest.Cancel, rudytest.Disconnect())
	v, err := d.Cancel(f.ctx, run, "user_cancelled")
	if err != nil || !v.Progress.CancelLookup || v.Progress.CancelAccepted || v.Progress.Reason != "corgi_cancel_unknown" {
		t.Fatal(err, v.Progress.Reason)
	}
	if _, err = f.p.DB.ExecContext(f.ctx, `UPDATE dispatch_attempts SET corgi_due=now() WHERE attempt_id=$1`, sent.AttemptID); err != nil {
		t.Fatal(err)
	}
	v, err = d.Query(f.ctx, run)
	if err != nil || v.State != "cancelling" || v.Progress.A2AState != "TASK_STATE_WORKING" || v.Progress.CancelLookup || v.Progress.CancelAccepted || g.Count(rudytest.Cancel) != 1 {
		t.Fatal("must query before retry", err, v.Progress.Reason)
	}
	v, err = d.Query(f.ctx, run)
	ops := g.Requests(rudytest.Cancel, rudytest.Get)
	if err != nil || !v.Progress.CancelAccepted || v.State != "cancelling" || v.Progress.TaskID != sent.Progress.TaskID || v.Progress.Stop.Released != 0 || g.Count(rudytest.Send) != 1 {
		t.Fatal("cancel must not release the task", err, v.State, v.Progress.Reason)
	}
	if len(ops) != 3 || ops[0].Operation != rudytest.Cancel || ops[1].Operation != rudytest.Get || ops[2].Operation != rudytest.Cancel ||
		ops[0].Path != ops[2].Path || ops[0].Path != ops[1].Path+":cancel" {
		t.Fatal("expected Cancel, Get, Cancel on the original task", err, v.State, v.Progress.Reason, len(ops))
	}
}

func TestCorgiStopMismatchedExecution(t *testing.T) {
	for _, field := range []string{"attempt", "node"} {
		t.Run(field, func(t *testing.T) {
			f, d, g, run := managedFlow(t)
			if _, err := d.Dispatch(f.ctx, run); err != nil {
				t.Fatal(err)
			}
			v, err := d.Cancel(f.ctx, run, "user_cancelled")
			if err != nil || !v.Progress.CancelAccepted {
				t.Fatal(err, v.Progress.Reason)
			}
			p := v.Progress
			r := corgi.Reconciliation{Action: "bind", Ticket: "TEST-2", WorkspaceID: f.ws.ID, RunID: run, SourceID: p.SourceID, SourceVersion: p.SourceVersion, ProjectID: p.ProjectID, TaskID: p.TaskID, MessageID: p.MessageID,
				ExecutionBinding: corgi.ExecutionBinding{AttemptID: "attempt-1", NodeID: "agent-1"}}
			if field == "node" {
				r.NodeID = "other"
			} else {
				r.AttemptID = "other"
			}
			if err = corgi.Reconcile(f.ctx, f.p.DB, r); err != nil {
				t.Fatal(err)
			}
			g.ConfirmStop(p.TaskID, true)
			v, err = d.Query(f.ctx, run)
			if err != nil || v.State != "cancelling" || v.Progress.Reason != "corgi_stop_mismatch" || v.Progress.Stop.Released != 0 {
				t.Fatal(err, v.State, v.Progress.Reason)
			}
			r.Action = "settle"
			r.ChildrenSettled, r.EffectsSettled, r.ResultsReviewed = true, true, true
			if !errors.Is(corgi.Reconcile(f.ctx, f.p.DB, r), core.ErrConflict) || f.runState(t, run) != "cancelling" {
				t.Fatal("released mismatched execution")
			}
		})
	}
}
