package workspace

import (
	"context"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

var ErrScopeConfirmation = errors.New("scope_confirmation_required")
var ErrCredentialUnavailable = errors.New("credential_unavailable")

type Capability struct {
	Available bool    `json:"available"`
	Reason    *string `json:"reason"`
}
type WorkspaceCapabilities struct {
	AIExploration   Capability `json:"aiExploration"`
	AIExecution     Capability `json:"aiExecution"`
	ManualExecution Capability `json:"manualExecution"`
	CredentialLogin Capability `json:"credentialLogin"`
}

func capability(available bool, reason string) Capability {
	if available {
		return Capability{Available: true}
	}
	return Capability{Reason: core.StringPointer(reason)}
}
func ConfirmedCanonical(w Workspace) bool {
	return w.Lifecycle == "active" && w.ScopeStatus != "revoking" && w.Settings != nil && len(w.Settings.Targets) > 0
}
func confirmedProposal(w Workspace) bool {
	p := w.CurrentProposal
	return w.ScopeStatus != "revoking" && p != nil && p.ScopeConfirmed && p.BaseRevision == w.Revision && len(p.Content.Targets) > 0 &&
		(p.Status == "pending" || p.Status == "applied" || (p.Status == "stale" && core.StringValue(p.InvalidationReason) == "context_changed"))
}
func ConfigRole(c *WorkspaceConfig, id string) *WorkspaceRole {
	if c != nil {
		for i := range c.LoginRoles {
			if core.StringValue(c.LoginRoles[i].RoleID) == id {
				return &c.LoginRoles[i]
			}
		}
	}
	return nil
}
func loginOriginAllowed(c *WorkspaceConfig, origin string) bool {
	if c == nil {
		return false
	}
	for _, x := range c.ExcludedOrigins {
		if x == origin {
			return false
		}
	}
	for _, x := range c.Targets {
		if x.Origin == origin {
			return true
		}
	}
	for _, x := range c.Dependencies {
		if x.Purpose == "login" && x.Origin == origin {
			return true
		}
	}
	return false
}
func ConfirmedLogin(w Workspace, role string, origin string) bool {
	configs := []*WorkspaceConfig{}
	if ConfirmedCanonical(w) {
		configs = append(configs, w.Settings)
	}
	if confirmedProposal(w) {
		configs = append(configs, &w.CurrentProposal.Content)
	}
	for _, c := range configs {
		r := ConfigRole(c, role)
		if r != nil && r.LoginMethod == "form" && r.LoginOrigin == origin && loginOriginAllowed(c, origin) {
			return true
		}
	}
	return false
}
func SelectedContext(w Workspace, proposalFirst bool) (*WorkspaceContext, *string) {
	c := ScopeContext(w)
	var proposal *string
	if proposalFirst && confirmedProposal(w) {
		c.Config = ScopeConfig(&w.CurrentProposal.Content)
		proposal = core.StringPointer(w.CurrentProposal.ID)
		bindings := []LoginBinding{}
		for _, binding := range c.AccountBindings {
			formal, _ := accountSite(w.Settings, binding.AccountID, binding.TargetOrigin)
			draft, scope := accountSite(&w.CurrentProposal.Content, binding.AccountID, binding.TargetOrigin)
			if draft != nil && testsAuthenticated(scope) && core.JSONText(formal) == core.JSONText(draft) {
				bindings = append(bindings, binding)
			}
		}
		SetAccountSnapshot(c, w.Settings, bindings)
	} else if !ConfirmedCanonical(w) {
		c.Config = nil
		SetAccountSnapshot(c, nil, nil)
	}
	c.RoleRefs = []RoleRef{}
	for _, ref := range w.Roles {
		if ConfigRole(c.Config, ref.RoleID) != nil {
			c.RoleRefs = append(c.RoleRefs, ref)
		}
	}
	return c, proposal
}
func Capabilities(w Workspace, secrets, tls bool) WorkspaceCapabilities {
	exploration := ConfirmedCanonical(w) || confirmedProposal(w)
	c := WorkspaceCapabilities{AIExploration: capability(exploration, "scope_confirmation_required"), AIExecution: capability(ConfirmedCanonical(w), "scope_confirmation_required"), ManualExecution: capability(true, "")}
	reason := "credentials_required"
	switch {
	case !tls:
		reason = "protected_transport_required"
	case !secrets:
		reason = "secrets_unavailable"
	case !exploration:
		reason = "scope_confirmation_required"
	default:
		if len(w.accountBindings) != 0 {
			c.CredentialLogin = capability(true, "")
			return c
		}
		for _, r := range w.Roles {
			if r.Configured {
				for _, config := range []*WorkspaceConfig{w.Settings, proposalConfig(w)} {
					role := ConfigRole(config, r.RoleID)
					if role != nil && ConfirmedLogin(w, r.RoleID, role.LoginOrigin) {
						c.CredentialLogin = capability(true, "")
						return c
					}
				}
			}
		}
	}
	c.CredentialLogin = capability(false, reason)
	return c
}
func proposalConfig(w Workspace) *WorkspaceConfig {
	if w.CurrentProposal != nil {
		return &w.CurrentProposal.Content
	}
	return nil
}

// The Worker enforces this snapshot at runtime. A later settings revision can
// revoke it, but cannot silently grant an existing script additional origins.
func scopeWithin(required, approved *WorkspaceConfig) bool {
	if required == nil || approved == nil || len(required.Targets) == 0 {
		return false
	}
	targets := map[string]bool{}
	deps := map[string]string{}
	excluded := map[string]bool{}
	for _, t := range approved.Targets {
		targets[t.Origin] = true
	}
	for _, d := range approved.Dependencies {
		deps[d.Origin] = d.Purpose
	}
	for _, x := range approved.ExcludedOrigins {
		excluded[x] = true
	}
	for _, t := range required.Targets {
		if !targets[t.Origin] || excluded[t.Origin] {
			return false
		}
	}
	for _, d := range required.Dependencies {
		if deps[d.Origin] != d.Purpose || excluded[d.Origin] {
			return false
		}
	}
	for _, r := range required.LoginRoles {
		current := ConfigRole(approved, core.StringValue(r.RoleID))
		if current == nil || current.LoginOrigin != r.LoginOrigin {
			return false
		}
	}
	return true
}
func ScopeBinding(w Workspace, snapshot *WorkspaceContext, proposal *string) (*int64, *string, error) {
	if snapshot == nil || snapshot.WorkspaceID != w.ID {
		return nil, nil, ErrScopeConfirmation
	}
	if proposal != nil {
		if confirmedProposal(w) && w.CurrentProposal.ID == *proposal && scopeWithin(snapshot.Config, &w.CurrentProposal.Content) {
			rev := w.AuthorizationRevision
			return &rev, proposal, nil
		}
	} else if ConfirmedCanonical(w) && scopeWithin(snapshot.Config, w.Settings) {
		rev := w.AuthorizationRevision
		return &rev, nil, nil
	}
	return nil, nil, ErrScopeConfirmation
}
func ExecutionBinding(w Workspace, origin string, snapshot *WorkspaceContext) (*int64, *string, error) {
	if OfflineManualExecution(origin, snapshot) {
		return nil, nil, nil
	}
	if origin != "manual" && origin != "ai" {
		return nil, nil, core.ErrInvalid
	}
	return ScopeBinding(w, snapshot, nil)
}

func OfflineManualExecution(origin string, snapshot *WorkspaceContext) bool {
	return origin == "manual" && (snapshot == nil || snapshot.Config == nil)
}

// Unacknowledged network/AI work already being cancelled must not be started
// solely to explain cancellation; Manager can persist an unknown cancel result.

// Kept as the common tick seam; B validates actual assignments at claim/replay.

func (s *Service) CheckAssignment(ctx context.Context, q core.QueryDB, a AssignmentScope) (*LoginVerification, error) {
	if a.Kind == WorkspaceLoginVerificationKind {
		if core.Terminal(a.Status) || a.Status == "cancelling" {
			return nil, nil
		}
		if !s.ReadyForWorkspaceLogin() {
			return nil, ErrScopeConfirmation
		}
		saved, err := readPersistedWorkspaceLogin(ctx, q, a.ID)
		if err != nil {
			return nil, err
		}
		if a.Status == "dispatched" && !a.Acked && saved.Deadline != nil && !time.Now().Before(*saved.Deadline) {
			return nil, ErrScopeConfirmation
		}
		w, proposal, err := ReadCore(ctx, q, a.WorkspaceID, false)
		if err != nil {
			return nil, err
		}
		if _, err = s.activeWorkspaceLogin(ctx, q, w, proposal, a.ID, saved.Login, saved.Actor); err != nil {
			if workspaceLoginInactive(err) {
				return nil, ErrScopeConfirmation
			}
			return nil, err
		}
		return saved.Login, nil
	}
	if a.Kind == "author" && !a.UsesBrowserTools {
		return nil, nil
	}
	if a.Kind != "author" && OfflineManualExecution(a.ScriptOrigin, a.WorkspaceContext) {
		return nil, nil
	}
	w, pid, err := ReadCore(ctx, q, a.WorkspaceID, false)
	if err != nil {
		return nil, err
	}
	w, err = FillWorkspace(ctx, q, w, pid, s.config.Secrets != nil, s.config.CredentialTLS)
	if err != nil {
		return nil, err
	}
	if a.Kind == "author" {
		_, _, err = ScopeBinding(w, a.WorkspaceContext, a.ScopeProposalID)
	} else {
		_, _, err = ExecutionBinding(w, a.ScriptOrigin, a.WorkspaceContext)
	}
	return nil, err
}

// AssignmentScope contains the facts needed to recheck a run's scope.
type AssignmentScope struct {
	ID, Kind, Status, WorkspaceID, ScriptOrigin string
	Acked, UsesBrowserTools                     bool
	WorkspaceContext                            *WorkspaceContext
	ScopeProposalID                             *string
}

func CanDispatch(gateway bool, archive ArchiveStatus, kind, scriptOrigin string, snapshot *WorkspaceContext, usesBrowserTools bool) bool {
	return !gateway && kind != WorkspaceLoginVerificationKind && archive.WorkError() == nil &&
		((kind != "author" && OfflineManualExecution(scriptOrigin, snapshot)) || (kind == "author" && !usesBrowserTools))
}
