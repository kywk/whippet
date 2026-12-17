package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// withAgentAdmin enables the agent source management routes on the real
// agentaccess.Service. prober stays nil until the model channel prober is
// wired; probe then answers provider_unavailable.
func (s *services) withAgentAdmin(api *httpapi.API, prober httpapi.AgentProber) *httpapi.API {
	if s.DB == nil {
		return api
	}
	return api.WithAgentAdmin(httpapi.AgentAdmin{
		Admin:   agentaccess.NewService(s.DB),
		Secrets: agentSecretStore{db: s.DB, vault: func() *workspace.SecretVault { return s.WorkspaceService.SecretVault() }},
		Prober:  prober,
	})
}

// agentSecretStore seals source secrets with the deployment SecretVault into
// agent_source_secrets. Rotation revokes earlier rows; plaintext is never read
// back through HTTP.
type agentSecretStore struct {
	db    *sql.DB
	vault func() *workspace.SecretVault
}

const agentSecretRole = "agent-source"

func (a agentSecretStore) AgentSecretsAvailable() bool { return a.vault() != nil }
func (a agentSecretStore) NewAgentSecretRef() string   { return core.NewID() }

func (a agentSecretStore) StoreAgentSecret(ctx context.Context, sourceID, ref, plaintext string) error {
	vault := a.vault()
	if vault == nil {
		return workspace.ErrSecretsUnavailable
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(secret_version),0)+1 FROM agent_source_secrets WHERE source_id=$1`, sourceID).Scan(&version); err != nil {
		return err
	}
	nonce, sealed, err := vault.Seal(sourceID, agentSecretRole, ref, version, workspace.CredentialValues{Password: plaintext})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agent_source_secrets SET revoked_at=now() WHERE source_id=$1 AND revoked_at IS NULL`, sourceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO agent_source_secrets(secret_ref,source_id,secret_version,nonce,ciphertext) VALUES($1,$2,$3,$4,$5)`,
		ref, sourceID, version, nonce, sealed); err != nil {
		return err
	}
	return tx.Commit()
}

func (a agentSecretStore) AgentSecretConfigured(ctx context.Context, ref string) (bool, error) {
	var ok bool
	err := a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_source_secrets WHERE secret_ref=$1 AND revoked_at IS NULL)`, ref).Scan(&ok)
	return ok, err
}
