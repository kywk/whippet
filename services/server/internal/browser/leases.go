package browser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

var ErrBusy = errors.New("browser call busy")
var ErrScopeInvalid = errors.New("browser scope changed")

type BrowserLease struct {
	SessionID             string                              `json:"sessionId"`
	LeaseID               string                              `json:"leaseId"`
	State                 string                              `json:"state"`
	Reclaimed             bool                                `json:"reclaimed"`
	TestAccounts          []workspacedomain.AccountDescriptor `json:"testAccounts"`
	TokenID               string                              `json:"-"`
	WorkspaceID           string                              `json:"-"`
	ManagerID             string                              `json:"-"`
	ManagerEpoch          string                              `json:"-"`
	RegistryVersion       string                              `json:"-"`
	RegistrySHA256        string                              `json:"-"`
	WorkspaceContext      json.RawMessage                     `json:"-"`
	AuthorizationRevision int64                               `json:"-"`
	DeadlineAt            time.Time                           `json:"-"`
	AuthorRunID           *string                             `json:"-"`
}

func (p *Service) BrowserLeaseByRequest(ctx context.Context, tokenID, requestID string) (BrowserLease, error) {
	return browserLeaseByRequest(ctx, p.db, tokenID, requestID)
}

func (p *Service) BrowserLeaseOwned(ctx context.Context, token core.AgentToken, sessionID, leaseID string) (BrowserLease, error) {
	if !core.ValidID(sessionID) || !core.ValidID(leaseID) {
		return BrowserLease{}, core.ErrInvalid
	}
	return browserLeaseOwned(ctx, p.db, token, sessionID, leaseID, false)
}

func (p *Service) BrowserLeaseBySession(ctx context.Context, sessionID string) (BrowserLease, error) {
	return browserLeaseBySession(ctx, p.db, sessionID)
}

func (p *Service) OpenBrowserLease(ctx context.Context, token core.AgentToken, requestID, managerID, epoch string, registry RegistryPin, workspace workspacedomain.Workspace) (BrowserLease, bool, error) {
	if workspace.ID != token.WorkspaceID || workspace.ScopeStatus != "confirmed" || !workspacedomain.ConfirmedCanonical(workspace) {
		return BrowserLease{}, false, core.ErrInvalid
	}
	return p.openBrowserLease(ctx, token, requestID, managerID, epoch, registry, &workspace, nil)
}

func (p *Service) OpenExternalBrowserLease(ctx context.Context, token core.AgentToken, claim ClaimKey, managerID, epoch string, registry RegistryPin) (BrowserLease, bool, error) {
	// The external attempt's known lease ID is not a public browser request ID.
	return p.openBrowserLease(ctx, token, core.NewID(), managerID, epoch, registry, nil, &claim)
}

