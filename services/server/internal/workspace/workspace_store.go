package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
)

const workspaceCoreColumns = `w.id,COALESCE(w.management_name,w.name),w.settings,w.lifecycle,w.canonical_config,w.authorization_revision,w.scope_status,
 (SELECT c.id FROM conversations c WHERE c.workspace_id=w.id AND c.owner_type='workspace'),
 (SELECT r.id FROM runs r WHERE r.workspace_id=w.id AND r.test_id IS NULL AND r.kind='author' AND r.status IN ('queued','dispatched','running','collecting','cancelling')),w.current_proposal_id,w.login_state,` + workspaceManagementColumns

func ReadCore(ctx context.Context, q core.QueryDB, id string, lock bool) (Workspace, *string, error) {
	stmt := `SELECT ` + workspaceCoreColumns + ` FROM workspaces w WHERE w.id=$1`
	if lock {
		stmt += " FOR UPDATE OF w"
	}
	return scanWorkspaceCore(q.QueryRowContext(ctx, stmt, id))
}

func (s *Service) LockSettings(ctx context.Context, tx *sql.Tx, id string) (Workspace, *string, error) {
	if err := core.AuthorizeWorkspace(ctx, id); err != nil {
		return Workspace{}, nil, err
	}
	actor := core.ActorFromContext(ctx)
	if actor.User.ID == "" {
		return ReadCore(ctx, tx, id, true)
	}
	// Match membership writes: lock the directory role before the Workspace.
	role, err := s.roles.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return Workspace{}, nil, err
	}
	w, proposalID, err := ReadCore(ctx, tx, id, true)
	if err != nil || access.IsSiteAdmin(role) {
		return w, proposalID, err
	}
	member, err := s.roles.ReadMemberRole(ctx, tx, id, actor.User.ID)
	if err != nil {
		return w, proposalID, err
	}
	permissions := access.PermissionsForWorkspace(role, member)
	if !permissions.ManageTests {
		return w, proposalID, core.ErrNotFound
	}
	if !permissions.ManageSettings {
		return w, proposalID, core.ErrForbidden
	}
	return w, proposalID, nil
}

func scanWorkspaceCore(row core.Scanner, extra ...any) (Workspace, *string, error) {
	var w Workspace
	var rawSettings, config, loginState []byte
	var proposalID *string
	fields := []any{&w.ID, &w.Name, &rawSettings, &w.Lifecycle, &config, &w.AuthorizationRevision, &w.ScopeStatus, &w.ConversationID, &w.ActiveRunID, &proposalID, &loginState}
	fields = append(fields, w.Management.scanFields()...)
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return w, nil, core.DBError(err)
	}
	w.Management.setUTC()
	s, err := DecodeSettings(rawSettings)
	if err != nil {
		return w, nil, err
	}
	w.WorkspaceSettings = *s
	if len(config) > 0 && json.Unmarshal(config, &w.Settings) != nil {
		return w, nil, fmt.Errorf("invalid saved Workspace configuration")
	}
	if err := json.Unmarshal(loginState, &w.loginState); err != nil {
		return w, nil, fmt.Errorf("invalid saved Workspace login state")
	}
	w.SiteReadiness = SiteReadinessForConfig(w.Settings, ConfirmedCanonical(w))
	w.Roles = []RoleRef{}
	return w, proposalID, nil
}

const workspaceProposalColumns = `id,workspace_id,conversation_id,source_run_id,base_revision,context_revision,status,content,scope_hash,scope_confirmed,invalidation_reason,applied_revision,created_at,login_state`

func readProposal(ctx context.Context, q core.QueryDB, workspaceID, id string, lock bool) (WorkspaceProposal, error) {
	stmt := `SELECT ` + workspaceProposalColumns + ` FROM workspace_proposals WHERE id=$1 AND workspace_id=$2`
	if lock {
		stmt += " FOR UPDATE"
	}
	p, err := scanWorkspaceProposal(q.QueryRowContext(ctx, stmt, id, workspaceID))
	if err != nil {
		return p, err
	}
	err = populateProposalLogin(ctx, q, &p, nil)
	return p, err
}

