package workspace

import (
	"context"
	"database/sql"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
)

// AgentLoginSite is one account-on-site pair that may be delegated to an
// external Agent: the site tests authenticated flows and the account has a
// verified success record against its current credential version. It never
// carries a secret, so a guest-only site never appears here.
type AgentLoginSite struct {
	AccountID    string `json:"accountId"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	Purpose      string `json:"purpose"`
	TargetOrigin string `json:"targetOrigin"`
	LoginOrigin  string `json:"loginOrigin"`
	Verified     bool   `json:"verified"`
}

// ResolveAgentLogin returns the current verified login binding of account on
// target for a delegated delivery. It applies the same conditions as managed
// runs (confirmed workspace, authenticated scope, a success record bound to the
// credential version now in force); an unconfirmed, guest-only, changed or
// unverified combination is unavailable.
func (s *Service) ResolveAgentLogin(ctx context.Context, q core.QueryDB, workspaceID, accountID, targetOrigin string) (LoginBinding, error) {
	w, _, err := ReadCore(ctx, q, workspaceID, false)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, core.ErrNotFound) {
		return LoginBinding{}, ErrCredentialUnavailable
	}
	if err != nil {
		return LoginBinding{}, err
	}
	if !ConfirmedCanonical(w) || w.Management.State == Archived {
		return LoginBinding{}, ErrCredentialUnavailable
	}
	site, scope := accountSite(w.Settings, accountID, targetOrigin)
	if site == nil || !testsAuthenticated(scope) {
		return LoginBinding{}, ErrCredentialUnavailable
	}
	ref, err := accountCredential(ctx, q, w.ID, accountID)
	if err != nil {
		return LoginBinding{}, err
	}
	state := w.loginState.Sites[accountID][targetOrigin]
	if !state.verified(ref) {
		return LoginBinding{}, ErrCredentialUnavailable
	}
	binding, ok := currentLoginBinding(accountID, *site, state, ref)
	if !ok {
		return LoginBinding{}, ErrCredentialUnavailable
	}
	return binding, nil
}

// OpenAgentLogin opens the secret fields of exactly the binding resolved
// above. A rotated credential no longer matches the ref and version, so it
// reads as unavailable.
func (s *Service) OpenAgentLogin(ctx context.Context, q core.QueryDB, workspaceID string, binding LoginBinding) (CredentialValues, error) {
	if s.config.Secrets == nil {
		return CredentialValues{}, ErrSecretsUnavailable
	}
	return s.OpenAccountSecret(ctx, q, workspaceID, binding)
}

// AgentLoginSites lists delegable account/site pairs for the account-mode
// settings page. Sites that only test guest flows are left out.
func (s *Service) AgentLoginSites(ctx context.Context, workspaceID string) ([]AgentLoginSite, error) {
	w, _, err := ReadCore(ctx, s.store.db, workspaceID, false)
	if err != nil {
		return nil, err
	}
	out := []AgentLoginSite{}
	if !ConfirmedCanonical(w) || w.Management.State == Archived {
		return out, nil
	}
	for _, account := range w.Settings.TestAccounts {
		id := core.StringValue(account.AccountID)
		for _, site := range account.Sites {
			_, scope := accountSite(w.Settings, id, site.TargetOrigin)
			if !testsAuthenticated(scope) {
				continue
			}
			item := AgentLoginSite{AccountID: id, Name: account.Name, Role: account.Role, Purpose: account.Purpose, TargetOrigin: site.TargetOrigin}
			if site.EntryURL != nil {
				if origin, err := URLOrigin(*site.EntryURL); err == nil {
					item.LoginOrigin = origin
				}
			}
			if ref, err := accountCredential(ctx, s.store.db, w.ID, id); err == nil {
				item.Verified = w.loginState.Sites[id][site.TargetOrigin].verified(ref)
			}
			out = append(out, item)
		}
	}
	return out, nil
}
