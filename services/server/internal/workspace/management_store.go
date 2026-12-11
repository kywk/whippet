package workspace

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func ManagementStatus(ctx context.Context, q core.QueryDB, workspaceID string, lock bool) (state, mode string, err error) {
	query := `SELECT archive_status,COALESCE(archive_mode,'') FROM workspaces WHERE id=$1`
	if lock {
		query += ` FOR NO KEY UPDATE`
	}
	err = q.QueryRowContext(ctx, query, workspaceID).Scan(&state, &mode)
	return state, mode, core.DBError(err)
}

func ManagementError(state string) error {
	switch state {
	case "active":
		return nil
	case "archiving":
		return ErrManagementArchiving
	case "archived":
		return ErrManagementArchived
	default:
		return core.ErrConflict
	}
}

func LockActiveManagementWorkspace(ctx context.Context, tx *sql.Tx, workspaceID string) error {
	state, _, err := ManagementStatus(ctx, tx, workspaceID, true)
	if err != nil {
		return err
	}
	return ManagementError(state)
}

const (
	ErrManagementArchiving core.ManagementError = "workspace_archiving"
	ErrManagementArchived  core.ManagementError = "workspace_archived"
)