func scanWorkspaceProposal(row core.Scanner) (WorkspaceProposal, error) {
	var p WorkspaceProposal
	var raw, loginState []byte
	if err := row.Scan(&p.ID, &p.WorkspaceID, &p.ConversationID, &p.SourceRunID, &p.BaseRevision, &p.ContextRevision, &p.Status, &raw, &p.ScopeHash, &p.ScopeConfirmed, &p.InvalidationReason, &p.AppliedRevision, &p.CreatedAt, &loginState); err != nil {
		return p, core.DBError(err)
	}
	if json.Unmarshal(raw, &p.Content) != nil || json.Unmarshal(loginState, &p.loginState) != nil {
		return p, fmt.Errorf("invalid saved Workspace proposal")
	}
	p.CreatedAt = p.CreatedAt.UTC()
	return p, nil
}

func populateProposalLogin(ctx context.Context, q core.QueryDB, p *WorkspaceProposal, lookup workspaceCredentialLookup) error {
	var err error
	p.SiteReadiness, p.AccountCredentials, _, err = projectWorkspaceLogin(ctx, q, p.WorkspaceID, &p.Content, p.loginState, p.ScopeConfirmed, lookup)
	return err
}

func populateWorkspaceLogin(ctx context.Context, q core.QueryDB, w *Workspace, lookup workspaceCredentialLookup) error {
	var err error
	w.SiteReadiness, _, w.accountBindings, err = projectWorkspaceLogin(ctx, q, w.ID, w.Settings, w.loginState, ConfirmedCanonical(*w), lookup)
	return err
}

func FillWorkspace(ctx context.Context, q core.QueryDB, w Workspace, proposalID *string, secrets bool, tls ...bool) (Workspace, error) {
	if err := populateWorkspaceLogin(ctx, q, &w, nil); err != nil {
		return w, err
	}
	w.SecretsAvailable = secrets
	if proposalID != nil {
		p, err := readProposal(ctx, q, w.ID, *proposalID, false)
		if err != nil {
			return w, err
		}
		w.CurrentProposal = &p
	}
	ids := workspaceRoleIDs(w)
	rows, err := q.QueryContext(ctx, `SELECT `+workspaceRoleColumns+` FROM workspace_roles WHERE workspace_id=$1 ORDER BY id`, w.ID)
	if err != nil {
		return w, err
	}
	defer rows.Close()
	for rows.Next() {
		ref, err := scanWorkspaceRole(rows)
		if err != nil {
			return w, err
		}
		if ids[ref.RoleID] {
			w.Roles = append(w.Roles, ref)
		}
	}
	if err := rows.Err(); err != nil {
		return w, err
	}
	setWorkspaceAvailability(&w, secrets, len(tls) > 0 && tls[0])
	return w, nil
}

func workspaceRoleIDs(w Workspace) map[string]bool {
	ids := map[string]bool{}
	if w.Settings != nil {
		for _, role := range w.Settings.LoginRoles {
			if role.RoleID != nil {
				ids[*role.RoleID] = true
			}
		}
	}
	if w.CurrentProposal != nil {
		for _, role := range w.CurrentProposal.Content.LoginRoles {
			if role.RoleID != nil {
				ids[*role.RoleID] = true
			}
		}
	}
	return ids
}

const workspaceRoleColumns = `id,secret_ref,secret_version,configured`

func scanWorkspaceRole(row core.Scanner, extra ...any) (RoleRef, error) {
	var ref RoleRef
	fields := []any{&ref.RoleID, &ref.SecretRef, &ref.SecretVersion, &ref.Configured}
	err := row.Scan(append(fields, extra...)...)
	return ref, err
}

func setWorkspaceAvailability(w *Workspace, secrets, tls bool) {
	w.SecretsAvailable = secrets
	if reason := ErrorCode(w.Management.State.WorkError()); reason != "" {
		unavailable := capability(false, reason)
		w.Capabilities = WorkspaceCapabilities{AIExploration: unavailable, AIExecution: unavailable, ManualExecution: unavailable, CredentialLogin: unavailable}
		return
	}
	w.Capabilities = Capabilities(*w, secrets, tls)

}

func ScopeContext(w Workspace) *WorkspaceContext {
	scope := &WorkspaceContext{WorkspaceID: w.ID, SettingsRevision: w.Revision, Config: ScopeConfig(w.Settings), RoleRefs: w.Roles}
	SetAccountSnapshot(scope, w.Settings, w.accountBindings)
	return scope
}

