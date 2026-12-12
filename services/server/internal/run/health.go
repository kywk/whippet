package run

import (
	"context"
	"time"
)

// LastExecutionEvidence accepts only a reclaimed, successful browser run.
// A generic pass cannot prove site connectivity. Require an inspection that
// actually observed its target and whose authorization is still current.
func (p *Service) LastExecutionEvidence(ctx context.Context, workspace, manager string, site bool) (time.Time, error) {
	var at time.Time
	err := p.db.QueryRowContext(ctx, `SELECT r.finished_at FROM runs r
 JOIN workspaces w ON w.id=r.workspace_id
 WHERE r.workspace_id=$1 AND r.manager_id=$2 AND r.attempt_id IS NOT NULL
 AND r.kind<>'author' AND r.status='succeeded' AND r.slot_released
 AND r.finished_at IS NOT NULL
 AND (NOT $3 OR (r.authorization_revision=w.authorization_revision AND EXISTS
 (SELECT 1 FROM inspection_runs i WHERE i.workspace_id=r.workspace_id AND i.run_id=r.id AND i.observed_target)))
 ORDER BY r.finished_at DESC LIMIT 1`, workspace, manager, site).Scan(&at)
	return at, err
}
