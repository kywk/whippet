package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
)

type LoginRun struct {
	ID, WorkspaceID, ProposalID, RequestID string
	TimeoutMS                              int
	Settings                               WorkspaceSettings
	Scope                                  WorkspaceContext
	AuthorizationRevision                  int64
	Login                                  LoginVerification
	Actor                                  core.Actor
}

type LoginResult struct {
	LoginVerification                      json.RawMessage
	Retest                                 json.RawMessage
	ShapeInvalid                           bool
	TargetOrigin, Assertion, Status, Error string
}

type LoginPrecondition string

func (e LoginPrecondition) Error() string { return string(e) }

type WorkspaceLoginRequest struct {
	BaseRevision int    `json:"baseRevision"`
	RequestID    string `json:"requestId"`
	AccountID    string `json:"accountId"`
	TargetOrigin string `json:"targetOrigin"`
}

func (s *Service) ReadyForWorkspaceLogin() bool {
	return s.config.WorkspaceLoginEnabled && s.config.CredentialTLS && s.config.Secrets != nil
}

// QueueWorkspaceLogin reads the run view within the same transaction that queues it.
func (s *Service) QueueWorkspaceLogin(ctx context.Context, workspace, proposalID string, request WorkspaceLoginRequest, readRun func(*sql.Tx, string) error) error {
	target, err := NormalizeOrigin(request.TargetOrigin)
	if err != nil || !core.ValidID(request.RequestID) || !core.ValidID(request.AccountID) || request.BaseRevision < 1 {
		return core.ErrInvalid
	}
	accountID := strings.ToLower(request.AccountID)
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, current, err := s.LockSettings(ctx, tx, workspace)
	if err != nil {
		return err
	}
	workspace = w.ID
	existingID, existing, err := findLoginRequest(ctx, tx, workspace, proposalID, request.RequestID)
	if err == nil {
		var prior LoginVerification
		if json.Unmarshal(existing, &prior) != nil || prior.BaseRevision != request.BaseRevision || prior.Binding.AccountID != accountID || prior.Binding.TargetOrigin != target {
			return core.ErrConflict
		}
		return readRun(tx, existingID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	proposal, err := readProposal(ctx, tx, workspace, proposalID, true)
	if err != nil {
		return err
	}
	if err := pendingWorkspaceProposal(ctx, tx, w, current, proposal, request.BaseRevision); err != nil {
		return err
	}
	site, scope := accountSite(&proposal.Content, accountID, target)
	if site == nil {
		return core.ErrNotFound
	}
	if !testsAuthenticated(scope) {
		if scope == TestScopeUnknown {
			return LoginPrecondition("scope_choice_required")
		}
		return core.ErrConflict
	}
	if !proposal.ScopeConfirmed || w.ScopeStatus == "revoking" {
		return ErrScopeConfirmation
	}
	if !completeLoginForm(*site) {
		return LoginPrecondition(pendingSiteAccountReason(*site, true))
	}
	if s.config.Secrets == nil {
		return ErrSecretsUnavailable
	}
	if !s.ReadyForWorkspaceLogin() {
		return ErrSecurityUnavailable
	}
	var draft *proposalCredential
	if saved, ok := proposal.loginState.Credentials[accountID]; ok {
		draft = &saved
	}
	ref, err := effectiveProposalCredential(ctx, tx, workspace, accountID, draft)
	if err != nil {
		return err
	}
	state := proposal.loginState.Sites[accountID][target]
	if state.Version == "" {
		state = loginSiteState{Version: core.NewID()}
	}
	binding, ok := currentLoginBinding(accountID, *site, state, ref)
	if !ok {
		return LoginPrecondition("credentials_required")
	}
	if state.RunID != nil {
		active, err := activeLoginRun(ctx, tx, *state.RunID)
		if err != nil {
			return err
		}
		if active {
			return core.ErrConflict
		}
	}
	actor := core.ActorFromContext(ctx)
	if actor.User.ID == "" {
		return core.ErrForbidden
	}
	login := LoginVerification{proposal.ID, proposal.BaseRevision, proposal.ContextRevision, proposal.ScopeHash, binding}
	workspaceScope := WorkspaceContext{SchemaVersion: "1", WorkspaceID: workspace, SettingsRevision: w.Revision,
		Config: ScopeConfig(&proposal.Content), RoleRefs: []RoleRef{}}
	id := core.NewID()
	err = s.runs.EnqueueWorkspaceLogin(ctx, tx, LoginRun{
		ID: id, WorkspaceID: workspace, ProposalID: proposal.ID, RequestID: request.RequestID,
		TimeoutMS: proposal.Content.TimeoutMS, Settings: w.WorkspaceSettings, Scope: workspaceScope,
		AuthorizationRevision: w.AuthorizationRevision, Login: login, Actor: actor,
	})
	if err != nil {
		return err
	}
	if proposal.loginState.Sites == nil {
		proposal.loginState.Sites = make(map[string]map[string]loginSiteState)
	}
	if proposal.loginState.Sites[accountID] == nil {
		proposal.loginState.Sites[accountID] = make(map[string]loginSiteState)
	}
	state.RunID, state.Proof = &id, nil
	proposal.loginState.Sites[accountID][target] = state
	if err := saveProposalLoginState(ctx, tx, proposal); err != nil {
		return err
	}
	if err := readRun(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) loginRequesterAllowed(ctx context.Context, q core.QueryDB, workspace string, actor core.Actor) error {
	if actor.Bootstrap {
		return nil
	}
	role, err := s.roles.ReadSiteRole(ctx, q, actor.User.ID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return core.ErrForbidden
		}
		return err
	}
	if access.IsSiteAdmin(role) {
		return nil
	}
	member, err := s.roles.ReadMemberRole(ctx, q, workspace, actor.User.ID)
	if err != nil {
		return err
	}
	if !access.PermissionsForWorkspace(role, member).ManageSettings {
		return core.ErrForbidden
	}
	return nil
}

func (s *Service) activeWorkspaceLogin(ctx context.Context, q core.QueryDB, w Workspace, currentID *string, runID string, login *LoginVerification, actor core.Actor) (WorkspaceProposal, error) {
	if login == nil || currentID == nil || *currentID != login.ProposalID || w.ScopeStatus == "revoking" {
		return WorkspaceProposal{}, ErrScopeConfirmation
	}
	if err := s.loginRequesterAllowed(ctx, q, w.ID, actor); err != nil {
		return WorkspaceProposal{}, err
	}
	proposal, err := readProposal(ctx, q, w.ID, *currentID, false)
	if err != nil {
		return proposal, err
	}
	if err := pendingWorkspaceProposal(ctx, q, w, currentID, proposal, login.BaseRevision); err != nil {
		return proposal, err
	}
	if !proposal.ScopeConfirmed || proposal.ScopeHash != login.ScopeHash || proposal.ContextRevision != login.ContextRevision {
		return proposal, ErrScopeConfirmation
	}
	account, target := login.Binding.AccountID, login.Binding.TargetOrigin
	site, scope := accountSite(&proposal.Content, account, target)
	state := proposal.loginState.Sites[account][target]
	if site == nil || !testsAuthenticated(scope) || core.StringValue(state.RunID) != runID {
		return proposal, core.ErrConflict
	}
	var draft *proposalCredential
	if saved, ok := proposal.loginState.Credentials[account]; ok {
		draft = &saved
	}
	ref, err := effectiveProposalCredential(ctx, q, w.ID, account, draft)
	if err != nil {
		return proposal, err
	}
	binding, ok := currentLoginBinding(account, *site, state, ref)
	if !ok || core.JSONText(binding) != core.JSONText(login.Binding) {
		return proposal, ErrCredentialUnavailable
	}
	return proposal, nil
}

type resolvedAccountBinding struct {
	AttemptID          string `json:"attemptId"`
	AccountID          string `json:"accountId"`
	TargetOrigin       string `json:"targetOrigin"`
	LoginConfigVersion string `json:"loginConfigVersion"`
	SecretRef          string `json:"secretRef"`
	SecretVersion      int    `json:"secretVersion"`
}

func resolvedBinding(attempt string, binding LoginBinding) resolvedAccountBinding {
	return resolvedAccountBinding{attempt, binding.AccountID, binding.TargetOrigin, binding.LoginConfigVersion, binding.SecretRef, binding.SecretVersion}
}

func validLoginFailure(reason string) bool {
	switch reason {
	case "login_rejected", "mfa_required", "guest_accessible", "login_not_verified", "credential_unavailable", "invalid_evidence":
		return true
	}
	return false
}

func LoginResultDisposition(result LoginResult, target string, resolved bool) (status, reason string) {
	raw := result.LoginVerification
	if result.ShapeInvalid || result.Error != "" || len(result.Retest) != 0 || result.TargetOrigin != "" || result.Assertion != "" ||
		len(raw) > 4096 || len(raw) > 0 && core.StrictJSONNoDuplicates(raw) != nil {
		return "failed", "invalid_evidence"
	}
	switch result.Status {
	case "succeeded":
		if resolved && core.RequiredJSONFields(raw, "observedOrigin", "guest", "submitted", "authenticated") {
			var evidence struct {
				ObservedOrigin string `json:"observedOrigin"`
				Guest          string `json:"guest"`
				Submitted      bool   `json:"submitted"`
				Authenticated  string `json:"authenticated"`
			}
			if json.Unmarshal(raw, &evidence) == nil && evidence.ObservedOrigin == target && evidence.Submitted &&
				evidence.Authenticated == "selector_visible" && (evidence.Guest == "denied" || evidence.Guest == "login_redirect" || evidence.Guest == "selector_hidden") {
				return "succeeded", ""
			}
		}
	case "failed":
		var evidence struct {
			Reason string `json:"reason"`
		}
		if core.RequiredJSONFields(raw, "reason") && json.Unmarshal(raw, &evidence) == nil && validLoginFailure(evidence.Reason) {
			return "failed", evidence.Reason
		}
	case "cancelled", "timed_out":
		if len(raw) == 0 {
			return result.Status, result.Status
		}
	}
	return "failed", "invalid_evidence"
}

type persistedWorkspaceLogin struct {
	Login    *LoginVerification
	Actor    core.Actor
	Deadline *time.Time
	Receipt  []byte
	Resolved []resolvedAccountBinding
}

func workspaceLoginInactive(err error) bool {
	return errors.Is(err, ErrScopeConfirmation) || errors.Is(err, ErrCredentialUnavailable) || errors.Is(err, core.ErrConflict) ||
		errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrForbidden) || ErrorCode(err) != ""
}

func (s *Service) CompleteWorkspaceLogin(ctx context.Context, workspace, managerID, runID, attemptID string, incoming LoginResult) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	saved, err := readPersistedWorkspaceLogin(ctx, tx, runID)
	if err != nil {
		return err
	}
	if saved.Actor.User.ID != "" {
		if _, err := s.roles.LockActorSiteRole(ctx, tx, saved.Actor); err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
	}
	w, currentID, err := ReadCore(ctx, tx, workspace, true)
	if err != nil {
		return err
	}
	status, err := s.runs.LockWorkspaceRunAttempt(ctx, tx, managerID, runID, attemptID)
	if err != nil {
		return err
	}
	saved, err = readPersistedWorkspaceLogin(ctx, tx, runID)
	if err != nil {
		return err
	}
	var evidence any
	if len(incoming.LoginVerification) > 0 && json.Unmarshal(incoming.LoginVerification, &evidence) != nil {
		evidence = string(incoming.LoginVerification)
	}
	receipt := sha256.Sum256([]byte(core.JSONText([]any{incoming.Status, len(incoming.LoginVerification) > 0, evidence, incoming.ShapeInvalid, incoming.Error, incoming.Retest, incoming.TargetOrigin, incoming.Assertion})))
	if core.Terminal(status) {
		if bytes.Equal(saved.Receipt, receipt[:]) {
			return nil
		}
		return core.ErrConflict
	}
	resolved := false
	for _, binding := range saved.Resolved {
		resolved = resolved || binding == resolvedBinding(attemptID, saved.Login.Binding)
	}
	final, reason := LoginResultDisposition(incoming, saved.Login.Binding.TargetOrigin, resolved)
	proposal, activeErr := s.activeWorkspaceLogin(ctx, tx, w, currentID, runID, saved.Login, saved.Actor)
	if activeErr != nil && !workspaceLoginInactive(activeErr) {
		return activeErr
	}
	switch {
	case status == "cancelling", activeErr != nil, !s.ReadyForWorkspaceLogin():
		final, reason = "cancelled", "cancelled"
	case saved.Deadline == nil || final == "succeeded" && !time.Now().Before(*saved.Deadline):
		final, reason = "timed_out", "timed_out"
	case final == "succeeded":
		binding := saved.Login.Binding
		site := proposal.loginState.Sites[binding.AccountID][binding.TargetOrigin]
		site.Proof = &loginProof{binding.SecretRef, binding.SecretVersion, time.Now().UTC()}
		proposal.loginState.Sites[binding.AccountID][binding.TargetOrigin] = site
		if err := saveProposalLoginState(ctx, tx, proposal); err != nil {
			return err
		}
	}
	err = recordLoginResult(ctx, tx, runID, final, reason, receipt[:])
	if err != nil {
		return err
	}
	return tx.Commit()
}