func DecodeContext(raw []byte) (*WorkspaceContext, error) {
	var c *WorkspaceContext
	if len(raw) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("invalid saved Workspace context")
	}
	return c, nil
}
func SameContext(a, b *WorkspaceContext) bool { return core.JSONText(a) == core.JSONText(b) }
func ContextForTest(ctx context.Context, q core.QueryDB, testID string) (*WorkspaceContext, error) {
	w, err := ForTest(ctx, q, testID)
	if err != nil {
		return nil, err
	}
	return ScopeContext(w), nil
}

func (s *Service) CreateWorkspace(ctx context.Context, name string) (Workspace, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名工作區"
	}
	if !configName(name) {
		return Workspace{}, ConfigError()
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	if actor := core.ActorFromContext(ctx); actor.User.ID != "" {
		if err := s.roles.RequireSiteManager(ctx, tx, actor); err != nil {
			return Workspace{}, err
		}
	}
	id, conversationID := core.NewID(), core.NewID()
	if err = insertDraftWorkspace(ctx, tx, id, name); err != nil {
		return Workspace{}, err
	}
	if err = insertWorkspaceConversation(ctx, tx, id, conversationID); err != nil {
		return Workspace{}, err
	}
	if s.config.AgentDefaults != nil {
		if err = s.config.AgentDefaults.CopyDefaults(ctx, tx, id, core.ActorFromContext(ctx).User.ID); err != nil {
			return Workspace{}, err
		}
	}
	w, proposal, err := ReadCore(ctx, tx, id, false)
	if err != nil {
		return w, err
	}
	w, err = FillWorkspace(ctx, tx, w, proposal, s.config.Secrets != nil, s.config.CredentialTLS)
	if err != nil {
		return w, err
	}
	if err = tx.Commit(); err != nil {
		return w, err
	}
	return w, nil
}

func (s *Service) WorkspaceProposal(ctx context.Context, workspaceID, id string) (WorkspaceProposal, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return WorkspaceProposal{}, err
	}
	defer tx.Rollback()
	proposal, err := readProposal(ctx, tx, workspaceID, id, false)
	if err != nil {
		return proposal, err
	}
	return proposal, tx.Commit()
}

