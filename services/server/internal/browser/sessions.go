package browser

import (
	"bytes"
	"context"
	"database/sql"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type BrowserSessionItem struct {
	SessionID  string    `json:"sessionId"`
	LeaseID    string    `json:"leaseId"`
	State      string    `json:"state"`
	CreatedAt  time.Time `json:"createdAt"`
	DeadlineAt time.Time `json:"deadlineAt"`
}

type BrowserSessionTarget = node.BrowserSessionTarget

func (p *Service) BrowserSessions(ctx context.Context, workspace, managerID, epoch string) ([]BrowserSessionItem, error) {
	if !core.ValidID(workspace) || !core.ValidID(epoch) || managerID == "" {
		return nil, core.ErrInvalid
	}
	return browserSessions(ctx, p.db, workspace, managerID, epoch)
}

func (p *Service) BrowserSessionLiveTarget(ctx context.Context, sessionID, leaseID string) (BrowserSessionTarget, error) {
	if !core.ValidID(sessionID) || !core.ValidID(leaseID) {
		return BrowserSessionTarget{}, core.ErrInvalid
	}
	return browserSessionLiveTarget(ctx, p.db, sessionID, leaseID)
}

type BrowserSessionCredentials struct {
	SessionID   string `json:"sessionId"`
	LeaseID     string `json:"leaseId"`
	WorkspaceID string `json:"workspaceId"`
	RoleID      string `json:"roleId"`
	LoginOrigin string `json:"loginOrigin"`
	Username    string `json:"username"`
	Password    string `json:"password"`
}

func (p *Service) lockBrowserCredentialLease(ctx context.Context, tx *sql.Tx, managerID, epoch, sessionID, leaseID string) (workspacedomain.Workspace, BrowserLease, *workspacedomain.WorkspaceContext, error) {
	token, err := browserLeaseOwner(ctx, tx, sessionID, leaseID)
	if err != nil {
		return workspacedomain.Workspace{}, BrowserLease{}, nil, err
	}
	w, proposalID, err := p.workspace.ReadCore(ctx, tx, token.WorkspaceID, true)
	if err != nil {
		return w, BrowserLease{}, nil, err
	}
	if err := p.tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
		return w, BrowserLease{}, nil, workspacedomain.ErrCredentialUnavailable
	}
	w, err = p.workspace.FillWorkspace(ctx, tx, w, proposalID, true, p.workspace.CredentialTransportProtected())
	if err != nil {
		return w, BrowserLease{}, nil, err
	}
	lease, err := browserLeaseOwned(ctx, tx, token, sessionID, leaseID, true)
	if err != nil {
		return w, lease, nil, err
	}
	if lease.State != "ready" || lease.Reclaimed || !lease.DeadlineAt.After(time.Now()) || lease.ManagerID != managerID || lease.ManagerEpoch != epoch {
		return w, lease, nil, workspacedomain.ErrCredentialUnavailable
	}
	snapshot, err := browserLeaseScope(ctx, tx, w, lease)
	if err != nil {
		return w, lease, nil, workspacedomain.ErrCredentialUnavailable
	}
	return w, lease, snapshot, nil
}

