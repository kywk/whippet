package admin

import "time"

// Session represents the authenticated admin actor, role assignments, and visible workspaces.
type Session struct {
	Actor       Actor              `json:"actor"`
	Assignments []RoleAssignment   `json:"assignments"`
	Workspaces  []SessionWorkspace `json:"workspaces,omitempty"`
}

// Actor identifies an authenticated admin actor.
type Actor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Role string `json:"role,omitempty"`
}

// RoleAssignment describes an effective role binding on an admin session.
type RoleAssignment struct {
	ID          string         `json:"id"`
	Role        string         `json:"role"`
	Scope       map[string]any `json:"scope,omitempty"`
	Permissions []string       `json:"permissions,omitempty"`
	Revision    int            `json:"revision,omitempty"`
	Actions     []string       `json:"actions,omitempty"`
}

// SessionWorkspace lists a workspace and its project IDs visible to the session.
type SessionWorkspace struct {
	ID         string   `json:"id"`
	ProjectIDs []string `json:"project_ids,omitempty"`
}

// Consumer represents a registered OAuth consumer binding under a Project.
type Consumer struct {
	AccessClient string     `json:"accessClient,omitempty"`
	ConsumerID   string     `json:"consumer_id"`
	WorkspaceID  string     `json:"workspace_id,omitempty"`
	ProjectID    string     `json:"project_id,omitempty"`
	Issuer       string     `json:"issuer,omitempty"`
	ClientID     string     `json:"client_id,omitempty"`
	Enabled      bool       `json:"enabled"`
	Actions      []string   `json:"actions"`
	Targets      []string   `json:"targets"`
	UpdatedAt    *time.Time `json:"updated_at,omitempty"`
}

// PutConsumerRequest replaces a consumer's authorization binding.
// Issuer and ClientID are required.
type PutConsumerRequest struct {
	AccessClient string   `json:"accessClient,omitempty"`
	Issuer       string   `json:"issuer,omitempty"`
	ClientID     string   `json:"client_id,omitempty"`
	Enabled      bool     `json:"enabled"`
	Actions      []string `json:"actions"`
	Targets      []string `json:"targets"`
}

type Grant struct {
	ProjectID        string   `json:"projectId"`
	Enabled          bool     `json:"enabled"`
	Actions          []string `json:"actions"`
	Targets          []string `json:"targets"`
	CreateSubproject bool     `json:"createSubproject"`
}

type Key struct {
	AccessClient    string     `json:"accessClient,omitempty"`
	ID              string     `json:"id"`
	WorkspaceID     string     `json:"workspaceId"`
	LineageID       string     `json:"lineageId"`
	MaskedKey       string     `json:"maskedKey"`
	Status          string     `json:"status"`
	Name            string     `json:"name"`
	Environment     string     `json:"environment"`
	Owner           string     `json:"owner"`
	OwningTeam      string     `json:"owningTeam"`
	Description     string     `json:"description,omitempty"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	Grants          []Grant    `json:"grants"`
	Revision        int64      `json:"revision"`
	CreatedAt       time.Time  `json:"createdAt"`
	LastUsedAt      *time.Time `json:"lastUsedAt,omitempty"`
	RevokedAt       *time.Time `json:"revokedAt,omitempty"`
	RevokeAfter     *time.Time `json:"revokeAfter,omitempty"`
	SupersedesKeyID *string    `json:"supersedesKeyId,omitempty"`
	SuspendedReason *string    `json:"suspendedReason,omitempty"`
	HandoverState   string     `json:"handoverState,omitempty"`
	RateLimitRPS    int        `json:"rateLimitRps,omitempty"`
	MaxConcurrency  int        `json:"maxConcurrency,omitempty"`
}

type IssuedKey struct {
	Key      Key    `json:"key"`
	Token    string `json:"token"`
	Revision int64  `json:"revision"`
}

type CreateKeyRequest struct {
	AccessClient      string     `json:"accessClient,omitempty"`
	Name              string     `json:"name"`
	Environment       string     `json:"environment"`
	Owner             string     `json:"owner"`
	OwningTeam        string     `json:"owningTeam"`
	Description       string     `json:"description,omitempty"`
	ExpiresAt         *time.Time `json:"expiresAt,omitempty"`
	Grants            []Grant    `json:"grants"`
	Revision          int64      `json:"revision"`
	RateLimitRPS      *int       `json:"rateLimitRps,omitempty"`
	MaxConcurrency    *int       `json:"maxConcurrency,omitempty"`
	ReplacesLineageID string     `json:"replacesLineageId,omitempty"`
}

// UpdateKeyRequest preserves grants when nil. A non-nil slice replaces all grants.
type UpdateKeyRequest struct {
	Name           *string    `json:"name,omitempty"`
	Owner          *string    `json:"owner,omitempty"`
	OwningTeam     *string    `json:"owningTeam,omitempty"`
	Description    *string    `json:"description,omitempty"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
	Grants         *[]Grant   `json:"grants,omitempty"`
	Revision       int64      `json:"revision"`
	RateLimitRPS   *int       `json:"rateLimitRps,omitempty"`
	MaxConcurrency *int       `json:"maxConcurrency,omitempty"`
}

type RotateKeyRequest struct {
	Revision    int64      `json:"revision"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	OverlapDays *int       `json:"overlapDays,omitempty"`
}

type ClaimKeyRequest struct {
	Revision   int64  `json:"revision"`
	OwningTeam string `json:"owningTeam,omitempty"`
}

type ActionRequest struct {
	Revision int64  `json:"revision"`
	Reason   string `json:"reason,omitempty"`
	Note     string `json:"note,omitempty"`
}

type KeyRequest struct {
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspaceId"`
	KeyID            *string    `json:"keyId"`
	Status           string     `json:"status"`
	RequestedBy      string     `json:"requestedBy"`
	DecidedBy        *string    `json:"decidedBy,omitempty"`
	DecidedAt        *time.Time `json:"decidedAt,omitempty"`
	Reason           *string    `json:"reason,omitempty"`
	RequestExpiresAt *time.Time `json:"requestExpiresAt,omitempty"`
	CreateKeyRequest
}

type Availability struct {
	Revision  int64  `json:"revision"`
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	Alias     string `json:"alias,omitempty"`
	Kind      string `json:"kind,omitempty"`
}

type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
	Revision   int64  `json:"revision"`
}
type ListKeyRequestsQuery struct{ Status, ProjectID, Cursor string }
