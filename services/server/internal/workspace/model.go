package workspace

import (
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

type Workspace struct {
	loginState      workspaceLoginState
	accountBindings []LoginBinding
	ID              string `json:"id"`
	Name            string `json:"name"`
	WorkspaceSettings
	Management            Management         `json:"management"`
	Lifecycle             string             `json:"lifecycle"`
	AuthorizationRevision int64              `json:"authorizationRevision"`
	ScopeStatus           string             `json:"scopeStatus"`
	Settings              *WorkspaceConfig   `json:"settings"`
	SiteReadiness         []SiteReadiness    `json:"siteReadiness"`
	ConversationID        string             `json:"conversationId"`
	ActiveRunID           *string            `json:"activeRunId"`
	CurrentProposal       *WorkspaceProposal `json:"currentProposal"`
	Roles                 []RoleRef          `json:"roles"`
	SecretsAvailable      bool               `json:"secretsAvailable"`

	Capabilities WorkspaceCapabilities      `json:"capabilities"`
	Permissions  *core.WorkspacePermissions `json:"permissions,omitempty"`
}

type Message struct {
	ID              string    `json:"id"`
	Role            string    `json:"role"`
	Content         string    `json:"content"`
	CreatedAt       time.Time `json:"createdAt"`
	RunID           *string   `json:"runId,omitempty"`
	BaseRevision    *int      `json:"baseRevision,omitempty"`
	BaseScript      *string   `json:"baseScript,omitempty"`
	AppliedRevision *int      `json:"appliedRevision,omitempty"`
	ProposedScript  *string   `json:"proposedScript,omitempty"`
	ValidationRunID *string   `json:"validationRunId,omitempty"`
	NewTestNeeded   bool      `json:"newTestNeeded,omitempty"`
	// Notices are the platform sentences inside Content, in order.
	Notices notice.List `json:"notices,omitempty"`
}
