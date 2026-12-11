package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type CredentialRequest struct {
	RoleID        string `json:"roleId"`
	SecretRef     string `json:"secretRef"`
	SecretVersion int    `json:"secretVersion"`
}
type CredentialResolution struct {
	WorkspaceID   string `json:"workspaceId"`
	RunID         string `json:"runId"`
	AttemptID     string `json:"attemptId"`
	RoleID        string `json:"roleId"`
	SecretRef     string `json:"secretRef"`
	SecretVersion int    `json:"secretVersion"`
	LoginOrigin   string `json:"loginOrigin"`
	Username      string `json:"username"`
	Password      string `json:"password"`
}

type AccountCredentialRequest struct {
	AccountID     string `json:"accountId"`
	TargetOrigin  string `json:"targetOrigin"`
	SecretRef     string `json:"secretRef"`
	SecretVersion int    `json:"secretVersion"`
}

type AccountCredentialResolution struct {
	WorkspaceID   string `json:"workspaceId"`
	RunID         string `json:"runId"`
	AttemptID     string `json:"attemptId"`
	AccountID     string `json:"accountId"`
	TargetOrigin  string `json:"targetOrigin"`
	SecretRef     string `json:"secretRef"`
	SecretVersion int    `json:"secretVersion"`
	LoginOrigin   string `json:"loginOrigin"`
	Username      string `json:"username"`
	Password      string `json:"password"`
}

func (s *Service) OpenAccountSecret(ctx context.Context, q core.QueryDB, workspace string, binding LoginBinding) (CredentialValues, error) {
	nonce, encrypted, err := readWorkspaceSecret(ctx, q, workspace, binding)
	if errors.Is(err, sql.ErrNoRows) {
		return CredentialValues{}, ErrCredentialUnavailable
	}
	if err != nil {
		return CredentialValues{}, err
	}
	values, err := s.config.Secrets.Open(workspace, binding.AccountID, binding.SecretRef, binding.SecretVersion, nonce, encrypted)
	if err != nil || !core.ValidOutputText(values.Username, 4096) || !core.ValidOutputText(values.Password, 4096) {
		return CredentialValues{}, ErrSecretsUnavailable
	}
	return values, nil
}

