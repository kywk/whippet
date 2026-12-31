package access

import (
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

const (
	DevelopmentAdmin          = "dev-admin"
	DevelopmentWorkspaceAdmin = "dev-workspace-admin"
	DevelopmentQA             = "dev-qa"
)

var ErrLastSuper = notice.Wrap(core.ErrConflict, notice.LastSuperAdminConflict)

type MemberRole string

const (
	WorkspaceAdmin MemberRole = "workspace_admin"
	WorkspaceQA    MemberRole = "qa"
	NoMemberRole   MemberRole = "none"
)

func IsSiteAdmin(role core.SiteRole) bool { return role == core.SuperAdmin || role == core.SiteAdmin }

func PresentUser(id, name string, role core.SiteRole) core.PlatformUser {
	return core.PlatformUser{
		ID: id, Name: name, Role: role,
		Permissions: core.SitePermissions{
			CreateWorkspace: IsSiteAdmin(role), ManageUsers: IsSiteAdmin(role), ManageSiteWorkspaces: IsSiteAdmin(role),
			ManageSuperAdmins: role == core.SuperAdmin, ManageSiteRoles: role == core.SuperAdmin, ManageExecutionNodes: role == core.SuperAdmin,
		},
	}
}

func PermissionsForWorkspace(site core.SiteRole, member MemberRole) core.WorkspacePermissions {
	manageWorkspace := IsSiteAdmin(site) || member == WorkspaceAdmin
	return core.WorkspacePermissions{
		ManageTests:    manageWorkspace || member == WorkspaceQA,
		ManageSettings: manageWorkspace, ManageMembers: manageWorkspace,
		ManageWorkspaceAdmins: IsSiteAdmin(site), ManageAgentTokens: site == core.SuperAdmin,
	}
}

func AllowsWorkspace(p core.WorkspacePermissions, operation core.WorkspaceAccess) bool {
	switch operation {
	case core.UseTests:
		return p.ManageTests
	case core.ManageSettings:
		return p.ManageSettings
	case core.ManageMembers:
		return p.ManageMembers
	case core.ManageAgentTokens:
		return p.ManageAgentTokens
	default:
		return false
	}
}

type WorkspaceMember struct {
	ID   string     `json:"id"`
	Name string     `json:"name"`
	Role MemberRole `json:"role"`
}
