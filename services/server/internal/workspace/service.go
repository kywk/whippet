package workspace

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
)

type Config struct {
	Secrets               *SecretVault
	CredentialTLS         bool
	WorkspaceLoginEnabled bool
	// AgentDefaults copies the usable site-wide role defaults inside the
	// workspace-creation transaction. Nil leaves every role unassigned.
	AgentDefaults AgentDefaults
}

// AgentDefaults is implemented by internal/agentaccess.
type AgentDefaults interface {
	CopyDefaults(ctx context.Context, tx *sql.Tx, workspaceID, actorID string) error
}

// Roles reads or locks access records on the transaction that owns the
// Workspace operation.
type Roles interface {
	LockActorSiteRole(context.Context, *sql.Tx, core.Actor) (core.SiteRole, error)
	RequireSiteManager(context.Context, *sql.Tx, core.Actor) error
	ReadSiteRole(context.Context, core.QueryDB, string) (core.SiteRole, error)
	ReadMemberRole(context.Context, core.QueryDB, string, string) (access.MemberRole, error)
}

type AuditAppender interface {
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

// RunAccess preserves the attempt lock and Corgi authority checks used by
// login completion and credential resolution.
type RunAccess interface {
	LockWorkspaceRunAttempt(ctx context.Context, tx *sql.Tx, manager, run, attempt string) (string, error)
	CheckWorkspaceCredentialAuthority(ctx context.Context, tx *sql.Tx, run, attempt, manager string) error
	EnqueueWorkspaceLogin(ctx context.Context, tx *sql.Tx, request LoginRun) error
}

type DraftRefresher interface {
	RefreshWorkspaceDrafts(ctx context.Context, tx *sql.Tx, workspaceID string, secrets bool) error
}

// WorkStore stops work owned by Run, author, browser and plan within the
// transaction changing the Workspace's archive status or authorization.
type WorkStore interface {
	CancelWorkspaceWork(ctx context.Context, tx *sql.Tx, id string, cancelActive bool) error
	StopWorkspaceFollowups(ctx context.Context, tx *sql.Tx, id string) error
	CancelRoleRuns(ctx context.Context, tx *sql.Tx, workspace, role string) error
	CancelScopedRuns(ctx context.Context, tx *sql.Tx, workspace, except string, proposalID *string) error
	CancelAccountConsumers(ctx context.Context, tx *sql.Tx, workspace, account, target string, includeVerification bool) error
	CancelProposalLoginRuns(ctx context.Context, tx *sql.Tx, workspace, proposalID, account string) error
}

type store struct {
	db *sql.DB
}

type Service struct {
	store  store
	config Config
	roles  Roles
	audit  AuditAppender
	runs   RunAccess
	drafts DraftRefresher
	work   WorkStore
}

func NewService(db *sql.DB, config Config, roles Roles, audits AuditAppender, runs RunAccess, drafts DraftRefresher, work WorkStore) *Service {
	return &Service{store: store{db: db}, config: config, roles: roles, audit: audits, runs: runs, drafts: drafts, work: work}
}

func (s *Service) CredentialTransportProtected() bool { return s.config.CredentialTLS }
func (s *Service) SecretVault() *SecretVault          { return s.config.Secrets }
