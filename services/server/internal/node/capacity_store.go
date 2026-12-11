package node

import (
	"context"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/core"
)

type DispatchState struct {
	ID            string
	Capacity      int
	Revision      int
	Control       string
	WorkspaceIDs  pq.StringArray
	LastHeartbeat *time.Time
}

func readNodeDispatchState(ctx context.Context, q core.QueryDB, id string, lock bool) (DispatchState, error) {
	var manager DispatchState
	query := `SELECT id,COALESCE(capacity,0),dispatch_revision,dispatch_state,dispatch_workspace_ids,last_heartbeat_at FROM managers WHERE id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	err := q.QueryRowContext(ctx, query, id).Scan(&manager.ID, &manager.Capacity, &manager.Revision, &manager.Control, &manager.WorkspaceIDs, &manager.LastHeartbeat)
	return manager, core.DBError(err)
}

func (m DispatchState) Allows(workspace string) bool {
	return m.Control == "enabled" && (m.WorkspaceIDs == nil || slices.Contains(m.WorkspaceIDs, workspace))
}

func nodeOccupancy(ctx context.Context, q core.QueryDB, id string) (int, error) {
	var occupied int
	err := q.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM runs WHERE manager_id=$1 AND NOT slot_released) +
 (SELECT count(*) FROM agent_browser_leases WHERE manager_id=$1 AND NOT reclaimed)`, id).Scan(&occupied)
	return occupied, err
}

// DispatchState can lock the Manager row inside the caller's transaction.
// Acquire that lock before reserving a seat or binding a Run attempt.
func (s *Service) DispatchState(ctx context.Context, q core.QueryDB, id string, lock bool) (DispatchState, error) {
	return readNodeDispatchState(ctx, q, id, lock)
}

func (s *Service) Occupancy(ctx context.Context, q core.QueryDB, id string) (int, error) {
	return nodeOccupancy(ctx, q, id)
}
