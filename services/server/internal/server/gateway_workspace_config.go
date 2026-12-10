package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

type GatewayWorkspaceTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type GatewayWorkspaceRouting struct {
	CorgiWorkspaceID string                  `json:"corgiWorkspaceId"`
	CorgiProjectID   string                  `json:"corgiProjectId"`
	AuthorTarget     *GatewayWorkspaceTarget `json:"authorTarget"`
	ExternalTarget   *GatewayWorkspaceTarget `json:"externalTarget"`
	BrowserTarget    *GatewayWorkspaceTarget `json:"browserTarget"`
}

type GatewayWorkspaceConfig struct {
	GatewayWorkspaceRouting
	WorkspaceID         string     `json:"workspaceId"`
	KeyVersion          int        `json:"keyVersion"`
	KeyExpiresAt        *time.Time `json:"keyExpiresAt"`
	LastHealthErrorCode *string    `json:"lastHealthErrorCode"`
	LastHealthCheckedAt *time.Time `json:"lastHealthCheckedAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
}

// Nil fields keep their current values. A supplied Routing replaces all three
// targets, including clearing any nil targets.
type GatewayWorkspaceConfigUpdate struct {
	Routing      *GatewayWorkspaceRouting
	ProjectKey   *string `json:"-"`
	KeyExpiresAt *time.Time
}

func validGatewayProjectKey(key string) bool {
	if len(key) < 1 || len(key) > 4096 {
		return false
	}
	for i := range len(key) {
		if key[i] < 0x21 || key[i] > 0x7e {
			return false
		}
	}
	return true
}

func (r GatewayWorkspaceRouting) valid() bool {
	if !agentgateway.ValidID(r.CorgiWorkspaceID) || !agentgateway.ValidID(r.CorgiProjectID) {
		return false
	}
	seen := make(map[GatewayWorkspaceTarget]bool, 3)
	for _, target := range []*GatewayWorkspaceTarget{r.AuthorTarget, r.ExternalTarget, r.BrowserTarget} {
		if target == nil {
			continue
		}
		if (target.Type != "agent" && target.Type != "group") || !agentgateway.ValidID(target.ID) || seen[*target] {
			return false
		}
		seen[*target] = true
	}
	return true
}

func (t *GatewayWorkspaceTarget) columns() (any, any) {
	if t == nil {
		return nil, nil
	}
	return t.Type, t.ID
}

func (t GatewayWorkspaceTarget) optional() *GatewayWorkspaceTarget {
	if t.Type == "" {
		return nil
	}
	return &t
}

type gatewayWorkspaceKey struct {
	nonce, ciphertext []byte
}

func (c GatewayWorkspaceConfig) projectKeyAAD() []byte {
	return []byte(fmt.Sprintf("whippet:corgi-project-key:%s:%s:%s:%d", c.WorkspaceID, c.CorgiWorkspaceID, c.CorgiProjectID, c.KeyVersion))
}

func (k *gatewayWorkspaceKey) seal(vault *SecretVault, config GatewayWorkspaceConfig, projectKey string) error {
	// Corgi IDs may contain colons. Authenticate their boundary as well as the
	// contract's colon-delimited AAD so shifting a colon cannot rebind a key.
	var err error
	k.nonce, k.ciphertext, err = vault.SealModelKey(config.projectKeyAAD(), config.CorgiWorkspaceID+"\x00"+projectKey)
	return err
}

func (k gatewayWorkspaceKey) open(vault *SecretVault, config GatewayWorkspaceConfig) (string, error) {
	plaintext, err := vault.OpenModelKey(config.projectKeyAAD(), k.nonce, k.ciphertext)
	if err != nil {
		return "", err
	}
	workspace, projectKey, ok := strings.Cut(plaintext, "\x00")
	if !ok || workspace != config.CorgiWorkspaceID || projectKey == "" {
		return "", ErrSecretsUnavailable
	}
	return projectKey, nil
}

const gatewayWorkspaceConfigColumns = `workspace_id,corgi_workspace_id,corgi_project_id,key_version,key_expires_at,
	COALESCE(author_target_type,''),COALESCE(author_target_id,''),
	COALESCE(external_target_type,''),COALESCE(external_target_id,''),
	COALESCE(browser_target_type,''),COALESCE(browser_target_id,''),
	last_health_error_code,last_health_checked_at,updated_at`

func scanGatewayWorkspaceConfig(row scanner, key *gatewayWorkspaceKey) (GatewayWorkspaceConfig, error) {
	var config GatewayWorkspaceConfig
	var author, external, browser GatewayWorkspaceTarget
	fields := []any{&config.WorkspaceID, &config.CorgiWorkspaceID, &config.CorgiProjectID, &config.KeyVersion, &config.KeyExpiresAt,
		&author.Type, &author.ID, &external.Type, &external.ID, &browser.Type, &browser.ID,
		&config.LastHealthErrorCode, &config.LastHealthCheckedAt, &config.UpdatedAt}
	if key != nil {
		fields = append(fields, &key.nonce, &key.ciphertext)
	}
	if err := row.Scan(fields...); err != nil {
		return GatewayWorkspaceConfig{}, dbError(err)
	}
	config.AuthorTarget, config.ExternalTarget, config.BrowserTarget = author.optional(), external.optional(), browser.optional()
	return config, nil
}

func readGatewayWorkspaceConfig(ctx context.Context, q queryDB, workspaceID string, key *gatewayWorkspaceKey) (GatewayWorkspaceConfig, error) {
	columns := gatewayWorkspaceConfigColumns
	if key != nil {
		columns += `,key_nonce,key_ciphertext`
	}
	return scanGatewayWorkspaceConfig(q.QueryRowContext(ctx, `SELECT `+columns+` FROM workspace_gateway_configs WHERE workspace_id=$1`, workspaceID), key)
}

// GatewayWorkspaceConfig reads routing and health metadata for a configured Workspace.
func (p *Postgres) GatewayWorkspaceConfig(ctx context.Context, workspaceID string) (GatewayWorkspaceConfig, error) {
	if !ValidID(workspaceID) {
		return GatewayWorkspaceConfig{}, ErrInvalid
	}
	return readGatewayWorkspaceConfig(ctx, p.DB, workspaceID, nil)
}

// SaveGatewayWorkspaceConfig creates, edits or rotates a Workspace configuration.
// Passing only a ProjectKey rotates it while preserving the current routing.
func (p *Postgres) SaveGatewayWorkspaceConfig(ctx context.Context, workspaceID string, update GatewayWorkspaceConfigUpdate) (GatewayWorkspaceConfig, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return GatewayWorkspaceConfig{}, err
	}
	defer tx.Rollback()
	config, err := p.saveGatewayWorkspaceConfig(ctx, tx, workspaceID, update)
	if err != nil {
		return GatewayWorkspaceConfig{}, err
	}
	if err = tx.Commit(); err != nil {
		return GatewayWorkspaceConfig{}, err
	}
	return config, nil
}

func (p *Postgres) saveGatewayWorkspaceConfig(ctx context.Context, tx *sql.Tx, workspaceID string, update GatewayWorkspaceConfigUpdate) (GatewayWorkspaceConfig, error) {
	if !ValidID(workspaceID) || (update.Routing != nil && !update.Routing.valid()) || (update.ProjectKey != nil && !validGatewayProjectKey(*update.ProjectKey)) {
		return GatewayWorkspaceConfig{}, ErrInvalid
	}
	// Admission holds FOR SHARE on the same Workspace through reservation.
	// Lock the parent even on first configuration and read after taking the lock.
	if err := tx.QueryRowContext(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR NO KEY UPDATE`, workspaceID).Scan(&workspaceID); err != nil {
		return GatewayWorkspaceConfig{}, dbError(err)
	}
	var key gatewayWorkspaceKey
	current, err := readGatewayWorkspaceConfig(ctx, tx, workspaceID, &key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return GatewayWorkspaceConfig{}, err
	}
	next := current
	next.WorkspaceID = workspaceID
	if update.Routing != nil {
		next.GatewayWorkspaceRouting = *update.Routing
	}
	if current.KeyVersion == 0 && (update.ProjectKey == nil ||
		(next.AuthorTarget == nil && next.ExternalTarget == nil && next.BrowserTarget == nil)) {
		return GatewayWorkspaceConfig{}, ErrInvalid
	}
	if update.KeyExpiresAt != nil {
		next.KeyExpiresAt = update.KeyExpiresAt
	}
	scopeChanged := current.CorgiWorkspaceID != next.CorgiWorkspaceID || current.CorgiProjectID != next.CorgiProjectID
	if scopeChanged {
		var pending bool
		if err := tx.QueryRowContext(ctx, `SELECT
			EXISTS (SELECT FROM gateway_author_dispatches WHERE workspace_id=$1 AND settled_at IS NULL)
			OR EXISTS (SELECT FROM gateway_browser_reservations b JOIN agent_browser_leases l USING(session_id)
				WHERE l.workspace_id=$1 AND b.settled_at IS NULL)`, workspaceID).Scan(&pending); err != nil {
			return GatewayWorkspaceConfig{}, err
		}
		if pending {
			return GatewayWorkspaceConfig{}, ErrConflict
		}
	}
	if update.ProjectKey != nil || scopeChanged {
		if current.KeyVersion == math.MaxInt32 {
			return GatewayWorkspaceConfig{}, ErrConflict
		}
		var projectKey string
		if update.ProjectKey != nil {
			projectKey = *update.ProjectKey
		} else {
			projectKey, err = key.open(p.SecretVault(), current)
			if err != nil {
				return GatewayWorkspaceConfig{}, err
			}
		}
		next.KeyVersion++
		if err := key.seal(p.SecretVault(), next, projectKey); err != nil {
			return GatewayWorkspaceConfig{}, err
		}
	}
	authorType, authorID := next.AuthorTarget.columns()
	externalType, externalID := next.ExternalTarget.columns()
	browserType, browserID := next.BrowserTarget.columns()
	return scanGatewayWorkspaceConfig(tx.QueryRowContext(ctx, `INSERT INTO workspace_gateway_configs
		(workspace_id,corgi_workspace_id,corgi_project_id,key_version,key_nonce,key_ciphertext,key_expires_at,
		 author_target_type,author_target_id,external_target_type,external_target_id,browser_target_type,browser_target_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (workspace_id) DO UPDATE SET
		 corgi_workspace_id=EXCLUDED.corgi_workspace_id,corgi_project_id=EXCLUDED.corgi_project_id,
		 key_version=EXCLUDED.key_version,key_nonce=EXCLUDED.key_nonce,key_ciphertext=EXCLUDED.key_ciphertext,
		 key_expires_at=EXCLUDED.key_expires_at,author_target_type=EXCLUDED.author_target_type,author_target_id=EXCLUDED.author_target_id,
		 external_target_type=EXCLUDED.external_target_type,external_target_id=EXCLUDED.external_target_id,
		 browser_target_type=EXCLUDED.browser_target_type,browser_target_id=EXCLUDED.browser_target_id,updated_at=now()
		RETURNING `+gatewayWorkspaceConfigColumns, workspaceID, next.CorgiWorkspaceID, next.CorgiProjectID,
		next.KeyVersion, key.nonce, key.ciphertext, next.KeyExpiresAt, authorType, authorID, externalType, externalID, browserType, browserID), nil)
}