func (s *Service) ResolveRunAccountCredentials(ctx context.Context, manager, run, attempt string, request AccountCredentialRequest) (AccountCredentialResolution, error) {
	var result AccountCredentialResolution
	if s.config.Secrets == nil {
		return result, ErrSecretsUnavailable
	}
	if !s.ReadyForWorkspaceLogin() {
		return result, ErrCredentialUnavailable
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	workspace, kind, err := accountRunOwner(ctx, tx, run, manager, attempt)
	if err != nil {
		return result, err
	}
	var saved persistedWorkspaceLogin
	if kind == WorkspaceLoginVerificationKind {
		saved, err = readPersistedWorkspaceLogin(ctx, tx, run)
		if err != nil {
			return result, err
		}
		if _, err := s.roles.LockActorSiteRole(ctx, tx, saved.Actor); err != nil {
			if errors.Is(err, core.ErrNotFound) {
				return result, ErrCredentialUnavailable
			}
			return result, err
		}
	}
	w, current, err := ReadCore(ctx, tx, workspace, true)
	if err != nil {
		return result, err
	}
	state, err := lockAccountRun(ctx, tx, run, manager, attempt)
	if err != nil {
		return result, err
	}
	if state.released || state.status != "running" && state.status != "dispatched" {
		return result, ErrCredentialUnavailable
	}
	if err := s.runs.CheckWorkspaceCredentialAuthority(ctx, tx, run, attempt, manager); err != nil {
		return result, ErrCredentialUnavailable
	}
	var binding LoginBinding
	if kind == WorkspaceLoginVerificationKind {
		if saved.Deadline == nil || !time.Now().Before(*saved.Deadline) {
			return result, ErrCredentialUnavailable
		}
		binding = saved.Login.Binding
		if binding.AccountID != request.AccountID || binding.TargetOrigin != request.TargetOrigin {
			return result, ErrCredentialUnavailable
		}
		if _, err := s.activeWorkspaceLogin(ctx, tx, w, current, run, saved.Login, saved.Actor); err != nil {
			if workspaceLoginInactive(err) {
				return result, ErrCredentialUnavailable
			}
			return result, err
		}
	} else {
		snapshot, err := DecodeContext(state.context)
		if err != nil {
			return result, err
		}
		allowed := SnapshotAccountBinding(snapshot, workspace, request.AccountID, request.TargetOrigin)
		if allowed == nil {
			return result, ErrCredentialUnavailable
		}
		binding = *allowed
		if err := FormalAccountBindingAllowed(ctx, tx, w, binding); err != nil {
			return result, err
		}
	}
	if binding.SecretRef != request.SecretRef || binding.SecretVersion != request.SecretVersion {
		return result, ErrCredentialUnavailable
	}
	values, err := s.OpenAccountSecret(ctx, tx, workspace, binding)
	if err != nil {
		return result, err
	}
	origin, err := URLOrigin(binding.EntryURL)
	if err != nil {
		return result, ErrCredentialUnavailable
	}
	if err := RecordResolvedAccount(ctx, tx, run, attempt, binding); err != nil {
		return result, err
	}
	result = AccountCredentialResolution{workspace, run, attempt, binding.AccountID, binding.TargetOrigin, binding.SecretRef, binding.SecretVersion, origin, values.Username, values.Password}
	return result, tx.Commit()
}

func taskRole(snapshot *WorkspaceContext, request CredentialRequest) (*WorkspaceRole, error) {
	if snapshot == nil {
		return nil, core.ErrNotFound
	}
	role := ConfigRole(snapshot.Config, request.RoleID)
	if role == nil || role.LoginMethod != "form" || !loginOriginAllowed(snapshot.Config, role.LoginOrigin) {
		return nil, core.ErrNotFound
	}
	for _, ref := range snapshot.RoleRefs {
		if ref.RoleID == request.RoleID {
			if ref.SecretRef == nil || *ref.SecretRef != request.SecretRef {
				return nil, core.ErrNotFound
			}
			if !ref.Configured || ref.SecretVersion == nil || *ref.SecretVersion != request.SecretVersion {
				return nil, ErrCredentialUnavailable
			}
			return role, nil
		}
	}
	return nil, core.ErrNotFound
}

func (s *Service) ResolveWorkspaceCredentials(ctx context.Context, manager, run, attempt string, request CredentialRequest) (CredentialResolution, error) {
	var result CredentialResolution
	if s.config.Secrets == nil {
		return result, ErrSecretsUnavailable
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	workspace, err := roleRunOwner(ctx, tx, run)
	if err != nil {
		return result, err
	}
	w, pid, err := ReadCore(ctx, tx, workspace, true)
	if err != nil {
		return result, err
	}
	w, err = FillWorkspace(ctx, tx, w, pid, true, s.config.CredentialTLS)
	if err != nil {
		return result, err
	}
	state, err := lockRoleRun(ctx, tx, run, workspace)
	if err != nil {
		return result, err
	}
	if !state.manager.Valid || state.manager.String != manager || !state.attempt.Valid || state.attempt.String != attempt ||
		state.released || (state.status != "running" && state.status != "dispatched") {
		return result, ErrCredentialUnavailable
	}
	if err := s.runs.CheckWorkspaceCredentialAuthority(ctx, tx, run, attempt, manager); err != nil {
		return result, ErrCredentialUnavailable
	}
	snapshot, err := DecodeContext(state.context)
	if err != nil {
		return result, err
	}
	if snapshot == nil || snapshot.WorkspaceID != workspace {
		return result, core.ErrNotFound
	}
	role, err := taskRole(snapshot, request)
	if err != nil {
		return result, err
	}
	if !ConfirmedLogin(w, request.RoleID, role.LoginOrigin) {
		return result, ErrCredentialUnavailable
	}
	values, err := s.resolveBoundRole(ctx, tx, workspace, request)
	if err != nil {
		return result, err
	}
	if err = recordResolvedRole(ctx, tx, run, request.RoleID); err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return CredentialResolution{WorkspaceID: workspace, RunID: run, AttemptID: attempt, RoleID: request.RoleID, SecretRef: request.SecretRef, SecretVersion: request.SecretVersion, LoginOrigin: role.LoginOrigin, Username: values.Username, Password: values.Password}, nil
}

func (s *Service) ResolveBrowserRole(ctx context.Context, tx *sql.Tx, workspace Workspace, snapshot *WorkspaceContext, request CredentialRequest) (CredentialValues, string, error) {
	role, err := taskRole(snapshot, request)
	if err != nil || !ConfirmedLogin(workspace, request.RoleID, role.LoginOrigin) {
		return CredentialValues{}, "", ErrCredentialUnavailable
	}
	values, err := s.resolveBoundRole(ctx, tx, workspace.ID, request)
	return values, role.LoginOrigin, err
}

func (s *Service) resolveBoundRole(ctx context.Context, tx *sql.Tx, workspace string, request CredentialRequest) (CredentialValues, error) {
	ref, err := lockCredentialRole(ctx, tx, workspace, request.RoleID)
	if err != nil {
		return CredentialValues{}, err
	}
	if !ref.Configured || ref.SecretRef == nil || *ref.SecretRef != request.SecretRef || ref.SecretVersion == nil || *ref.SecretVersion != request.SecretVersion {
		return CredentialValues{}, ErrCredentialUnavailable
	}
	return s.OpenAccountSecret(ctx, tx, workspace, LoginBinding{
		AccountID: request.RoleID, SecretRef: request.SecretRef, SecretVersion: request.SecretVersion,
	})
}
