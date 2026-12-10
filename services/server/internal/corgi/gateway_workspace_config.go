package corgi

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
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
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

type SealedProjectKey struct {
	nonce, ciphertext []byte
}

func (c GatewayWorkspaceConfig) projectKeyAAD() []byte {
	return []byte(fmt.Sprintf("whippet:corgi-project-key:%s:%s:%s:%d", c.WorkspaceID, c.CorgiWorkspaceID, c.CorgiProjectID, c.KeyVersion))
}

func (k *SealedProjectKey) seal(vault *workspace.SecretVault, config GatewayWorkspaceConfig, projectKey string) error {
	// Corgi IDs may contain colons. Authenticate their boundary as well as the
	// contract's colon-delimited AAD so shifting a colon cannot rebind a key.
	var err error
	k.nonce, k.ciphertext, err = vault.SealModelKey(config.projectKeyAAD(), config.CorgiWorkspaceID+"\x00"+projectKey)
	return err
}

func (k SealedProjectKey) Open(vault *workspace.SecretVault, config GatewayWorkspaceConfig) (string, error) {
	plaintext, err := vault.OpenModelKey(config.projectKeyAAD(), k.nonce, k.ciphertext)
	if err != nil {
		return "", err
	}
	keyWorkspace, projectKey, ok := strings.Cut(plaintext, "\x00")
	if !ok || keyWorkspace != config.CorgiWorkspaceID || projectKey == "" {
		return "", workspace.ErrSecretsUnavailable
	}
	return projectKey, nil
}

// GatewayWorkspaceConfig reads routing and health metadata for a configured Workspace.
func (p *Service) GatewayWorkspaceConfig(ctx context.Context, workspaceID string) (GatewayWorkspaceConfig, error) {
	if !core.ValidID(workspaceID) {
		return GatewayWorkspaceConfig{}, core.ErrInvalid
	}
	return readWorkspaceConfig(ctx, p.db, workspaceID, nil)
}

// SaveGatewayWorkspaceConfig creates, edits or rotates a Workspace configuration.
// Passing only a ProjectKey rotates it while preserving the current routing.
func (p *Service) SaveGatewayWorkspaceConfig(ctx context.Context, workspaceID string, update GatewayWorkspaceConfigUpdate) (GatewayWorkspaceConfig, error) {
	tx, err := p.db.BeginTx(ctx, nil)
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

func (p *Service) saveGatewayWorkspaceConfig(ctx context.Context, tx *sql.Tx, workspaceID string, update GatewayWorkspaceConfigUpdate) (GatewayWorkspaceConfig, error) {
	if !core.ValidID(workspaceID) || (update.Routing != nil && !update.Routing.valid()) || (update.ProjectKey != nil && !validGatewayProjectKey(*update.ProjectKey)) {
		return GatewayWorkspaceConfig{}, core.ErrInvalid
	}
	// Admission holds FOR SHARE on the same Workspace through reservation.
	// Lock the parent even on first configuration and read after taking the lock.
	workspaceID, err := lockConfigWorkspace(ctx, tx, workspaceID)
	if err != nil {
		return GatewayWorkspaceConfig{}, core.DBError(err)
	}
	var key SealedProjectKey
	current, err := readWorkspaceConfig(ctx, tx, workspaceID, &key)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return GatewayWorkspaceConfig{}, err
	}
	next := current
	next.WorkspaceID = workspaceID
	if update.Routing != nil {
		next.GatewayWorkspaceRouting = *update.Routing
	}
	if current.KeyVersion == 0 && (update.ProjectKey == nil ||
		(next.AuthorTarget == nil && next.ExternalTarget == nil && next.BrowserTarget == nil)) {
		return GatewayWorkspaceConfig{}, core.ErrInvalid
	}
	if update.KeyExpiresAt != nil {
		next.KeyExpiresAt = update.KeyExpiresAt
	}
	scopeChanged := current.CorgiWorkspaceID != next.CorgiWorkspaceID || current.CorgiProjectID != next.CorgiProjectID
	if scopeChanged {
		pending, err := hasPendingCorgiWork(ctx, tx, workspaceID)
		if err != nil {
			return GatewayWorkspaceConfig{}, err
		}
		if pending {
			return GatewayWorkspaceConfig{}, core.ErrConflict
		}
	}
	if update.ProjectKey != nil || scopeChanged {
		if current.KeyVersion == math.MaxInt32 {
			return GatewayWorkspaceConfig{}, core.ErrConflict
		}
		var projectKey string
		if update.ProjectKey != nil {
			projectKey = *update.ProjectKey
		} else {
			projectKey, err = key.Open(p.vault(), current)
			if err != nil {
				return GatewayWorkspaceConfig{}, err
			}
		}
		next.KeyVersion++
		if err := key.seal(p.vault(), next, projectKey); err != nil {
			return GatewayWorkspaceConfig{}, err
		}
	}
	authorType, authorID := next.AuthorTarget.columns()
	externalType, externalID := next.ExternalTarget.columns()
	browserType, browserID := next.BrowserTarget.columns()
	return scanGatewayWorkspaceConfig(upsertWorkspaceConfig(ctx, tx, workspaceID, next.CorgiWorkspaceID, next.CorgiProjectID, next.KeyVersion, key.nonce, key.ciphertext, next.KeyExpiresAt, authorType, authorID, externalType, externalID, browserType, browserID), nil)
}

