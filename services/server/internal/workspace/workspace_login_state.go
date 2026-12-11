package workspace

import (
	"context"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

const WorkspaceLoginVerificationKind = "workspace_login_verification"

type LoginBinding struct {
	AccountID          string        `json:"accountId"`
	TargetOrigin       string        `json:"targetOrigin"`
	LoginConfigVersion string        `json:"loginConfigVersion"`
	EntryURL           string        `json:"entryUrl"`
	Form               FormSelectors `json:"form"`
	Success            SuccessCheck  `json:"success"`
	SecretRef          string        `json:"secretRef"`
	SecretVersion      int           `json:"secretVersion"`
}

type LoginVerification struct {
	ProposalID      string       `json:"proposalId"`
	BaseRevision    int          `json:"baseRevision"`
	ContextRevision int64        `json:"contextRevision"`
	ScopeHash       string       `json:"scopeHash"`
	Binding         LoginBinding `json:"binding"`
}

// The Workspace row serializes proposal and formal login state. Bindings are
// keyed by account and normalized target so a change at one site is local.
type workspaceLoginState struct {
	Sites       map[string]map[string]loginSiteState `json:"sites,omitempty"`
	Credentials map[string]proposalCredential        `json:"credentials,omitempty"`
}

type loginSiteState struct {
	Version string      `json:"version"`
	RunID   *string     `json:"runId,omitempty"`
	Proof   *loginProof `json:"proof,omitempty"`
}

type loginProof struct {
	SecretRef     string    `json:"secretRef"`
	SecretVersion int       `json:"secretVersion"`
	VerifiedAt    time.Time `json:"verifiedAt"`
}

type proposalCredential struct {
	BaseVersion    *int    `json:"baseVersion"`
	BaseConfigured bool    `json:"baseConfigured"`
	SecretRef      *string `json:"secretRef"`
	SecretVersion  *int    `json:"secretVersion"`
	Configured     bool    `json:"configured"`
}

func (d proposalCredential) matchesBase(official RoleRef) bool {
	return SecretVersion(d.BaseVersion) == SecretVersion(official.SecretVersion) && d.BaseConfigured == official.Configured
}

func (d proposalCredential) candidateRef(account string, official RoleRef) RoleRef {
	return RoleRef{RoleID: account, SecretRef: d.SecretRef, SecretVersion: d.SecretVersion, Configured: d.Configured && d.matchesBase(official)}
}

func SecretVersion(version *int) int {
	if version == nil {
		return 0
	}
	return *version
}

func accountSite(config *WorkspaceConfig, accountID, target string) (*SiteLogin, TestScope) {
	if config == nil {
		return nil, ""
	}
	var scope TestScope
	for _, site := range config.Targets {
		if site.Origin == target {
			scope = site.TestScope
			break
		}
	}
	for _, account := range config.TestAccounts {
		if core.StringValue(account.AccountID) == accountID {
			for i := range account.Sites {
				if account.Sites[i].TargetOrigin == target {
					return &account.Sites[i], scope
				}
			}
		}
	}
	return nil, scope
}

func testsAuthenticated(scope TestScope) bool {
	return scope == TestScopeAuthenticated || scope == TestScopeBoth
}

func completeLoginForm(site SiteLogin) bool {
	return core.StringValue(site.LoginMethod) == "form" && site.EntryURL != nil && site.Form != nil && site.Success != nil
}

func currentLoginBinding(accountID string, site SiteLogin, current loginSiteState, ref RoleRef) (LoginBinding, bool) {
	if !core.ValidID(current.Version) || !completeLoginForm(site) || !ref.Configured || ref.SecretRef == nil || SecretVersion(ref.SecretVersion) < 1 {
		return LoginBinding{}, false
	}
	return LoginBinding{
		AccountID: accountID, TargetOrigin: site.TargetOrigin, LoginConfigVersion: current.Version,
		EntryURL: *site.EntryURL, Form: *site.Form, Success: *site.Success,
		SecretRef: *ref.SecretRef, SecretVersion: *ref.SecretVersion,
	}, true
}

func (state loginSiteState) verified(ref RoleRef) bool {
	return state.RunID != nil && state.Proof != nil && ref.Configured && state.Proof.SecretRef == core.StringValue(ref.SecretRef) &&
		state.Proof.SecretVersion == SecretVersion(ref.SecretVersion)
}

func projectWorkspaceLogin(ctx context.Context, q core.QueryDB, workspace string, config *WorkspaceConfig, state workspaceLoginState, scopeConfirmed bool, lookup workspaceCredentialLookup) ([]SiteReadiness, []AccountCredentialStatus, []LoginBinding, error) {
	readiness := SiteReadinessForConfig(config, scopeConfirmed)
	credentials := []AccountCredentialStatus{}
	bindings := []LoginBinding{}
	if config == nil || len(config.TestAccounts) == 0 {
		return readiness, credentials, bindings, nil
	}
	if lookup == nil {
		lookup = func(workspace, account string, draft *proposalCredential) (RoleRef, error) {
			return effectiveProposalCredential(ctx, q, workspace, account, draft)
		}
	}
	refs := make(map[string]RoleRef)
	for _, account := range config.TestAccounts {
		id := core.StringValue(account.AccountID)
		var draft *proposalCredential
		if saved, ok := state.Credentials[id]; ok {
			draft = &saved
		}
		ref, err := lookup(workspace, id, draft)
		if err != nil {
			return nil, nil, nil, err
		}
		refs[id] = ref
		credentials = append(credentials, AccountCredentialStatus{id, ref.Configured, ref.SecretVersion})
	}
	progress, err := workspaceLoginProgress(ctx, q, workspace, state)
	if err != nil {
		return nil, nil, nil, err
	}
	for i := range readiness {
		site := &readiness[i]
		for j := range site.Accounts {
			account := &site.Accounts[j]
			current := state.Sites[account.AccountID][site.TargetOrigin]
			ref := refs[account.AccountID]
			if scopeConfirmed && ref.Configured && core.StringValue(account.Reason) == "credentials_required" {
				account.Reason = nil
			}
			if !scopeConfirmed || !testsAuthenticated(site.TestScope) || current.RunID == nil {
				continue
			}
			if login, _ := accountSite(config, account.AccountID, site.TargetOrigin); login != nil && current.verified(ref) {
				if binding, ok := currentLoginBinding(account.AccountID, *login, current, ref); ok {
					account.State, account.Reason, account.RunID = "verified", nil, current.RunID
					at := current.Proof.VerifiedAt.UTC()
					account.VerifiedAt = &at
					site.Ready, site.Reason = true, nil
					bindings = append(bindings, binding)
					continue
				}
			}
			if run, ok := progress[*current.RunID]; ok {
				account.RunID, account.State, account.Reason = current.RunID, "running", nil
				if core.Terminal(run.status) {
					account.State = "failed"
					switch run.status {
					case "cancelled", "timed_out", "interrupted":
						account.Reason = core.StringPointer(run.status)
					default:
						reason := core.StringValue(run.reason)
						if !validLoginFailure(reason) {
							reason = "invalid_evidence"
						}
						account.Reason = core.StringPointer(reason)
					}
				}
			}
		}
	}
	return readiness, credentials, bindings, nil
}