// RecordGatewayWorkspaceHealth records a result for the key version used by a
// Corgi call. An empty error code clears the error. Results for old keys expire.
func (p *Postgres) RecordGatewayWorkspaceHealth(ctx context.Context, workspaceID string, keyVersion int, errorCode string) error {
	if !ValidID(workspaceID) || keyVersion < 1 || keyVersion > math.MaxInt32 || (errorCode != "" && !agentgateway.ValidID(errorCode)) {
		return ErrInvalid
	}
	_, err := p.DB.ExecContext(ctx, `UPDATE workspace_gateway_configs
		SET last_health_error_code=NULLIF($3,''),last_health_checked_at=now(),updated_at=now()
		WHERE workspace_id=$1 AND key_version=$2`, workspaceID, keyVersion, errorCode)
	return err
}

// GatewayWorkspaceClientCache keeps one consumer client per Workspace for a
// Store and Corgi endpoint. Each lookup observes the persisted key version.
type GatewayWorkspaceClientCache struct {
	store   *Postgres
	baseURL string
	mu      sync.Mutex
	clients map[string]gatewayWorkspaceCachedClient
}

type gatewayWorkspaceCachedClient struct {
	client                           *agentgateway.Client
	vault                            *SecretVault
	corgiWorkspaceID, corgiProjectID string
	keyVersion                       int
	key                              gatewayWorkspaceKey
}