func (p *Service) openBrowserLease(ctx context.Context, token core.AgentToken, requestID, managerID, epoch string, registry RegistryPin, workspace *workspacedomain.Workspace, author *ClaimKey) (BrowserLease, bool, error) {
	if !core.ValidID(requestID) || !core.ValidID(epoch) {
		return BrowserLease{}, false, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return BrowserLease{}, false, err
	}
	defer tx.Rollback()
	w, err := p.workspace.LockScopeForRead(ctx, tx, token.WorkspaceID)
	if err != nil {
		return BrowserLease{}, false, err
	}
	manager, err := p.nodes.DispatchState(ctx, tx, managerID, true)
	if err != nil {
		return BrowserLease{}, false, err
	}
	if err := p.tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
		return BrowserLease{}, false, core.ErrNotFound
	}
	var snapshot *workspacedomain.WorkspaceContext
	var authorRunID *string
	deadline := time.Now().Add(30 * time.Minute)
	if author == nil {
		// Public request IDs remain tombstones after cleanup.
		previous, err := browserLeaseByRequest(ctx, tx, token.ID, requestID)
		if err == nil {
			return previous, true, nil
		}
		if !errors.Is(err, core.ErrNotFound) {
			return BrowserLease{}, false, err
		}
		if w.ScopeStatus != "confirmed" || !workspacedomain.ConfirmedCanonical(w) || w.AuthorizationRevision != workspace.AuthorizationRevision ||
			core.JSONText(w.Settings) != core.JSONText(workspace.Settings) {
			return BrowserLease{}, false, core.ErrConflict
		}
		snapshot = workspacedomain.ScopeContext(w)
	} else {
		current, err := p.author.LockLiveClaim(ctx, tx, token, *author)
		if err != nil {
			return BrowserLease{}, false, err
		}
		snapshot, err = ExternalBrowserSnapshot(ctx, tx, w, token.ID, current.RunID, current.BrowserSessionID)
		if err != nil {
			return BrowserLease{}, false, err
		}
		if current.BrowserSessionID != nil {
			previous, err := browserLeaseForClaim(ctx, tx, *current.BrowserSessionID, current.RunID, token)
			return previous, err == nil, err
		}
		authorRunID = &current.RunID
		if current.DeadlineAt.Before(deadline) {
			deadline = current.DeadlineAt
		}
	}
	if err := w.Management.State.WorkError(); err != nil {
		return BrowserLease{}, false, err
	}
	if !manager.Allows(w.ID) {
		return BrowserLease{}, false, core.ErrConflict
	}
	occupied, err := p.nodes.Occupancy(ctx, tx, managerID)
	if err != nil {
		return BrowserLease{}, false, err
	}
	conn := p.nodes.Connection(managerID)
	if conn.Available(manager.Capacity, occupied) == 0 {
		return BrowserLease{}, false, core.ErrConflict
	}
	lease := BrowserLease{SessionID: core.NewID(), LeaseID: core.NewID(), State: "opening", TokenID: token.ID,
		WorkspaceID: token.WorkspaceID, ManagerID: managerID, ManagerEpoch: epoch,
		RegistryVersion: registry.Version, RegistrySHA256: registry.SHA256,
		WorkspaceContext: json.RawMessage(core.JSONText(snapshot)), AuthorizationRevision: w.AuthorizationRevision,
		DeadlineAt: deadline, AuthorRunID: authorRunID}
	if err := insertBrowserLease(ctx, tx, requestID, lease); err != nil {
		return BrowserLease{}, false, err
	}
	if err := p.corgi.ReserveBrowser(ctx, tx, lease.SessionID, lease.WorkspaceID, lease.ManagerID, lease.AuthorRunID); err != nil {
		return BrowserLease{}, false, err
	}
	if authorRunID != nil {
		if err := p.author.BindBrowser(ctx, tx, *authorRunID, lease.SessionID); err != nil {
			return BrowserLease{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return BrowserLease{}, false, err
	}
	return lease, false, nil
}

// ExternalBrowserSnapshot reads the current scope of a browser-enabled external claim.
func ExternalBrowserSnapshot(ctx context.Context, q core.QueryDB, w workspacedomain.Workspace, tokenID, runID string, sessionID *string) (*workspacedomain.WorkspaceContext, error) {
	raw, proposalID, err := readExternalBrowserScope(ctx, q, w.ID, tokenID, runID, sessionID)
	if err != nil {
		return nil, ErrScopeInvalid
	}
	snapshot, err := workspacedomain.DecodeContext(raw)
	if err != nil {
		return nil, ErrScopeInvalid
	}
	if _, _, err := workspacedomain.ScopeBinding(w, snapshot, proposalID); err != nil {
		return nil, ErrScopeInvalid
	}
	return snapshot, nil
}

func browserLeaseScope(ctx context.Context, q core.QueryDB, w workspacedomain.Workspace, lease BrowserLease) (*workspacedomain.WorkspaceContext, error) {
	snapshot, err := workspacedomain.DecodeContext(lease.WorkspaceContext)
	if err != nil || snapshot == nil || snapshot.WorkspaceID != w.ID || lease.AuthorizationRevision != w.AuthorizationRevision {
		return nil, ErrScopeInvalid
	}
	if lease.AuthorRunID == nil {
		if w.ScopeStatus != "confirmed" || !workspacedomain.ConfirmedCanonical(w) || core.JSONText(workspacedomain.ScopeConfig(w.Settings)) != core.JSONText(snapshot.Config) {
			return nil, ErrScopeInvalid
		}
		return snapshot, nil
	}
	runSnapshot, err := ExternalBrowserSnapshot(ctx, q, w, lease.TokenID, *lease.AuthorRunID, &lease.SessionID)
	if err != nil || !workspacedomain.SameContext(runSnapshot, snapshot) {
		return nil, ErrScopeInvalid
	}
	return snapshot, nil
}

func (p *Service) CloseBrowserLease(ctx context.Context, token core.AgentToken, sessionID, leaseID string) (BrowserLease, error) {
	if !core.ValidID(sessionID) || !core.ValidID(leaseID) {
		return BrowserLease{}, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return BrowserLease{}, err
	}
	defer tx.Rollback()
	if _, err := p.workspace.LockWorkStatus(ctx, tx, token.WorkspaceID); err != nil {
		return BrowserLease{}, err
	}
	if err := p.tokens.LockActiveAgentToken(ctx, tx, token.ID, token.WorkspaceID); err != nil {
		return BrowserLease{}, err
	}
	lease, err := browserLeaseOwned(ctx, tx, token, sessionID, leaseID, true)
	if err != nil {
		return BrowserLease{}, err
	}
	if !lease.Reclaimed && lease.State != "closing" {
		if err := closeLockedBrowserLease(ctx, tx, sessionID); err != nil {
			return BrowserLease{}, err
		}
		entry := audit.Entry{ActorKind: "agent_token", ActorID: token.ID, Action: "close_browser_lease", TargetType: "browser_lease", TargetID: lease.LeaseID, WorkspaceID: &lease.WorkspaceID}
		if err := p.audits.Append(ctx, tx, entry, "succeeded", nil); err != nil {
			return BrowserLease{}, err
		}
		lease.State = "closing"
	}
	return lease, tx.Commit()
}

func (p *Service) MarkBrowserLeaseReclaimPending(ctx context.Context, managerID string) error {
	return markBrowserLeaseReclaimPending(ctx, p.db, managerID)
}

// A Server process cannot recover in-memory call results or prove Docker
// cleanup. Persist that uncertainty before accepting new MCP requests.
func (p *Service) RecoverBrowserLeases(ctx context.Context) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := recoverBrowserLeases(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service) ExpireBrowserLeases(ctx context.Context) error {
	return expireBrowserLeases(ctx, p.db)
}

func (p *Service) BrowserLeasesToClose(ctx context.Context, managerID string) ([]BrowserLease, error) {
	return browserLeasesToClose(ctx, p.db, managerID)
}

func (p *Service) MarkBrowserCloseSent(ctx context.Context, sessionID string) error {
	return markBrowserCloseSent(ctx, p.db, sessionID)
}

func (p *Service) BrowserReady(ctx context.Context, managerID, epoch, sessionID, leaseID string) error {
	return markBrowserReady(ctx, p.db, managerID, epoch, sessionID, leaseID)
}

func (p *Service) BrowserOpenRejected(ctx context.Context, managerID, epoch, sessionID, leaseID string) error {
	return rejectBrowserOpen(ctx, p.db, managerID, epoch, sessionID, leaseID)
}

func (p *Service) BrowserClosed(ctx context.Context, managerID, sessionID, leaseID string, reclaimed bool) error {
	return markBrowserClosed(ctx, p.db, managerID, sessionID, leaseID, reclaimed)
}

func browserCallHash(name string, args []byte) [32]byte {
	return sha256.Sum256(append(append([]byte(name), 0), args...))
}

func (p *Service) AccountToolPinned(lease BrowserLease) bool {
	registry, err := p.loadRegistry()
	return err == nil && registry.MatchesAccountTool(lease)
}

func AccountToolPayload(account, target string) []byte {
	return []byte(core.JSONText(map[string]string{"accountId": account, "targetOrigin": target}))
}

func (p *Service) ReserveBrowserCall(ctx context.Context, token core.AgentToken, lease BrowserLease, callID, name string, args []byte, authorRunID *string) (bool, error) {
	if !core.ValidID(callID) || !core.ValidID(lease.SessionID) || !core.ValidID(lease.LeaseID) {
		return false, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	w, err := p.workspace.LockScopeForRead(ctx, tx, token.WorkspaceID)
	if err != nil {
		return false, err
	}
	if err := p.tokens.LockScopedAgentToken(ctx, tx, token, true); err != nil {
		return false, core.ErrNotFound
	}
	locked, err := browserLeaseOwned(ctx, tx, token, lease.SessionID, lease.LeaseID, true)
	if err != nil {
		return false, err
	}
	if locked.State != "ready" || locked.Reclaimed || core.StringValue(locked.AuthorRunID) != core.StringValue(authorRunID) {
		return false, core.ErrConflict
	}
	if !locked.DeadlineAt.After(time.Now()) {
		return false, ErrScopeInvalid
	}
	if ready, err := p.corgi.BrowserReservationReady(ctx, tx, locked.SessionID); err != nil || !ready {
		return false, ErrScopeInvalid
	}
	snapshot, err := browserLeaseScope(ctx, tx, w, locked)
	if err != nil {
		return false, err
	}
	if name == core.BrowserLoginAccountTool {
		account, target, err := workspacedomain.DecodeAccountToolArguments(args)
		if err != nil || !p.workspace.ReadyForWorkspaceLogin() || !p.AccountToolPinned(locked) {
			return false, workspacedomain.ErrCredentialUnavailable
		}
		binding := workspacedomain.SnapshotAccountBinding(snapshot, w.ID, account, target)
		if binding == nil {
			return false, workspacedomain.ErrCredentialUnavailable
		}
		if err := p.workspace.FormalAccountBindingAllowed(ctx, tx, w, *binding); err != nil {
			return false, err
		}
		args = AccountToolPayload(account, target)
	}
	hash := browserCallHash(name, args)
	prior, err := browserCallRequestHash(ctx, tx, lease.SessionID, callID)
	if err == nil {
		if !bytes.Equal(prior, hash[:]) {
			return false, core.ErrInvalid
		}
		return true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	pending, err := browserCallPending(ctx, tx, lease.SessionID)
	if err != nil {
		return false, err
	}
	if pending {
		return false, ErrBusy
	}
	if err := insertBrowserCall(ctx, tx, lease.SessionID, callID, hash[:]); err != nil {
		return false, err
	}
	return false, tx.Commit()
}

func (p *Service) CompleteBrowserCall(ctx context.Context, sessionID, callID, fixedError string) error {
	return completeBrowserCall(ctx, p.db, sessionID, callID, fixedError)
}

func (p *Service) UnknownBrowserCall(ctx context.Context, sessionID, callID string) error {
	return markBrowserCallUnknown(ctx, p.db, sessionID, callID)
}

func (p *Service) RevokeTokenBrowserLeases(ctx context.Context, tx *sql.Tx, id, workspace string) error {
	return (LifecycleStore{}).RevokeTokenBrowserLeases(ctx, tx, id, workspace)
}
