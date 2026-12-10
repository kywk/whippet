package server

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/browser"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

// Keep the transport and the remaining Server domains on the same DTOs while
// their service wiring is extracted.
type (
	WorkspaceService           = workspace.Service
	Workspace                  = workspace.Workspace
	WorkspaceConfig            = workspace.WorkspaceConfig
	WorkspaceContext           = workspace.WorkspaceContext
	WorkspaceConversation      = workspace.WorkspaceConversation
	WorkspaceInterviewProposal = workspace.WorkspaceInterviewProposal
	WorkspaceOrigin            = workspace.WorkspaceOrigin
	WorkspacePatch             = workspace.WorkspacePatch
	WorkspaceProposal          = workspace.WorkspaceProposal
	WorkspaceRole              = workspace.WorkspaceRole
	WorkspaceSettings          = workspace.WorkspaceSettings
	WorkspaceSite              = workspace.WorkspaceSite
	WorkspaceCapabilities      = workspace.WorkspaceCapabilities
	Capability                 = workspace.Capability
	RoleRef                    = workspace.RoleRef
	Message                    = workspace.Message

	TestAccount             = workspace.TestAccount
	TestScope               = workspace.TestScope
	SiteReadiness           = workspace.SiteReadiness
	SiteLogin               = workspace.SiteLogin
	FormSelectors           = workspace.FormSelectors
	SuccessCheck            = workspace.SuccessCheck
	LoginBinding            = workspace.LoginBinding
	LoginVerification       = workspace.LoginVerification
	AccountDescriptor       = workspace.AccountDescriptor
	AccountSiteDescriptor   = workspace.AccountSiteDescriptor
	AccountCredentialStatus = workspace.AccountCredentialStatus

	SecretVault                 = workspace.SecretVault
	CredentialRequest           = workspace.CredentialRequest
	CredentialResolution        = workspace.CredentialResolution
	AccountCredentialRequest    = workspace.AccountCredentialRequest
	AccountCredentialResolution = workspace.AccountCredentialResolution
	credentialValues            = workspace.CredentialValues
	workspaceLoginRequest       = workspace.WorkspaceLoginRequest
	testAccountPatch            = workspace.TestAccountPatch
	loginPrecondition           = workspace.LoginPrecondition

	workspaceArchiveStatus = workspace.ArchiveStatus
	workspaceManagement    = workspace.Management
	workspaceSummary       = workspace.Summary
	managedWorkspace       = workspace.ManagedWorkspace
	workspaceArchiveImpact = workspace.ArchiveImpact
)

const (
	workspaceActive                = workspace.Active
	workspaceArchiving             = workspace.Archiving
	workspaceArchived              = workspace.Archived
	workspaceLoginVerificationKind = workspace.WorkspaceLoginVerificationKind
	testScopeUnknown               = workspace.TestScopeUnknown
	testScopeBoth                  = workspace.TestScopeBoth
	testScopeGuest                 = workspace.TestScopeGuest
	testScopeAuthenticated         = workspace.TestScopeAuthenticated
	browserLoginAccountTool        = core.BrowserLoginAccountTool
)

var (
	ErrScopeConfirmation        = workspace.ErrScopeConfirmation
	ErrCredentialUnavailable    = workspace.ErrCredentialUnavailable
	ErrSecretsUnavailable       = workspace.ErrSecretsUnavailable
	ErrSecurityUnavailable      = workspace.ErrSecurityUnavailable
	ErrProposalRequired         = workspace.ErrProposalRequired
	ErrWorkspaceSetupIncomplete = workspace.ErrWorkspaceSetupIncomplete
	errWorkspaceArchiving       = workspace.ErrArchiving
	errWorkspaceArchived        = workspace.ErrArchived
	errManagementRevision       = workspace.ErrManagementRevision
)

func NewSecretVault(encoded string) (*SecretVault, error) {
	return workspace.NewSecretVault(encoded)
}

func jsonText(value any) string { return core.JSONText(value) }

func (p *Postgres) WithWorkspace(config workspace.Config) *Postgres {
	p.WorkspaceService = workspace.NewService(p.DB, config, p.accessRoles, p.accessAudits, p, p, workspaceWorkStore{browser: browser.LifecycleStore{}, plans: p})
	return p
}

func (p *Postgres) LockWorkspaceRunAttempt(ctx context.Context, tx *sql.Tx, manager, run, attempt string) (string, error) {
	return lockAttempt(ctx, tx, manager, run, attempt)
}

func (p *Postgres) CheckWorkspaceCredentialAuthority(ctx context.Context, tx *sql.Tx, run, attempt, manager string) error {
	return p.gatewayCredentialAllowed(ctx, tx, run, attempt, manager)
}