func (p *Service) ResolveBrowserSessionCredentials(ctx context.Context, managerID, epoch, sessionID, leaseID, roleID string) (BrowserSessionCredentials, error) {
	var result BrowserSessionCredentials
	if !p.workspace.HasSecretVault() {
		return result, workspacedomain.ErrSecretsUnavailable
	}
	if !core.ValidID(sessionID) || !core.ValidID(leaseID) || !core.ValidID(roleID) || !core.ValidID(epoch) || managerID == "" {
		return result, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	w, lease, snapshot, err := p.lockBrowserCredentialLease(ctx, tx, managerID, epoch, sessionID, leaseID)
	if err != nil {
		return result, err
	}
	workspaceID := lease.WorkspaceID
	var request workspacedomain.CredentialRequest
	request.RoleID = roleID
	for _, ref := range snapshot.RoleRefs {
		if ref.RoleID == roleID && ref.Configured && ref.SecretRef != nil && ref.SecretVersion != nil {
			request.SecretRef, request.SecretVersion = *ref.SecretRef, *ref.SecretVersion
			break
		}
	}
	if request.SecretRef == "" || request.SecretVersion < 1 {
		return result, workspacedomain.ErrCredentialUnavailable
	}
	values, origin, err := p.workspace.ResolveBrowserRole(ctx, tx, w, snapshot, request)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	return BrowserSessionCredentials{sessionID, leaseID, workspaceID, roleID, origin, values.Username, values.Password}, nil
}

type BrowserSessionAccountCredentials struct {
	SessionID    string `json:"sessionId"`
	LeaseID      string `json:"leaseId"`
	WorkspaceID  string `json:"workspaceId"`
	CallID       string `json:"callId"`
	AccountID    string `json:"accountId"`
	TargetOrigin string `json:"targetOrigin"`
	LoginOrigin  string `json:"loginOrigin"`
	Username     string `json:"username"`
	Password     string `json:"password"`
}

func (p *Service) ResolveBrowserSessionAccountCredentials(ctx context.Context, manager, epoch, sessionID, leaseID, callID, accountID, target string) (BrowserSessionAccountCredentials, error) {
	var result BrowserSessionAccountCredentials
	if !p.workspace.HasSecretVault() {
		return result, workspacedomain.ErrSecretsUnavailable
	}
	if !p.workspace.ReadyForWorkspaceLogin() {
		return result, workspacedomain.ErrCredentialUnavailable
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	w, lease, snapshot, err := p.lockBrowserCredentialLease(ctx, tx, manager, epoch, sessionID, leaseID)
	if err != nil {
		return result, err
	}
	binding := workspacedomain.SnapshotAccountBinding(snapshot, w.ID, accountID, target)
	if binding == nil || !p.AccountToolPinned(lease) {
		return result, workspacedomain.ErrCredentialUnavailable
	}
	prior, callState, err := lockBrowserCall(ctx, tx, sessionID, callID)
	if err != nil {
		return result, err
	}
	expected := browserCallHash(core.BrowserLoginAccountTool, AccountToolPayload(accountID, target))
	if callState != "sent" || !bytes.Equal(prior, expected[:]) {
		return result, workspacedomain.ErrCredentialUnavailable
	}
	if err := p.workspace.FormalAccountBindingAllowed(ctx, tx, w, *binding); err != nil {
		return result, err
	}
	values, err := p.workspace.OpenAccountSecret(ctx, tx, w.ID, *binding)
	if err != nil {
		return result, err
	}
	origin, err := workspacedomain.URLOrigin(binding.EntryURL)
	if err != nil {
		return result, workspacedomain.ErrCredentialUnavailable
	}
	if lease.AuthorRunID != nil {
		attemptID, err := lockBrowserAuthorAttempt(ctx, tx, *lease.AuthorRunID, w.ID)
		if err != nil {
			return result, err
		}
		if err := p.workspace.RecordResolvedAccount(ctx, tx, *lease.AuthorRunID, attemptID, *binding); err != nil {
			return result, err
		}
	}
	result = BrowserSessionAccountCredentials{sessionID, leaseID, w.ID, callID, accountID, target, origin, values.Username, values.Password}
	return result, tx.Commit()
}

// WithTestAccounts exposes only credentials usable for the lease's current scope.
func (p *Service) WithTestAccounts(ctx context.Context, lease BrowserLease) (BrowserLease, error) {
	lease.TestAccounts = []workspacedomain.AccountDescriptor{}
	if lease.State == "ready" && !lease.Reclaimed && lease.DeadlineAt.After(time.Now()) &&
		p.workspace.ReadyForWorkspaceLogin() && p.AccountToolPinned(lease) {
		w, _, err := p.workspace.ReadCore(ctx, p.db, lease.WorkspaceID, false)
		if err != nil {
			return BrowserLease{}, err
		}
		snapshot, err := browserLeaseScope(ctx, p.db, w, lease)
		if err == nil {
			for _, descriptor := range snapshot.TestAccounts {
				filtered := descriptor
				filtered.Sites = []workspacedomain.AccountSiteDescriptor{}
				for _, site := range descriptor.Sites {
					binding := workspacedomain.SnapshotAccountBinding(snapshot, w.ID, descriptor.AccountID, site.TargetOrigin)
					if binding != nil && p.workspace.FormalAccountBindingAllowed(ctx, p.db, w, *binding) == nil {
						filtered.Sites = append(filtered.Sites, site)
					}
				}
				if len(filtered.Sites) > 0 {
					lease.TestAccounts = append(lease.TestAccounts, filtered)
				}
			}
		}
	}
	return lease, nil
}
