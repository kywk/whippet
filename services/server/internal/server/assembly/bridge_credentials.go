package assembly

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/bridge"
	"github.com/whippet/whippet/services/server/internal/httpapi"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// bridgeVault adapts the workspace login records to the Bridge delivery port.
// It resolves the same verified binding managed runs use and opens the secret
// only on the Bridge's explicit Open call.
type bridgeVault struct{ ws func() *workspace.Service }

func (b bridgeVault) Resolve(ctx context.Context, tx *sql.Tx, workspaceID, accountID, origin string) (bridge.LoginDescriptor, error) {
	svc := b.ws()
	if svc == nil {
		return bridge.LoginDescriptor{}, bridge.ErrCredentialUnavailable
	}
	binding, err := svc.ResolveAgentLogin(ctx, tx, workspaceID, accountID, origin)
	if errors.Is(err, workspace.ErrCredentialUnavailable) {
		return bridge.LoginDescriptor{}, bridge.ErrCredentialUnavailable
	}
	if err != nil {
		return bridge.LoginDescriptor{}, err
	}
	loginOrigin, err := workspace.URLOrigin(binding.EntryURL)
	if err != nil {
		return bridge.LoginDescriptor{}, bridge.ErrCredentialUnavailable
	}
	return bridge.LoginDescriptor{
		Facts:    agentaccess.LoginFacts{ConfigVersion: binding.LoginConfigVersion, SecretRef: binding.SecretRef, SecretVersion: binding.SecretVersion, LoginOrigin: loginOrigin},
		EntryURL: binding.EntryURL, Form: binding.Form, Success: binding.Success,
		Binding: binding,
	}, nil
}

func (b bridgeVault) Open(ctx context.Context, tx *sql.Tx, workspaceID string, d bridge.LoginDescriptor) (bridge.LoginSecret, error) {
	svc := b.ws()
	binding, ok := d.Binding.(workspace.LoginBinding)
	if svc == nil || !ok {
		return bridge.LoginSecret{}, bridge.ErrCredentialUnavailable
	}
	values, err := svc.OpenAgentLogin(ctx, tx, workspaceID, binding)
	if errors.Is(err, workspace.ErrCredentialUnavailable) || errors.Is(err, workspace.ErrSecretsUnavailable) {
		return bridge.LoginSecret{}, bridge.ErrCredentialUnavailable
	}
	if err != nil {
		return bridge.LoginSecret{}, err
	}
	return bridge.LoginSecret{Username: values.Username, Password: values.Password}, nil
}

// credentialsView backs the W page that lists delegable accounts and the
// delivery audit. It carries no secret.
type credentialsView struct {
	svc *agentaccess.Service
	ws  func() *workspace.Service
}

func (c credentialsView) CredentialsView(ctx context.Context, workspaceID, instanceID string) (httpapi.CredentialsView, error) {
	out := httpapi.CredentialsView{Sites: []workspace.AgentLoginSite{}, Audit: []agentaccess.CredentialAudit{}}
	if err := c.svc.InstanceInWorkspace(ctx, workspaceID, instanceID); err != nil {
		return out, err
	}
	if ws := c.ws(); ws != nil {
		sites, err := ws.AgentLoginSites(ctx, workspaceID)
		if err != nil {
			return out, err
		}
		out.Sites = sites
	}
	audit, err := c.svc.ListCredentialAudit(ctx, workspaceID, instanceID, 50)
	if err != nil {
		return out, err
	}
	out.Audit = audit
	return out, nil
}
