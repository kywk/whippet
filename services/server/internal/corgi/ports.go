package corgi

import (
	"context"
	"database/sql"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

// AuthorCallbacks are supplied by assembly for the author policies and
// operations that run inside Corgi's assignment and result lifecycle.
type AuthorCallbacks interface {
	FreezeAssignment(agentgateway.Assignment, string, string) (any, error)
	AssignmentPolicy(context.Context, core.QueryDB, ActiveRun) (ToolPolicy, error)
	CompleteManaged(context.Context, Completion, string, func(*sql.Tx) (string, error), func(*sql.Tx) error) error
	BindExternal(context.Context, *sql.Tx, core.AgentToken, string, string, []byte) error
	ReadExternalClaim(context.Context, core.QueryDB, string, string) (ExternalClaim, error)
	LockExternalClaim(context.Context, *sql.Tx, core.AgentToken, string, string, string) (ExternalClaim, error)
	CheckExternalLive(context.Context, *sql.Tx, ExternalClaim) error
	CompleteExternal(context.Context, core.AgentToken, string, string, string, string, []byte) error
}

type RunCallbacks interface {
	LockAttempt(context.Context, *sql.Tx, string, string, string) (string, error)
	CompleteValidation(context.Context, Completion, string, func(*sql.Tx) ([]byte, error), func(*sql.Tx) (bool, error), func(*sql.Tx) error) error
	ProgressPlan(context.Context, string) error
}

type ActiveRun struct {
	ID, Kind, WorkspaceID, Status string
}

type ToolPolicy struct {
	AllowedTools    []string
	HasBudget       bool
	MaxToolCalls    int
	MaxOutputTokens int
}

type Completion struct {
	RunID, WorkspaceID, ManagerID, AttemptID string
	TestID                                   *string
}

type ExternalClaim struct {
	RunID, WorkspaceID, AttemptID, LeaseID, TokenID, State string
	AllowedTools                                           []string
	ExpiresAt, DeadlineAt                                  time.Time
	ContextRevision                                        int64
}
