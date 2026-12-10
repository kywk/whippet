package workspace

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
)

func pendingWorkspaceProposal(ctx context.Context, q core.QueryDB, w Workspace, currentID *string, proposal WorkspaceProposal, base int) error {
	if err := w.Management.State.WorkError(); err != nil {
		return err
	}
	if currentID == nil || *currentID != proposal.ID || proposal.Status != "pending" || proposal.BaseRevision != w.Revision || base != w.Revision {
		return core.ErrConflict
	}
	revision, err := readInterviewRevision(ctx, q, w.ID, proposal.ConversationID)
	if err != nil {
		return core.DBError(err)
	}
	if revision != proposal.ContextRevision {
		return core.ErrConflict
	}
	return nil
}

func findTestAccount(config *WorkspaceConfig, id string) *TestAccount {
	if config != nil {
		for i := range config.TestAccounts {
			if core.StringValue(config.TestAccounts[i].AccountID) == id {
				return &config.TestAccounts[i]
			}
		}
	}
	return nil
}

func (s *Service) sealAccountSecret(ctx context.Context, tx *sql.Tx, workspace, account string, values CredentialValues) (string, int, error) {
	ref, version, err := nextAccountSecret(ctx, tx, workspace, account)
	if err != nil {
		return "", 0, err
	}
	nonce, sealed, err := s.config.Secrets.Seal(workspace, account, ref, version, values)
	if err != nil {
		return "", 0, err
	}
	err = insertWorkspaceSecret(ctx, tx, workspace, account, ref, version, nonce, sealed)
	return ref, version, err
}

