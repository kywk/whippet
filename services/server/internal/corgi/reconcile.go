package corgi

import (
	"context"
	"database/sql"
	"regexp"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
)

// ExecutionBinding comes from the managed supervisor's independent claim log.
// It must never set Executor.Verified, which authorizes receipt collection.
type ExecutionBinding struct {
	AttemptID string `json:"attemptId"`
	NodeID    string `json:"nodeId"`
}

type Reconciliation struct {
	Action, Ticket, WorkspaceID, RunID, SourceID, ProjectID, MessageID, TaskID string
	SourceVersion                                                              int
	ExecutionBinding
	ChildrenSettled, EffectsSettled, ResultsReviewed bool
}

var ticketID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// Reconcile serializes database operators with the dispatcher. Neither action
// grants permission to send, replay, apply a result or change a route.
func Reconcile(ctx context.Context, db *sql.DB, r Reconciliation) error {
	if !ticketID.MatchString(r.Ticket) || strings.TrimSpace(r.AttemptID) == "" || strings.TrimSpace(r.NodeID) == "" || r.TaskID == "" {
		return core.ErrInvalid
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, r.RunID, r.WorkspaceID).Scan(&status); err != nil {
		return err
	}
	a, err := (&Dispatcher{}).latest(ctx, tx, r.RunID, true)
	if err != nil {
		return err
	}
	p := &a.P
	if status != "cancelling" || a.State != "cancelling" || p.CancelIntent == "" ||
		p.TaskID != r.TaskID || p.MessageID != r.MessageID || p.ProjectID != r.ProjectID ||
		p.SourceID != r.SourceID || p.SourceVersion != r.SourceVersion || p.A2AState != "TASK_STATE_CANCELED" {
		return core.ErrConflict
	}
	switch r.Action {
	case "bind":
		if p.Binding != nil || p.Executor.Verified || p.Phase != PhaseCancelled {
			return core.ErrConflict
		}
		p.Binding = &r.ExecutionBinding
		p.RetryAt = nil
		if err = saveProgress(ctx, tx, a.ID, *p); err != nil {
			return err
		}
	case "settle":
		if !r.ChildrenSettled || !r.EffectsSettled || !r.ResultsReviewed ||
			p.expectedExecution() != r.ExecutionBinding || p.Phase != PhaseReconciling || p.Reason != "corgi_stop_confirmed" || p.Stop.Released == 0 {
			return core.ErrConflict
		}
		outcome := "cancelled"
		if p.CancelIntent == ReasonTimedOut {
			outcome = "timed_out"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=$2,finished_at=now(),error='' WHERE id=$1`, a.RunID, outcome); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',closed_at=now(),outcome=$2 WHERE attempt_id=$1`, a.ID, outcome); err != nil {
			return err
		}
	default:
		return core.ErrInvalid
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET corgi_version=corgi_version+1,corgi_owner=NULL,corgi_due=now(),lease_expires_at=now() WHERE attempt_id=$1`, a.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO agent_audit(actor_kind,actor_id,workspace_id,action,target_type,target_id,detail)
 VALUES('operator',session_user,$1,$2,'attempt',$3,$4::jsonb)`, a.Workspace, "corgi.stop_"+r.Action, a.ID, core.JSONText(map[string]any{"ticket": r.Ticket, "runId": a.RunID, "taskId": p.TaskID, "redispatch": false})); err != nil {
		return err
	}
	if err = NotifyRun(ctx, tx, a.RunID); err != nil {
		return err
	}
	return tx.Commit()
}

func (p Progress) expectedExecution() ExecutionBinding {
	if p.Binding != nil {
		return *p.Binding
	}
	if p.Executor.Verified {
		return ExecutionBinding{p.Executor.AttemptID, p.Executor.NodeID}
	}
	return ExecutionBinding{}
}