func RoleEligible(w Workspace, id string) bool {
	if w.Settings != nil {
		for _, r := range w.Settings.LoginRoles {
			if core.StringValue(r.RoleID) == id {
				return true
			}
		}
	}
	if w.CurrentProposal != nil && (w.CurrentProposal.Status == "pending" || confirmedProposal(w)) {
		for _, r := range w.CurrentProposal.Content.LoginRoles {
			if core.StringValue(r.RoleID) == id {
				return true
			}
		}
	}
	return false
}
func (s *Service) lockCredentialRole(ctx context.Context, tx *sql.Tx, workspaceID, roleID string, expected int, secrets bool) (Workspace, RoleRef, error) {
	w, pid, err := s.LockSettings(ctx, tx, workspaceID)
	if err != nil {
		return w, RoleRef{}, err
	}
	w, err = FillWorkspace(ctx, tx, w, pid, secrets)
	if err != nil {
		return w, RoleRef{}, err
	}
	if !RoleEligible(w, roleID) {
		return w, RoleRef{}, core.ErrNotFound
	}
	r, err := lockCredentialRole(ctx, tx, workspaceID, roleID)
	if err != nil {
		return w, r, err
	}
	current := 0
	if r.SecretVersion != nil {
		current = *r.SecretVersion
	}
	if current != expected {
		return w, r, core.ErrConflict
	}
	return w, r, nil
}
func (s *Service) SaveWorkspaceCredentials(ctx context.Context, workspaceID, roleID string, expected int, values CredentialValues) (RoleRef, error) {
	if s.config.Secrets == nil {
		return RoleRef{}, ErrSecretsUnavailable
	}
	if expected < 0 || !core.ValidOutputText(values.Username, 4096) || !core.ValidOutputText(values.Password, 4096) {
		return RoleRef{}, fmt.Errorf("%w: invalid credential fields", core.ErrInvalid)
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return RoleRef{}, err
	}
	defer tx.Rollback()
	w, ref, err := s.lockCredentialRole(ctx, tx, workspaceID, roleID, expected, true)
	if err != nil {
		return ref, err
	}
	if err := w.Management.State.WorkError(); err != nil {
		return ref, err
	}
	workspaceID, roleID = w.ID, ref.RoleID
	if err = revokeRoleSecrets(ctx, tx, workspaceID, roleID); err != nil {
		return ref, err
	}
	secretRef, version, err := s.sealAccountSecret(ctx, tx, workspaceID, roleID, values)
	if err != nil {
		return ref, err
	}
	ref.SecretRef = &secretRef
	if err = configureWorkspaceRole(ctx, tx, workspaceID, roleID, *ref.SecretRef, version); err != nil {
		return ref, err
	}
	if err = bumpWorkspaceAuthorization(ctx, tx, workspaceID); err != nil {
		return ref, err
	}
	if err = s.work.CancelRoleRuns(ctx, tx, workspaceID, roleID); err != nil {
		return ref, err
	}
	if err = s.work.CancelAccountConsumers(ctx, tx, workspaceID, roleID, "", true); err != nil {
		return ref, err
	}
	if err = s.drafts.RefreshWorkspaceDrafts(ctx, tx, workspaceID, true); err != nil {
		return ref, err
	}
	ref.SecretVersion = &version
	ref.Configured = true
	if err = tx.Commit(); err != nil {
		return ref, err
	}
	return ref, nil
}
func (s *Service) RevokeWorkspaceCredentials(ctx context.Context, workspaceID, roleID string, expected int) (RoleRef, error) {
	if s.config.Secrets == nil {
		return RoleRef{}, ErrSecretsUnavailable
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return RoleRef{}, err
	}
	defer tx.Rollback()
	_, ref, err := s.lockCredentialRole(ctx, tx, workspaceID, roleID, expected, true)
	if err != nil {
		return ref, err
	}
	if err = revokeRoleSecrets(ctx, tx, workspaceID, roleID); err != nil {
		return ref, err
	}
	if err = disableWorkspaceRole(ctx, tx, workspaceID, roleID); err != nil {
		return ref, err
	}
	if ref.Configured {
		if err = s.work.CancelRoleRuns(ctx, tx, workspaceID, roleID); err != nil {
			return ref, err
		}
		if err = s.work.CancelAccountConsumers(ctx, tx, workspaceID, roleID, "", true); err != nil {
			return ref, err
		}
		if err = s.drafts.RefreshWorkspaceDrafts(ctx, tx, workspaceID, true); err != nil {
			return ref, err
		}
		if err = bumpWorkspaceAuthorization(ctx, tx, workspaceID); err != nil {
			return ref, err
		}
	}
	ref.Configured = false
	if err = tx.Commit(); err != nil {
		return ref, err
	}
	return ref, nil
}
func bumpWorkspaceAuthorization(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE workspaces SET authorization_revision=authorization_revision+1 WHERE id=$1`, id)
	return err
}

func AuthorizationRevision(ctx context.Context, q core.QueryDB, id string) (int64, error) {
	var revision int64
	err := q.QueryRowContext(ctx, `SELECT authorization_revision FROM workspaces WHERE id=$1`, id).Scan(&revision)
	return revision, err
}

func RequireConfirmedScope(ctx context.Context, tx *sql.Tx, id string) error {
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT lifecycle='active' AND scope_status='confirmed' AND canonical_config IS NOT NULL FROM workspaces WHERE id=$1 FOR SHARE`, id).Scan(&active); err != nil {
		return core.DBError(err)
	}
	if !active {
		return ErrScopeConfirmation
	}
	return nil
}

// LockScopeForRead stabilizes the Workspace configuration for lease admission
// and call reservation without taking an exclusive Workspace lock.
func LockScopeForRead(ctx context.Context, tx *sql.Tx, id string) (Workspace, error) {
	var workspaceID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR SHARE`, id).Scan(&workspaceID); err != nil {
		return Workspace{}, core.DBError(err)
	}
	w, proposalID, err := ReadCore(ctx, tx, workspaceID, false)
	if err != nil {
		return w, err
	}
	return FillWorkspace(ctx, tx, w, proposalID, false)
}
