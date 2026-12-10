package workspace

import (
	"context"
	"database/sql"
	"github.com/whippet/whippet/services/server/internal/core"
)

func renameWorkspaceRecord(ctx context.Context, q core.Execer, id, name string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET management_name=$2,management_revision=management_revision+1 WHERE id=$1`, id, name)
	return err
}

func startWorkspaceArchive(ctx context.Context, q core.Execer, id string, next ArchiveStatus, mode string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET archive_status=$2,archive_mode=$3,
 archive_started_at=COALESCE(archive_started_at,now()),archived_at=CASE WHEN $2='archived' THEN now() END,
 management_revision=management_revision+1 WHERE id=$1`, id, next, mode)
	return err
}

func restoreWorkspaceRecord(ctx context.Context, q core.Execer, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET archive_status='active',archive_mode=NULL,archive_started_at=NULL,archived_at=NULL,
 management_revision=management_revision+1 WHERE id=$1`, id)
	return err
}

func finishWorkspaceArchive(ctx context.Context, q core.Execer, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET archive_status='archived',archived_at=now(),
 management_revision=management_revision+1 WHERE id=$1`, id)
	return err
}

func lockWorkspaceSummary(ctx context.Context, q core.QueryDB, id string, role core.SiteRole) (Summary, error) {
	return scanWorkspaceSummary(q.QueryRowContext(ctx, `SELECT `+workspaceSummaryColumns+` FROM workspaces w WHERE w.id=$1 FOR NO KEY UPDATE OF w`, id), role)
}

func lockArchivingWorkspaces(ctx context.Context, q core.QueryDB) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM workspaces WHERE archive_status='archiving' ORDER BY id FOR NO KEY UPDATE SKIP LOCKED`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

func listManagedWorkspaces(ctx context.Context, q core.QueryDB, role core.SiteRole, state string, cursor *string, limit int) ([]Summary, *string, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+workspaceSummaryColumns+` FROM workspaces w
 WHERE ($1='all' OR w.archive_status=$1) AND ($2::uuid IS NULL OR w.id>$2)
 ORDER BY w.id LIMIT $3`, state, cursor, limit+1)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := []Summary{}
	for rows.Next() {
		item, err := scanWorkspaceSummary(rows, role)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(items) > limit {
		return items[:limit], &items[limit-1].ID, nil
	}
	return items, nil, nil
}

func readManagedWorkspace(ctx context.Context, q core.QueryDB, id string, role core.SiteRole) (ManagedWorkspace, error) {
	var item ManagedWorkspace
	impact := &item.Impact
	row := q.QueryRowContext(ctx, `SELECT `+workspaceSummaryColumns+`,r.queued,r.active,
 (SELECT count(*) FROM external_author_claims WHERE workspace_id=w.id AND state='active'),
 (SELECT count(*) FROM agent_browser_leases WHERE workspace_id=w.id AND NOT reclaimed),r.unreleased
 FROM workspaces w CROSS JOIN LATERAL (
  SELECT count(*) FILTER (WHERE status='queued') AS queued,
         count(*) FILTER (WHERE `+workspaceBusyRun+`) AS active,
         count(*) FILTER (WHERE manager_id IS NOT NULL AND NOT slot_released) AS unreleased
  FROM runs WHERE workspace_id=w.id AND `+workspaceUnfinishedRun+`
 ) r WHERE w.id=$1`, id)
	var err error
	item.Workspace, err = scanWorkspaceSummary(row, role, &impact.QueuedRuns, &impact.ActiveRuns, &impact.ExternalClaims, &impact.BrowserLeases, &impact.UnreleasedRunSlots)
	return item, err
}

func LockWorkStatus(ctx context.Context, tx *sql.Tx, id string) (ArchiveStatus, error) {
	var status ArchiveStatus
	err := tx.QueryRowContext(ctx, `SELECT archive_status FROM workspaces WHERE id=$1 FOR SHARE`, id).Scan(&status)
	return status, core.DBError(err)
}

func (s *Service) ReadWorkStatus(ctx context.Context, id string) (ArchiveStatus, error) {
	return s.store.readWorkStatus(ctx, id)
}

func (s store) readWorkStatus(ctx context.Context, id string) (ArchiveStatus, error) {
	var status ArchiveStatus
	err := s.db.QueryRowContext(ctx, `SELECT archive_status FROM workspaces WHERE id=$1`, id).Scan(&status)
	return status, err
}
