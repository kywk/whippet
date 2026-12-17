// Package agentaccess owns agent sources, role routing and the route snapshot
// stored with each dispatched task. It never calls a model, Corgi or a Bridge.
package agentaccess

import (
	"encoding/json"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type Role string

const (
	RoleWorkspaceSetup Role = "workspace-setup"
	RoleQAAuthor       Role = "qa-author"
)

var Roles = []Role{RoleWorkspaceSetup, RoleQAAuthor}

func (r Role) Valid() bool { return r == RoleWorkspaceSetup || r == RoleQAAuthor }

type Kind string

const (
	KindDirect   Kind = "direct"
	KindExternal Kind = "external"
	KindCorgi    Kind = "corgi"
)

type Scope string

const (
	ScopeSite      Scope = "site"
	ScopeWorkspace Scope = "workspace"
)

type Stage string

var Stages = []Stage{"explore", "login_check", "script_trial", "module_trial", "usecase_integration", "repair", "validate", "release_run"}

func (s Stage) Valid() bool {
	for _, v := range Stages {
		if v == s {
			return true
		}
	}
	return false
}

type Execution string

const (
	ExecutionManaged   Execution = "managed"
	ExecutionDelegated Execution = "delegated"
)

type AssignmentState string

const (
	StateAssigned     AssignmentState = "assigned"
	StatePendingSetup AssignmentState = "pending_setup"
	StateUnassigned   AssignmentState = "unassigned"
)

// Actor is the already-authenticated caller. The service enforces the site
// level rules itself; the HTTP layer must set WorkspaceAdmin only after
// verifying management rights on the target workspace.
type Actor struct {
	ID             string
	Site           core.SiteRole
	WorkspaceAdmin bool
}

func (a Actor) superadmin() bool { return a.Site == core.SuperAdmin }
func (a Actor) siteAdmin() bool  { return a.Site == core.SuperAdmin || a.Site == core.SiteAdmin }

// SourceConfig is the non-secret, versioned part of a source. Secrets are only
// referenced through CredentialRef (a server-side id).
type SourceConfig struct {
	Endpoint      string          `json:"endpoint,omitempty"`
	Protocol      string          `json:"protocol,omitempty"` // responses | chat_completions
	Model         string          `json:"model,omitempty"`
	Engine        string          `json:"engine,omitempty"`
	CredentialRef string          `json:"credentialRef,omitempty"`
	Policy        json.RawMessage `json:"policy,omitempty"`
	Extra         json.RawMessage `json:"config,omitempty"`
}

type Source struct {
	ID               string       `json:"id"`
	Scope            Scope        `json:"scope"`
	OwnerWorkspaceID string       `json:"ownerWorkspaceId,omitempty"`
	Kind             Kind         `json:"kind"`
	Name             string       `json:"name"`
	Enabled          bool         `json:"enabled"`
	Roles            []Role       `json:"roles"` // site-level cap
	Revision         int64        `json:"revision"`
	Version          int          `json:"version"`
	Config           SourceConfig `json:"config"`
	CreatedBy        string       `json:"createdBy,omitempty"`
	UpdatedBy        string       `json:"updatedBy,omitempty"`
	UpdatedAt        time.Time    `json:"updatedAt"`
}

type CreateSourceInput struct {
	// WorkspaceID nil creates a site source (Superadmin). Otherwise a
	// workspace-private source (direct/external only).
	WorkspaceID *string
	Kind        Kind
	Name        string
	Enabled     bool
	Roles       []Role
	Config      SourceConfig
}

// UpdateSourceInput changes only the non-nil fields. Config produces a new
// immutable version; the other fields only bump the source revision.
type UpdateSourceInput struct {
	ExpectedRevision int64
	Name             *string
	Enabled          *bool
	Roles            []Role // nil keeps
	Config           *SourceConfig
}

type Policy struct {
	AllowedOrigins         []string `json:"allowedOrigins"`
	AllowWorkspaceDirect   bool     `json:"allowWorkspaceDirect"`
	AllowWorkspaceExternal bool     `json:"allowWorkspaceExternal"`
	Revision               int64    `json:"revision"`
}

type Grant struct {
	SourceID    string `json:"sourceId"`
	WorkspaceID string `json:"workspaceId"`
	Role        Role   `json:"role"`
}

type RoleDefault struct {
	Role     Role   `json:"role"`
	SourceID string `json:"sourceId"`
	Revision int64  `json:"revision"`
}

// AssignmentView is the effective state of one role in one workspace.
type AssignmentView struct {
	Role          Role            `json:"role"`
	State         AssignmentState `json:"state"`
	SourceID      string          `json:"sourceId,omitempty"`
	SourceVersion int             `json:"sourceVersion,omitempty"`
	SourceKind    Kind            `json:"sourceKind,omitempty"`
	SourceName    string          `json:"sourceName,omitempty"`
	// Usable is false when the assignment exists but the grant, role cap or
	// source state no longer permits routing; Reason is the error code.
	Usable bool   `json:"usable"`
	Reason string `json:"reason,omitempty"`
}

type Assignments struct {
	Revision    int64            `json:"revision"`
	Assignments []AssignmentView `json:"assignments"`
}

type AssignmentInput struct {
	Role     Role
	SourceID *string // nil clears the role
}

// RouteRequest asks for a snapshot inside the caller's task-acceptance tx.
type RouteRequest struct {
	WorkspaceID string
	Role        Role
	Stage       Stage
	// InstanceID selects delegated execution on that agent instance; empty
	// means managed execution.
	InstanceID string
}

// RouteSnapshot is stored once per run (agent_dispatches) and never rewritten.
type RouteSnapshot struct {
	WorkspaceID        string    `json:"workspaceId"`
	Role               Role      `json:"role"`
	Stage              Stage     `json:"stage,omitempty"`
	SourceID           string    `json:"sourceId"`
	SourceVersion      int       `json:"sourceVersion"`
	SourceKind         Kind      `json:"sourceKind"`
	AssignmentRevision int64     `json:"assignmentRevision"`
	Execution          Execution `json:"execution"`
	InstanceID         string    `json:"instanceId,omitempty"`
	PolicyID           string    `json:"policyId,omitempty"`
	PolicyRevision     int64     `json:"policyRevision,omitempty"`
}

type Dispatch struct {
	RunID          string        `json:"runId"`
	Route          RouteSnapshot `json:"route"`
	RequestDigest  string        `json:"requestDigest"`
	TransportState string        `json:"transportState"`
	CreatedAt      time.Time     `json:"createdAt"`
}
