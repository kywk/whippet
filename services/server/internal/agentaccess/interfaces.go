package agentaccess

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Router is what task acceptance (AA-02 and later) uses. Both methods run on
// the caller's transaction so the snapshot commits with the Run.
//
// ResolveRoute locks the workspace row FOR SHARE; assignment and grant changes
// lock it FOR UPDATE, so a concurrent reassignment or revocation either
// finishes before the snapshot or waits until the Run is committed.
type Router interface {
	ResolveRoute(ctx context.Context, tx *sql.Tx, req RouteRequest) (RouteSnapshot, error)
	// RecordDispatch stores the snapshot for runID. The same digest returns the
	// existing record; a different digest is idempotency_conflict.
	RecordDispatch(ctx context.Context, tx *sql.Tx, runID string, route RouteSnapshot, requestDigest string) (Dispatch, error)
	ReadDispatch(ctx context.Context, q interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}, runID string) (Dispatch, error)
}

// Admin is what the management HTTP layer (AA-03) uses.
type Admin interface {
	CreateSource(ctx context.Context, actor Actor, in CreateSourceInput) (Source, error)
	UpdateSource(ctx context.Context, actor Actor, id string, in UpdateSourceInput) (Source, error)
	GetSource(ctx context.Context, id string) (Source, error)
	// ListSources with workspaceID nil lists site sources (site admins);
	// otherwise the sources visible to that workspace.
	ListSources(ctx context.Context, workspaceID *string) ([]Source, error)

	GetPolicy(ctx context.Context) (Policy, error)
	UpdatePolicy(ctx context.Context, actor Actor, expectedRevision int64, in Policy) (Policy, error)

	// SetGrants replaces the roles a site source may serve in one workspace.
	// Removal takes effect on the next route resolution.
	SetGrants(ctx context.Context, actor Actor, sourceID, workspaceID string, roles []Role) error
	ListGrants(ctx context.Context, sourceID string) ([]Grant, error)

	ListRoleDefaults(ctx context.Context) ([]RoleDefault, error)
	// SetRoleDefault with sourceID nil clears the default. Never retroactive.
	SetRoleDefault(ctx context.Context, actor Actor, role Role, sourceID *string) error

	// ApplyPolicy writes policy flags, defaults and grants in one transaction.
	ApplyPolicy(ctx context.Context, actor Actor, expectedRevision int64, in PolicyBundle) (Policy, error)

	// WithReceipt is the idempotency wrapper for side-effecting commands.
	WithReceipt(ctx context.Context, sc ReceiptScope, body []byte, fn func(tx *sql.Tx) (json.RawMessage, error)) (Receipt, error)

	RecordHealth(ctx context.Context, actor Actor, sourceID, status string, checks []ProbeCheck, reason, traceID string) (SourceHealth, error)
	ReadHealth(ctx context.Context, sourceID string) (SourceHealth, error)

	GetAssignments(ctx context.Context, workspaceID string) (Assignments, error)
	// SetAssignments applies all inputs atomically; stale expectedRevision is
	// revision_conflict (409). Returns the new view.
	SetAssignments(ctx context.Context, actor Actor, workspaceID string, expectedRevision int64, in []AssignmentInput) (Assignments, error)
}

// WorkspaceDefaults is called by workspace creation inside its transaction.
type WorkspaceDefaults interface {
	CopyDefaults(ctx context.Context, tx *sql.Tx, workspaceID, actorID string) error
}
