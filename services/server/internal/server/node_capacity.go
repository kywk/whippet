package server

import (
	"context"
	"github.com/lib/pq"
	"slices"
	"time"
)

type nodeDispatchState struct {
	ID            string
	Capacity      int
	Revision      int
	Control       string
	WorkspaceIDs  pq.StringArray
	LastHeartbeat *time.Time
}

func readNodeDispatchState(ctx context.Context, q queryDB, id string, lock bool) (nodeDispatchState, error) {
	var manager nodeDispatchState
	query := `SELECT id,COALESCE(capacity,0),dispatch_revision,dispatch_state,dispatch_workspace_ids,last_heartbeat_at FROM managers WHERE id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	err := q.QueryRowContext(ctx, query, id).Scan(&manager.ID, &manager.Capacity, &manager.Revision, &manager.Control, &manager.WorkspaceIDs, &manager.LastHeartbeat)
	return manager, dbError(err)
}

func (m nodeDispatchState) allows(workspace string) bool {
	return m.Control == "enabled" && (m.WorkspaceIDs == nil || slices.Contains(m.WorkspaceIDs, workspace))
}

func nodeOccupancy(ctx context.Context, q queryDB, id string) (int, error) {
	var occupied int
	err := q.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM runs WHERE manager_id=$1 AND NOT slot_released AND team_mode IS NULL) +
 (SELECT count(*) FROM agent_browser_leases WHERE manager_id=$1 AND NOT reclaimed) +
 (SELECT count(*) FROM team_supervisor_probes WHERE node_id=$1 AND NOT reclaimed) +
 (SELECT count(*) FROM team_workers w WHERE w.node_id=$1 AND (NOT w.process_reclaimed OR EXISTS(
  SELECT FROM team_dispatches d JOIN runs r ON r.id=d.run_id AND r.attempt_id=d.attempt_id
  WHERE d.worker_id=w.id AND d.state='active' AND NOT r.slot_released)))`, id).Scan(&occupied)
	return occupied, err
}
