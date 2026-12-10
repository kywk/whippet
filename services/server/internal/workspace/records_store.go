package workspace

import (
	"context"
	"database/sql"
	"errors"
	"github.com/whippet/whippet/services/server/internal/core"
)

func insertDraftWorkspace(ctx context.Context, q core.Execer, id, name string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO workspaces(id,name,lifecycle) VALUES($1,$2,'draft')`, id, name)
	return err
}

func insertWorkspaceConversation(ctx context.Context, q core.Execer, id, conversationID string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO conversations(id,workspace_id,owner_type) VALUES($1,$2,'workspace')`, conversationID, id)
	return err
}

func revokeRoleSecrets(ctx context.Context, q core.Execer, workspaceID, roleID string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_secrets SET revoked_at=COALESCE(revoked_at,now()) WHERE role_id=$1 AND workspace_id=$2`, roleID, workspaceID)
	return err
}

func configureWorkspaceRole(ctx context.Context, q core.Execer, workspaceID, roleID, secretRef string, version int) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_roles SET secret_ref=$3,secret_version=$4,configured=true WHERE id=$1 AND workspace_id=$2`, roleID, workspaceID, secretRef, version)
	return err
}

func disableWorkspaceRole(ctx context.Context, q core.Execer, workspaceID, roleID string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_roles SET configured=false WHERE id=$1 AND workspace_id=$2`, roleID, workspaceID)
	return err
}

func updateAccountConfig(ctx context.Context, q core.Execer, workspace string, config *WorkspaceConfig, projection WorkspaceSettings) error {
	_, err := q.ExecContext(ctx, `UPDATE workspaces SET canonical_config=$2,settings=$3 WHERE id=$1`,
		workspace, core.JSONText(config), SettingsJSON(&projection))
	return err
}

func insertWorkspaceSecret(ctx context.Context, q core.Execer, workspace, account, ref string, version int, nonce, sealed []byte) error {
	_, err := q.ExecContext(ctx, `INSERT INTO workspace_secrets(workspace_id,role_id,secret_ref,secret_version,nonce,ciphertext) VALUES($1,$2,$3,$4,$5,$6)`,
		workspace, account, ref, version, nonce, sealed)
	return err
}

func invalidateProposalRecord(ctx context.Context, q core.Execer, proposalID string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_proposals SET status='stale',invalidation_reason='base_revision_changed',
 scope_confirmed=false WHERE id=$1`, proposalID)
	return err
}

func promoteWorkspaceRole(ctx context.Context, q core.Execer, workspaceID, id string, ref RoleRef) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_roles SET secret_ref=$3,secret_version=$4,configured=true WHERE workspace_id=$1 AND id=$2`,
		workspaceID, id, ref.SecretRef, ref.SecretVersion)
	return err
}

func disableAccountRole(ctx context.Context, q core.Execer, workspaceID, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_roles SET configured=false WHERE workspace_id=$1 AND id=$2`, workspaceID, id)
	return err
}

func revokeAccountSecrets(ctx context.Context, q core.Execer, workspaceID, id string) error {
	_, err := q.ExecContext(ctx, `UPDATE workspace_secrets SET revoked_at=COALESCE(revoked_at,now()) WHERE workspace_id=$1 AND role_id=$2`, workspaceID, id)
	return err
}

func lockCredentialRole(ctx context.Context, q core.QueryDB, workspace, role string) (RoleRef, error) {
	ref, err := scanWorkspaceRole(q.QueryRowContext(ctx, `SELECT id,secret_ref,secret_version,configured FROM workspace_roles WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, role, workspace))
	return ref, core.DBError(err)
}

func readWorkspaceSecret(ctx context.Context, q core.QueryDB, workspace string, binding LoginBinding) (nonce, encrypted []byte, err error) {
	err = q.QueryRowContext(ctx, `SELECT nonce,ciphertext FROM workspace_secrets WHERE workspace_id=$1 AND role_id=$2
 AND secret_ref=$3 AND secret_version=$4 AND revoked_at IS NULL`,
		workspace, binding.AccountID, binding.SecretRef, binding.SecretVersion).Scan(&nonce, &encrypted)
	return nonce, encrypted, err
}

func ensureWorkspaceAccount(ctx context.Context, tx *sql.Tx, workspace, account string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO workspace_roles(id,workspace_id) VALUES($1,$2) ON CONFLICT(id) DO NOTHING`, account, workspace)
	if err != nil {
		return err
	}
	var owner string
	if err := tx.QueryRowContext(ctx, `SELECT workspace_id FROM workspace_roles WHERE id=$1`, account).Scan(&owner); err != nil {
		return err
	}
	if owner != workspace {
		return core.ErrNotFound
	}
	return nil
}

func nextAccountSecret(ctx context.Context, tx *sql.Tx, workspace, account string) (ref string, version int, err error) {
	err = tx.QueryRowContext(ctx, `SELECT secret_ref,secret_version FROM workspace_secrets WHERE workspace_id=$1 AND role_id=$2
 ORDER BY secret_version DESC LIMIT 1`, workspace, account).Scan(&ref, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return core.NewID(), 1, nil
	}
	return ref, version + 1, err
}

func revokeDraftSecret(ctx context.Context, tx *sql.Tx, workspace, account string, draft proposalCredential) error {
	if draft.SecretRef == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE workspace_secrets s SET revoked_at=COALESCE(revoked_at,now())
 WHERE s.workspace_id=$1 AND s.role_id=$2 AND s.secret_ref=$3 AND s.secret_version=$4
 AND NOT EXISTS (SELECT FROM workspace_roles a WHERE a.id=s.role_id AND a.workspace_id=s.workspace_id AND a.configured
 AND a.secret_ref=s.secret_ref AND a.secret_version=s.secret_version)`, workspace, account, draft.SecretRef, draft.SecretVersion)
	return err
}

func saveProposalLoginState(ctx context.Context, tx *sql.Tx, proposal WorkspaceProposal) error {
	_, err := tx.ExecContext(ctx, `UPDATE workspace_proposals SET login_state=$2 WHERE id=$1`, proposal.ID, core.JSONText(proposal.loginState))
	return err
}

func ForTest(ctx context.Context, q core.QueryDB, testID string) (Workspace, error) {
	var id string
	if err := q.QueryRowContext(ctx, `SELECT workspace_id FROM tests WHERE id=$1`, testID).Scan(&id); err != nil {
		return Workspace{}, core.DBError(err)
	}
	w, pid, err := ReadCore(ctx, q, id, false)
	if err != nil {
		return w, err
	}
	return FillWorkspace(ctx, q, w, pid, false)
}