func (s *Service) retireProposalLogin(ctx context.Context, tx *sql.Tx, previous WorkspaceProposal, carried workspaceLoginState) error {
	if err := s.work.CancelProposalLoginRuns(ctx, tx, previous.WorkspaceID, previous.ID, ""); err != nil {
		return err
	}
	for id, credential := range previous.loginState.Credentials {
		if next, ok := carried.Credentials[id]; ok && core.StringValue(next.SecretRef) == core.StringValue(credential.SecretRef) &&
			SecretVersion(next.SecretVersion) == SecretVersion(credential.SecretVersion) {
			continue
		}
		if err := revokeDraftSecret(ctx, tx, previous.WorkspaceID, id, credential); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) InvalidateLoginProposal(ctx context.Context, tx *sql.Tx, workspace string, current *string) error {
	if current == nil {
		return nil
	}
	proposal, err := readProposal(ctx, tx, workspace, *current, true)
	if err != nil {
		return err
	}
	if proposal.Status != "pending" && !(proposal.Status == "stale" && core.StringValue(proposal.InvalidationReason) == "context_changed") {
		return nil
	}
	if err := s.retireProposalLogin(ctx, tx, proposal, workspaceLoginState{}); err != nil {
		return err
	}
	err = invalidateProposalRecord(ctx, tx, proposal.ID)
	return err
}

func (s *Service) ChangeProposalCredentials(ctx context.Context, workspace, proposalID, account string, base, expected int, values *CredentialValues) (AccountCredentialStatus, error) {
	result := AccountCredentialStatus{AccountID: account}
	if s.config.Secrets == nil {
		return result, ErrSecretsUnavailable
	}
	if expected < 0 || values != nil && (!core.ValidOutputText(values.Username, 4096) || !core.ValidOutputText(values.Password, 4096)) {
		return result, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	w, current, err := s.LockSettings(ctx, tx, workspace)
	if err != nil {
		return result, err
	}
	workspace = w.ID
	proposal, err := readProposal(ctx, tx, workspace, proposalID, true)
	if err != nil {
		return result, err
	}
	if err := pendingWorkspaceProposal(ctx, tx, w, current, proposal, base); err != nil {
		return result, err
	}
	if findTestAccount(&proposal.Content, account) == nil {
		return result, core.ErrNotFound
	}
	if err := ensureWorkspaceAccount(ctx, tx, workspace, account); err != nil {
		return result, err
	}
	official, err := accountCredential(ctx, tx, workspace, account)
	if err != nil {
		return result, err
	}
	draft, exists := proposal.loginState.Credentials[account]
	if !exists {
		draft = proposalCredential{official.SecretVersion, official.Configured, official.SecretRef, official.SecretVersion, official.Configured}
	}
	if !draft.matchesBase(official) || expected != SecretVersion(draft.SecretVersion) {
		return result, core.ErrConflict
	}
	if err := revokeDraftSecret(ctx, tx, workspace, account, draft); err != nil {
		return result, err
	}
	draft.Configured = values != nil
	if values != nil {
		ref, version, err := s.sealAccountSecret(ctx, tx, workspace, account, *values)
		if err != nil {
			return result, err
		}
		draft.SecretRef, draft.SecretVersion = &ref, &version
	}
	if proposal.loginState.Credentials == nil {
		proposal.loginState.Credentials = make(map[string]proposalCredential)
	}
	proposal.loginState.Credentials[account] = draft
	for target, site := range proposal.loginState.Sites[account] {
		site.Proof, site.RunID = nil, nil
		proposal.loginState.Sites[account][target] = site
	}
	if err := saveProposalLoginState(ctx, tx, proposal); err != nil {
		return result, err
	}
	if err := s.work.CancelProposalLoginRuns(ctx, tx, workspace, proposalID, account); err != nil {
		return result, err
	}
	return AccountCredentialStatus{account, draft.Configured, draft.SecretVersion}, tx.Commit()
}

func deriveProposalLoginState(ctx context.Context, tx *sql.Tx, w Workspace, config *WorkspaceConfig, prior *WorkspaceProposal) (workspaceLoginState, error) {
	sourceConfig, sourceState := w.Settings, w.loginState
	if prior != nil {
		sourceConfig, sourceState = &prior.Content, prior.loginState
	}
	state := workspaceLoginState{
		Sites: make(map[string]map[string]loginSiteState), Credentials: make(map[string]proposalCredential),
	}
	for _, account := range config.TestAccounts {
		id := core.StringValue(account.AccountID)
		if err := ensureWorkspaceAccount(ctx, tx, w.ID, id); err != nil {
			return state, err
		}
		state.Sites[id] = make(map[string]loginSiteState, len(account.Sites))
		mayCarryCredentials := false
		for _, site := range account.Sites {
			old, oldScope := accountSite(sourceConfig, id, site.TargetOrigin)
			_, scope := accountSite(config, id, site.TargetOrigin)
			current := sourceState.Sites[id][site.TargetOrigin]
			if old == nil || current.Version == "" || testsAuthenticated(scope) != testsAuthenticated(oldScope) || core.JSONText(*old) != core.JSONText(site) {
				current = loginSiteState{Version: core.NewID()}
			} else if current.Proof == nil {
				current.RunID = nil
			}
			if old != nil && testsAuthenticated(oldScope) && testsAuthenticated(scope) {
				oldOrigin, _ := URLOrigin(core.StringValue(old.EntryURL))
				newOrigin, _ := URLOrigin(core.StringValue(site.EntryURL))
				mayCarryCredentials = mayCarryCredentials || oldOrigin == newOrigin && oldOrigin != ""
			}
			state.Sites[id][site.TargetOrigin] = current
		}
		if draft, ok := sourceState.Credentials[id]; prior != nil && prior.ScopeConfirmed && ok && mayCarryCredentials {
			official, err := accountCredential(ctx, tx, w.ID, id)
			if err != nil {
				return state, err
			}
			if draft.matchesBase(official) {
				state.Credentials[id] = draft
			}
		}
	}
	return state, nil
}

func promoteWorkspaceLoginState(ctx context.Context, tx *sql.Tx, proposal WorkspaceProposal) (workspaceLoginState, error) {
	formal := workspaceLoginState{Sites: proposal.loginState.Sites}
	for id, draft := range proposal.loginState.Credentials {
		official, err := accountCredential(ctx, tx, proposal.WorkspaceID, id)
		if err != nil {
			return formal, err
		}
		if !draft.matchesBase(official) {
			return formal, core.ErrConflict
		}
		ref, err := effectiveProposalCredential(ctx, tx, proposal.WorkspaceID, id, &draft)
		if err != nil {
			return formal, err
		}
		proven := false
		for _, site := range formal.Sites[id] {
			proven = proven || site.verified(ref)
		}
		if proven {
			if err := promoteWorkspaceRole(ctx, tx, proposal.WorkspaceID, id, ref); err != nil {
				return formal, err
			}
		} else if err := disableAccountRole(ctx, tx, proposal.WorkspaceID, id); err != nil {
			return formal, err
		}
		if err := revokeDraftSecret(ctx, tx, proposal.WorkspaceID, id, draft); err != nil {
			return formal, err
		}
		if err := revokeDraftSecret(ctx, tx, proposal.WorkspaceID, id, proposalCredential{SecretRef: official.SecretRef, SecretVersion: official.SecretVersion}); err != nil {
			return formal, err
		}
	}
	for id, sites := range formal.Sites {
		ref, err := accountCredential(ctx, tx, proposal.WorkspaceID, id)
		if err != nil {
			return formal, err
		}
		for target, site := range sites {
			_, scope := accountSite(&proposal.Content, id, target)
			if !site.verified(ref) || !testsAuthenticated(scope) {
				site.Proof, site.RunID = nil, nil
				sites[target] = site
			}
		}
	}
	return formal, nil
}
