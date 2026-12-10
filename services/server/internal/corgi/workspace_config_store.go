package corgi

import (
	"context"
	"database/sql"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

func writeWorkspaceHealth(ctx context.Context, q core.Execer, workspace string, version int, code string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_gateway_configs
		SET last_health_error_code=NULLIF($3,''),last_health_checked_at=now(),updated_at=now()
		WHERE workspace_id=$1 AND key_version=$2`, workspace, version, code)
	return err
}

func upsertWorkspaceConfig(ctx context.Context, q core.QueryDB, workspace, remoteWorkspace, project string, version int, nonce, key []byte, expires *time.Time, authorType, authorID, externalType, externalID, browserType, browserID any) *sql.Row {
	return q.QueryRowContext(ctx, `INSERT INTO workspace_gateway_configs
		(workspace_id,corgi_workspace_id,corgi_project_id,key_version,key_nonce,key_ciphertext,key_expires_at,
		 author_target_type,author_target_id,external_target_type,external_target_id,browser_target_type,browser_target_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (workspace_id) DO UPDATE SET
		 corgi_workspace_id=EXCLUDED.corgi_workspace_id,corgi_project_id=EXCLUDED.corgi_project_id,
		 key_version=EXCLUDED.key_version,key_nonce=EXCLUDED.key_nonce,key_ciphertext=EXCLUDED.key_ciphertext,
		 key_expires_at=EXCLUDED.key_expires_at,author_target_type=EXCLUDED.author_target_type,author_target_id=EXCLUDED.author_target_id,
		 external_target_type=EXCLUDED.external_target_type,external_target_id=EXCLUDED.external_target_id,
		 browser_target_type=EXCLUDED.browser_target_type,browser_target_id=EXCLUDED.browser_target_id,updated_at=now()
		RETURNING `+gatewayWorkspaceConfigColumns, workspace, remoteWorkspace, project, version, nonce, key, expires, authorType, authorID, externalType, externalID, browserType, browserID)
}

func lockConfigWorkspace(ctx context.Context, q core.QueryDB, workspace string) (string, error) {
	var locked string
	err := q.QueryRowContext(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`, workspace).Scan(&locked)
	return locked, err
}

const gatewayWorkspaceConfigColumns = `workspace_id,corgi_workspace_id,corgi_project_id,key_version,key_expires_at,
	COALESCE(author_target_type,''),COALESCE(author_target_id,''),
	COALESCE(external_target_type,''),COALESCE(external_target_id,''),
	COALESCE(browser_target_type,''),COALESCE(browser_target_id,''),
	last_health_error_code,last_health_checked_at,updated_at`

func scanGatewayWorkspaceConfig(row core.Scanner, key *SealedProjectKey) (GatewayWorkspaceConfig, error) {
	var config GatewayWorkspaceConfig
	var author, external, browser GatewayWorkspaceTarget
	fields := []any{&config.WorkspaceID, &config.CorgiWorkspaceID, &config.CorgiProjectID, &config.KeyVersion, &config.KeyExpiresAt,
		&author.Type, &author.ID, &external.Type, &external.ID, &browser.Type, &browser.ID,
		&config.LastHealthErrorCode, &config.LastHealthCheckedAt, &config.UpdatedAt}
	if key != nil {
		fields = append(fields, &key.nonce, &key.ciphertext)
	}
	if err := row.Scan(fields...); err != nil {
		return GatewayWorkspaceConfig{}, core.DBError(err)
	}
	config.AuthorTarget, config.ExternalTarget, config.BrowserTarget = author.optional(), external.optional(), browser.optional()
	return config, nil
}

func readWorkspaceConfig(ctx context.Context, q core.QueryDB, workspaceID string, key *SealedProjectKey) (GatewayWorkspaceConfig, error) {
	columns := gatewayWorkspaceConfigColumns
	if key != nil {
		columns += `,key_nonce,key_ciphertext`
	}
	return scanGatewayWorkspaceConfig(q.QueryRowContext(ctx, `SELECT `+columns+` FROM workspace_gateway_configs WHERE workspace_id=$1`, workspaceID), key)
}

// ReadSealedProjectKey retrieves encrypted key material without opening it.
func ReadSealedProjectKey(ctx context.Context, q core.QueryDB, workspace string) (SealedProjectKey, error) {
	var key SealedProjectKey
	_, err := readWorkspaceConfig(ctx, q, workspace, &key)
	return key, err
}
