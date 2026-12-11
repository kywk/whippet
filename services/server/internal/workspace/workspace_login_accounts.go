package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
)

const browserLoginAccountTool = core.BrowserLoginAccountTool

type AccountDescriptor struct {
	AccountID string                  `json:"accountId"`
	Name      string                  `json:"name"`
	Role      string                  `json:"role"`
	Purpose   string                  `json:"purpose"`
	Sites     []AccountSiteDescriptor `json:"sites"`
}

type AccountSiteDescriptor struct {
	TargetOrigin string `json:"targetOrigin"`
	State        string `json:"state"`
}

func SetAccountSnapshot(snapshot *WorkspaceContext, config *WorkspaceConfig, bindings []LoginBinding) {
	snapshot.SchemaVersion, snapshot.TestAccounts, snapshot.AccountBindings = "1", nil, nil
	if config == nil || len(bindings) == 0 {
		return
	}
	byAccount := make(map[string][]AccountSiteDescriptor)
	for _, binding := range bindings {
		byAccount[binding.AccountID] = append(byAccount[binding.AccountID], AccountSiteDescriptor{binding.TargetOrigin, "verified"})
	}
	for _, account := range config.TestAccounts {
		id := core.StringValue(account.AccountID)
		if sites := byAccount[id]; len(sites) != 0 {
			snapshot.TestAccounts = append(snapshot.TestAccounts, AccountDescriptor{id, account.Name, account.Role, account.Purpose, sites})
		}
	}
	if len(snapshot.TestAccounts) > 0 {
		snapshot.SchemaVersion = "2"
		snapshot.AccountBindings = bindings
	}
}

func SnapshotAccountBinding(snapshot *WorkspaceContext, workspace, account, target string) *LoginBinding {
	if snapshot == nil || snapshot.SchemaVersion != "2" || snapshot.WorkspaceID != workspace {
		return nil
	}
	for i := range snapshot.AccountBindings {
		binding := &snapshot.AccountBindings[i]
		if binding.AccountID == account && binding.TargetOrigin == target {
			return binding
		}
	}
	return nil
}

func PublicAccountContext(snapshot *WorkspaceContext) *WorkspaceContext {
	if snapshot != nil && snapshot.SchemaVersion == "2" {
		return ScrubExternalContext(snapshot)
	}
	return snapshot
}

func FormalAccountBindingAllowed(ctx context.Context, q core.QueryDB, w Workspace, binding LoginBinding) error {
	if !ConfirmedCanonical(w) || w.Management.State == Archived {
		return ErrCredentialUnavailable
	}
	site, scope := accountSite(w.Settings, binding.AccountID, binding.TargetOrigin)
	state := w.loginState.Sites[binding.AccountID][binding.TargetOrigin]
	if site == nil || !testsAuthenticated(scope) || state.Version != binding.LoginConfigVersion {
		return ErrCredentialUnavailable
	}
	ref, err := accountCredential(ctx, q, w.ID, binding.AccountID)
	if err != nil {
		return err
	}
	if !state.verified(ref) {
		return ErrCredentialUnavailable
	}
	current, ok := currentLoginBinding(binding.AccountID, *site, state, ref)
	if !ok || core.JSONText(current) != core.JSONText(binding) {
		return ErrCredentialUnavailable
	}
	return nil
}

func (s *Service) retireRemovedAccountAccess(ctx context.Context, tx *sql.Tx, w Workspace, config *WorkspaceConfig, formal workspaceLoginState) error {
	if w.Settings == nil {
		return nil
	}
	for _, account := range w.Settings.TestAccounts {
		id := core.StringValue(account.AccountID)
		if findTestAccount(config, id) == nil && ConfigRole(config, id) == nil {
			if err := disableAccountRole(ctx, tx, w.ID, id); err != nil {
				return err
			}
			if err := revokeAccountSecrets(ctx, tx, w.ID, id); err != nil {
				return err
			}
			if err := s.work.CancelRoleRuns(ctx, tx, w.ID, id); err != nil {
				return err
			}
		}
	}
	for account, sites := range w.loginState.Sites {
		for target, site := range sites {
			next := formal.Sites[account][target]
			if site.Proof != nil && (next.Proof == nil || next.Version != site.Version ||
				next.Proof.SecretRef != site.Proof.SecretRef || next.Proof.SecretVersion != site.Proof.SecretVersion) {
				if err := s.work.CancelAccountConsumers(ctx, tx, w.ID, account, target, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Recheck the bindings a run actually used before issuing drafts or publishing.

type TestAccountPatch struct {
	Revision int    `json:"revision"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Purpose  string `json:"purpose"`
}

func (s *Service) PatchTestAccount(ctx context.Context, workspace, id string, request TestAccountPatch) (Workspace, error) {
	request.Name, request.Role = strings.TrimSpace(request.Name), strings.TrimSpace(request.Role)
	if request.Revision < 1 || !configName(request.Name) || !configName(request.Role) || !ConfigText(request.Purpose, 8192) {
		return Workspace{}, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	w, current, err := s.LockSettings(ctx, tx, workspace)
	if err != nil {
		return w, err
	}
	if err := w.Management.State.WorkError(); err != nil {
		return w, err
	}
	account := findTestAccount(w.Settings, id)
	if account == nil {
		return w, core.ErrNotFound
	}
	if request.Revision != w.Revision {
		return w, core.ErrConflict
	}
	if account.Name != request.Name || account.Role != request.Role || account.Purpose != request.Purpose {
		account.Name, account.Role, account.Purpose = request.Name, request.Role, request.Purpose
		w.Revision++
		if err := updateAccountConfig(ctx, tx, workspace, w.Settings, w.WorkspaceSettings); err != nil {
			return w, err
		}
		if err := s.InvalidateLoginProposal(ctx, tx, workspace, current); err != nil {
			return w, err
		}
		if err := s.drafts.RefreshWorkspaceDrafts(ctx, tx, workspace, s.config.Secrets != nil); err != nil {
			return w, err
		}
	}
	w, err = FillWorkspace(ctx, tx, w, current, s.config.Secrets != nil, s.config.CredentialTLS)
	if err != nil {
		return w, err
	}
	return w, tx.Commit()
}

func DecodeAccountToolArguments(raw []byte) (account string, target string, err error) {
	var input struct {
		AccountID    string `json:"accountId"`
		TargetOrigin string `json:"targetOrigin"`
	}
	if !core.RequiredJSONFields(raw, "accountId", "targetOrigin") || json.Unmarshal(raw, &input) != nil || !core.ValidID(input.AccountID) {
		return "", "", core.ErrInvalid
	}
	target, err = NormalizeOrigin(input.TargetOrigin)
	return strings.ToLower(input.AccountID), target, err
}

func ScrubExternalContext(c *WorkspaceContext) *WorkspaceContext {
	if c == nil {
		return nil
	}
	clone := *c
	clone.AccountBindings = nil
	clone.RoleRefs = append([]RoleRef{}, c.RoleRefs...)
	for i := range clone.RoleRefs {
		clone.RoleRefs[i].SecretRef = nil
		clone.RoleRefs[i].SecretVersion = nil
	}
	return &clone
}