// RecordGatewayWorkspaceHealth records a result for the key version used by a
// Corgi call. An empty error code clears the error. Results for old keys expire.
func (p *Service) RecordGatewayWorkspaceHealth(ctx context.Context, workspaceID string, keyVersion int, errorCode string) error {
	if !core.ValidID(workspaceID) || keyVersion < 1 || keyVersion > math.MaxInt32 || (errorCode != "" && !agentgateway.ValidID(errorCode)) {
		return core.ErrInvalid
	}
	err := writeWorkspaceHealth(ctx, p.db, workspaceID, keyVersion, errorCode)
	return err
}

// GatewayWorkspaceClientCache keeps one consumer client per Workspace for a
// Store and Corgi endpoint. Each lookup observes the persisted key version.
type GatewayWorkspaceClientCache struct {
	store   *Service
	baseURL string
	mu      sync.Mutex
	clients map[string]gatewayWorkspaceCachedClient
}

type gatewayWorkspaceCachedClient struct {
	client                           *agentgateway.Client
	vault                            *workspace.SecretVault
	corgiWorkspaceID, corgiProjectID string
	keyVersion                       int
	key                              SealedProjectKey
}

func NewGatewayWorkspaceClientCache(store *Service, baseURL string) *GatewayWorkspaceClientCache {
	return &GatewayWorkspaceClientCache{store: store, baseURL: baseURL, clients: make(map[string]gatewayWorkspaceCachedClient)}
}

// Client returns a credential-bound client and the configuration from the same
// database snapshot. Use config.KeyVersion when recording a health result.
func (c *GatewayWorkspaceClientCache) Client(ctx context.Context, workspaceID string) (*agentgateway.Client, GatewayWorkspaceConfig, error) {
	return c.client(ctx, c.store.db, workspaceID)
}

func (c *GatewayWorkspaceClientCache) client(ctx context.Context, q core.QueryDB, workspaceID string) (*agentgateway.Client, GatewayWorkspaceConfig, error) {
	if !core.ValidID(workspaceID) {
		return nil, GatewayWorkspaceConfig{}, core.ErrInvalid
	}
	var key SealedProjectKey
	config, err := readWorkspaceConfig(ctx, q, workspaceID, &key)
	if err != nil {
		return nil, GatewayWorkspaceConfig{}, err
	}
	vault := c.store.vault()
	c.mu.Lock()
	defer c.mu.Unlock()
	cached := c.clients[config.WorkspaceID]
	// Check the authenticated fields and sealed bytes even on a version hit.
	if cached.keyVersion == config.KeyVersion && cached.vault == vault &&
		cached.corgiWorkspaceID == config.CorgiWorkspaceID && cached.corgiProjectID == config.CorgiProjectID &&
		bytes.Equal(cached.key.nonce, key.nonce) && bytes.Equal(cached.key.ciphertext, key.ciphertext) {
		return cached.client, config, nil
	}
	projectKey, err := key.Open(vault, config)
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
