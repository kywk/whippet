package access

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

const agentTokenColumns = `id,workspace_id,name,created_at,revoked_at,last_used_at`

func scanAgentToken(row core.Scanner) (core.AgentToken, error) {
	var item core.AgentToken
	var revoked, used sql.NullTime
	err := row.Scan(&item.ID, &item.WorkspaceID, &item.Name, &item.CreatedAt, &revoked, &used)
	if err != nil {
		return core.AgentToken{}, core.DBError(err)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if revoked.Valid {
		t := revoked.Time.UTC()
		item.RevokedAt = &t
	}
	if used.Valid {
		t := used.Time.UTC()
		item.LastUsedAt = &t
	}
	return item, nil
}

func (s store) listAgentTokens(ctx context.Context, workspace string) ([]core.AgentToken, error) {
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id=$1)`, workspace).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, core.ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+agentTokenColumns+` FROM agent_tokens WHERE workspace_id=$1 AND NOT seat ORDER BY created_at DESC,id DESC`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []core.AgentToken{}
	for rows.Next() {
		item, err := scanAgentToken(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s store) createAgentToken(ctx context.Context, tx *sql.Tx, workspace, name string, digest []byte) (core.AgentToken, error) {
	return scanAgentToken(tx.QueryRowContext(ctx, `INSERT INTO agent_tokens(id,workspace_id,name,token_hash)
		SELECT $1,id,$3,$4 FROM workspaces WHERE id=$2 RETURNING `+agentTokenColumns, core.NewID(), workspace, name, digest))
}

func (s store) lockTokenRevocation(ctx context.Context, tx *sql.Tx, workspace, id string) (bool, error) {
	var revoked bool
	err := tx.QueryRowContext(ctx, `SELECT revoked_at IS NOT NULL FROM agent_tokens
 WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, workspace, id).Scan(&revoked)
	return revoked, core.DBError(err)
}

func (s store) revokeToken(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE agent_tokens SET revoked_at=now()
 WHERE id=$1 AND revoked_at IS NULL`, id)
	return err
}

func (s store) touchToken(ctx context.Context, digest []byte) (core.AgentToken, error) {
	return scanAgentToken(s.db.QueryRowContext(ctx, `UPDATE agent_tokens SET last_used_at=now()
		WHERE token_hash=$1 AND revoked_at IS NULL RETURNING `+agentTokenColumns, digest))
}

// TokenStateStore checks token state using the caller's transaction or pool.
type TokenStateStore struct{}

func (TokenStateStore) FindAgentTokenForUpdate(ctx context.Context, tx *sql.Tx, workspaceID, tokenID string) (core.AgentToken, error) {
	return scanAgentToken(tx.QueryRowContext(ctx, `SELECT `+agentTokenColumns+` FROM agent_tokens WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, tokenID, workspaceID))
}

func (TokenStateStore) AgentTokenActive(ctx context.Context, q core.QueryDB, workspaceID, tokenID string) (bool, error) {
	var active bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM agent_tokens WHERE id=$1 AND workspace_id=$2 AND revoked_at IS NULL)`, tokenID, workspaceID).Scan(&active)
	return active, err
}

func (TokenStateStore) LockActiveAgentToken(ctx context.Context, tx *sql.Tx, tokenID, workspaceID string) error {
	var workspace string
	var revoked sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT workspace_id,revoked_at FROM agent_tokens WHERE id=$1 FOR UPDATE`, tokenID).Scan(&workspace, &revoked); err != nil || workspace != workspaceID || revoked.Valid {
		return core.ErrNotFound
	}
	return nil
}

func (TokenStateStore) LockScopedAgentToken(ctx context.Context, tx *sql.Tx, token core.AgentToken, exclusive bool) error {
	query := `SELECT revoked_at FROM agent_tokens WHERE id=$1 AND workspace_id=$2 FOR SHARE`
	if exclusive {
		query = `SELECT revoked_at FROM agent_tokens WHERE id=$1 AND workspace_id=$2 FOR UPDATE`
	}
	var revoked sql.NullTime
	if err := tx.QueryRowContext(ctx, query, token.ID, token.WorkspaceID).Scan(&revoked); err != nil || revoked.Valid {
		return core.ErrNotFound
	}
	return nil
}
