package access

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
)

type store struct {
	db *sql.DB
	RoleStore
}

// RoleStore uses the query executor supplied by the caller.
type RoleStore struct{}

func scanPlatformUser(row core.Scanner) (core.PlatformUser, error) {
	var id, name string
	var role core.SiteRole
	err := row.Scan(&id, &name, &role)
	return PresentUser(id, name, role), core.DBError(err)
}

func (s store) platformUser(ctx context.Context, id string) (core.PlatformUser, error) {
	return scanPlatformUser(s.db.QueryRowContext(ctx, `SELECT id,display_name,site_role FROM platform_users WHERE id=$1`, id))
}

func readPlatformUsers(ctx context.Context, q core.QueryDB, lock bool) ([]core.PlatformUser, error) {
	query := `SELECT id,display_name,site_role FROM platform_users ORDER BY id`
	if lock {
		query += " FOR NO KEY UPDATE"
	}
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []core.PlatformUser{}
	for rows.Next() {
		user, err := scanPlatformUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (RoleStore) LockActorSiteRole(ctx context.Context, tx *sql.Tx, actor core.Actor) (core.SiteRole, error) {
	if actor.Bootstrap {
		return core.SuperAdmin, nil
	}
	var role core.SiteRole
	err := tx.QueryRowContext(ctx, `SELECT site_role FROM platform_users WHERE id=$1 FOR SHARE`, actor.User.ID).Scan(&role)
	return role, core.DBError(err)
}

func (RoleStore) ReadMemberRole(ctx context.Context, q core.QueryDB, workspaceID, userID string) (MemberRole, error) {
	var role MemberRole
	err := q.QueryRowContext(ctx, `SELECT role FROM workspace_memberships WHERE workspace_id=$1 AND user_id=$2`, workspaceID, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return NoMemberRole, nil
	}
	return role, err
}

func (s store) workspaceMembers(ctx context.Context, workspaceID string) ([]WorkspaceMember, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id,u.display_name,COALESCE(m.role,'none')
FROM platform_users u LEFT JOIN workspace_memberships m ON m.user_id=u.id AND m.workspace_id=$1
ORDER BY u.id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := []WorkspaceMember{}
	for rows.Next() {
		var member WorkspaceMember
		if err := rows.Scan(&member.ID, &member.Name, &member.Role); err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, rows.Err()
}

func (s store) saveSiteRole(ctx context.Context, tx *sql.Tx, id string, role core.SiteRole) error {
	_, err := tx.ExecContext(ctx, `UPDATE platform_users SET site_role=$2 WHERE id=$1`, id, role)
	return err
}

func (s store) lockMembershipWorkspace(ctx context.Context, tx *sql.Tx, workspaceID string) (string, error) {
	err := tx.QueryRowContext(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR UPDATE`, workspaceID).Scan(&workspaceID)
	return workspaceID, core.DBError(err)
}

func (s store) userName(ctx context.Context, tx *sql.Tx, userID string) (string, error) {
	var name string
	err := tx.QueryRowContext(ctx, `SELECT display_name FROM platform_users WHERE id=$1`, userID).Scan(&name)
	return name, core.DBError(err)
}

func (s store) saveMembership(ctx context.Context, tx *sql.Tx, workspaceID, userID string, role MemberRole) (int64, error) {
	var change sql.Result
	var err error
	if role == NoMemberRole {
		change, err = tx.ExecContext(ctx, `DELETE FROM workspace_memberships WHERE workspace_id=$1 AND user_id=$2`, workspaceID, userID)
	} else {
		change, err = tx.ExecContext(ctx, `INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES($1,$2,$3)
ON CONFLICT(workspace_id,user_id) DO UPDATE SET role=EXCLUDED.role WHERE workspace_memberships.role<>EXCLUDED.role`, workspaceID, userID, role)
	}
	if err != nil {
		return 0, err
	}
	return change.RowsAffected()
}

func (RoleStore) SeedWorkspaceMemberships(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO workspace_memberships(workspace_id,user_id,role)
VALUES($1,$2,$3),($1,$4,$5)`, id, DevelopmentWorkspaceAdmin, WorkspaceAdmin, DevelopmentQA, WorkspaceQA)
	return err
}

func (RoleStore) ReadSiteRole(ctx context.Context, q core.QueryDB, userID string) (core.SiteRole, error) {
	var role core.SiteRole
	err := q.QueryRowContext(ctx, `SELECT site_role FROM platform_users WHERE id=$1`, userID).Scan(&role)
	return role, core.DBError(err)
}

func (s store) resolveWorkspace(ctx context.Context, resource string, id string) (string, bool, error) {
	var query string
	switch resource {
	case "workspaces":
		query = `SELECT id,false FROM workspaces WHERE id=$1`
	case "tests":
		query = `SELECT workspace_id,false FROM tests WHERE id=$1`
	case "plans":
		query = `SELECT t.workspace_id,false FROM plans p JOIN tests t ON t.id=p.test_id WHERE p.id=$1`
	case "runs":
		query = `SELECT workspace_id,test_id IS NULL FROM runs WHERE id=$1`
	default:
		return "", false, core.ErrNotFound
	}
	var workspaceID string
	var isSettingsRun bool
	err := s.db.QueryRowContext(ctx, query, id).Scan(&workspaceID, &isSettingsRun)
	return workspaceID, isSettingsRun, core.DBError(err)
}
