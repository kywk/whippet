package corgi

import (
	"context"
	"database/sql"
	"strings"
	"time"

	sdk "github.com/whippet/corgi/sdks/go"
)

// StopCheck contains only observations bound to an independent executor record.
// Even a confirmed release leaves business reconciliation outstanding.
type StopCheck struct {
	Canceled int64 `json:"canceledAtMs,omitempty"`
	Stopped  int64 `json:"stoppedAtMs,omitempty"`
	Released int64 `json:"releasedAtMs,omitempty"`
}

func checkStop(task sdk.Object, p Progress) (StopCheck, string) {
	var check StopCheck
	meta, _ := task["metadata"].(map[string]any)
	e, _ := meta[sdk.StopURI].(map[string]any)
	if e == nil {
		return check, "corgi_stop_missing"
	}
	x := p.expectedExecution()
	if task["id"] != p.TaskID || e["taskId"] != p.TaskID || strings.TrimSpace(p.TaskID) == "" {
		return check, "corgi_stop_mismatch"
	}
	if strings.TrimSpace(x.AttemptID) == "" || strings.TrimSpace(x.NodeID) == "" {
		return check, "corgi_stop_unbound"
	}
	if e["attemptId"] != x.AttemptID || e["nodeId"] != x.NodeID {
		return check, "corgi_stop_mismatch"
	}
	if sdk.ConfirmedStop(task, p.TaskID, x.AttemptID, x.NodeID) {
		return StopCheck{int64(e["canceledAtMs"].(float64)), int64(e["stoppedAtMs"].(float64)), int64(e["releasedAtMs"].(float64))}, "corgi_stop_confirmed"
	}
	// Partial evidence can explain the hold, never authorize release.
	status, _ := task["status"].(map[string]any)
	if status["state"] != "TASK_STATE_CANCELED" {
		return check, "corgi_stop_invalid"
	}
	if _, ok := e["releasedAtMs"]; ok {
		return check, "corgi_stop_invalid"
	}
	now := float64(time.Now().UnixMilli())
	valid := func(t float64) bool { return t > 0 && t <= now && t == float64(int64(t)) }
	c, _ := e["canceledAtMs"].(float64)
	if !valid(c) {
		return check, "corgi_stop_invalid"
	}
	check.Canceled = int64(c)
	if _, ok := e["stoppedAtMs"]; !ok {
		return check, "corgi_stop_pending"
	}
	s, _ := e["stoppedAtMs"].(float64)
	if !valid(s) || s < c {
		return check, "corgi_stop_invalid"
	}
	check.Stopped = int64(s)
	return check, "corgi_release_pending"
}

func (d *Dispatcher) holdStop(ctx context.Context, tx *sql.Tx, a *attemptRow, reason string, check StopCheck) error {
	p := &a.P
	if p.Stop.Canceled != 0 && check.Canceled != 0 && (p.Stop.Canceled != check.Canceled || p.Stop.Stopped != 0 && p.Stop.Stopped != check.Stopped) {
		reason, check = "corgi_stop_conflict", p.Stop
	}
	if check.Canceled == 0 {
		check = p.Stop
	}
	changed := p.Reason != reason || p.Stop != check
	p.Reason, p.Stop = reason, check
	at := d.now().Add(30 * time.Second)
	p.RetryAt = &at
	if check.Released != 0 || reason == "corgi_stop_conflict" {
		p.Phase, p.RetryAt = PhaseReconciling, nil
	}
	if !changed {
		return nil
	}
	return recordStop(ctx, tx, a, reason)
}

func recordStop(ctx context.Context, tx *sql.Tx, a *attemptRow, reason string) error {
	p := a.P
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='cancelling',activity_xid=pg_current_xact_id(),error=$2,cancellation_reason=COALESCE(cancellation_reason,$3) WHERE id=$1 AND status IN ('running','collecting','cancelling')`, a.RunID, reason, p.CancelIntent); err != nil {
		return err
	}
	return recordAudit(ctx, tx, a.Workspace, "corgi.stop_check", a.ID, map[string]any{"runId": a.RunID, "taskId": p.TaskID, "reason": reason, "cancelAccepted": p.CancelAccepted, "state": p.A2AState, "stop": p.Stop, "httpStatus": p.HTTPStatus, "redispatch": false})
}