func NewGatewayWorkspaceClientCache(store *Postgres, baseURL string) *GatewayWorkspaceClientCache {
	return &GatewayWorkspaceClientCache{store: store, baseURL: baseURL, clients: make(map[string]gatewayWorkspaceCachedClient)}
}

// Client returns a credential-bound client and the configuration from the same
// database snapshot. Use config.KeyVersion when recording a health result.
func (c *GatewayWorkspaceClientCache) Client(ctx context.Context, workspaceID string) (*agentgateway.Client, GatewayWorkspaceConfig, error) {
	return c.client(ctx, c.store.DB, workspaceID)
}

func (c *GatewayWorkspaceClientCache) client(ctx context.Context, q queryDB, workspaceID string) (*agentgateway.Client, GatewayWorkspaceConfig, error) {
	if !ValidID(workspaceID) {
		return nil, GatewayWorkspaceConfig{}, ErrInvalid
	}
	var key gatewayWorkspaceKey
	config, err := readGatewayWorkspaceConfig(ctx, q, workspaceID, &key)
	if err != nil {
		return nil, GatewayWorkspaceConfig{}, err
	}
	vault := c.store.SecretVault()
	c.mu.Lock()
	defer c.mu.Unlock()
	cached := c.clients[config.WorkspaceID]
	// Check the authenticated fields and sealed bytes even on a version hit.
	if cached.keyVersion == config.KeyVersion && cached.vault == vault &&
		cached.corgiWorkspaceID == config.CorgiWorkspaceID && cached.corgiProjectID == config.CorgiProjectID &&
		bytes.Equal(cached.key.nonce, key.nonce) && bytes.Equal(cached.key.ciphertext, key.ciphertext) {
		return cached.client, config, nil
	}
	projectKey, err := key.open(vault, config)
	if err != nil {
		return nil, config, err
	}
	client, err := agentgateway.New(c.baseURL, projectKey)
	if err != nil {
		return nil, config, err
	}
	// A delayed reader may finish after a reader of the newly rotated key.
	if cached.keyVersion <= config.KeyVersion {
		c.clients[config.WorkspaceID] = gatewayWorkspaceCachedClient{
			client: client, vault: vault, keyVersion: config.KeyVersion, key: key,
			corgiWorkspaceID: config.CorgiWorkspaceID, corgiProjectID: config.CorgiProjectID,
		}
	}
	return client, config, nil
}
