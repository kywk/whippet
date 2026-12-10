package access

import (
	"context"
	"database/sql"
	"strings"

	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
)

type auditAppender interface {
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

type workspaceLocker interface {
	RequireActiveWorkspace(context.Context, *sql.Tx, string) error
	LockWorkspaceForTokenRevocation(context.Context, *sql.Tx, string) error
}

type tokenRevocations interface {
	RevokeTokenBrowserLeases(context.Context, *sql.Tx, string, string) error
	RevokeExternalClaims(context.Context, *sql.Tx, string) error
}

type Service struct {
	store       store
	workspaces  workspaceLocker
	revocations tokenRevocations
	audit       auditAppender
}

func NewService(db *sql.DB, workspaces workspaceLocker, revocations tokenRevocations, audits auditAppender) *Service {
	return &Service{store: store{db: db}, workspaces: workspaces, revocations: revocations, audit: audits}
}

func (s *Service) PlatformUser(ctx context.Context, id string) (core.PlatformUser, error) {
	return s.store.platformUser(ctx, id)
}

func (s *Service) PlatformUsers(ctx context.Context, search string) ([]core.PlatformUser, error) {
	users, err := readPlatformUsers(ctx, s.store.db, false)
	if err != nil || search == "" {
		return users, err
	}
	search = strings.ToLower(search)
	matched := users[:0]
	for _, user := range users {
		if strings.Contains(strings.ToLower(user.Name), search) || strings.Contains(strings.ToLower(user.ID), search) {
			matched = append(matched, user)
		}
	}
	return matched, nil
}

func (s *Service) WorkspaceMembers(ctx context.Context, workspaceID string) ([]WorkspaceMember, error) {
	return s.store.workspaceMembers(ctx, workspaceID)
}

func (s *Service) MemberRole(ctx context.Context, workspaceID, userID string) (MemberRole, error) {
	return s.store.ReadMemberRole(ctx, s.store.db, workspaceID, userID)
}

func (s *Service) ResolveWorkspace(ctx context.Context, kind, id string) (string, bool, error) {
	return s.store.resolveWorkspace(ctx, kind, id)
}

func (s *Service) AppendManagementAudit(ctx context.Context, entry audit.Entry, outcome string, code *string) error {
	return s.audit.Append(ctx, s.store.db, entry, outcome, code)
}

func (s *Service) SetSiteRole(ctx context.Context, actor core.Actor, id string, role core.SiteRole) (core.PlatformUser, error) {
	if role != core.SuperAdmin && role != core.SiteAdmin && role != core.NoSiteRole {
		return core.PlatformUser{}, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return core.PlatformUser{}, err
	}
	defer tx.Rollback()

	// The directory is fixed and small. Lock it in ID order so concurrent
	// edits see the current actor role and cannot remove the last Super Admin.
	users, err := readPlatformUsers(ctx, tx, true)
	if err != nil {
		return core.PlatformUser{}, err
	}
	var current core.PlatformUser
	actorRole, supers := core.NoSiteRole, 0
	for _, user := range users {
		if user.ID == id {
			current = user
		}
		if user.ID == actor.User.ID {
			actorRole = user.Role
		}
		if user.Role == core.SuperAdmin {
			supers++
		}
	}
	if actor.Bootstrap {
		actorRole = core.SuperAdmin
	}
	if actorRole != core.SuperAdmin {
		return core.PlatformUser{}, core.ErrForbidden
	}
	if current.ID == "" {
		return core.PlatformUser{}, core.ErrNotFound
	}
	if supers == 1 && current.Role == core.SuperAdmin && role != core.SuperAdmin {
		return core.PlatformUser{}, ErrLastSuper
	}
	if err := s.store.saveSiteRole(ctx, tx, id, role); err != nil {
		return core.PlatformUser{}, err
	}
	if current.Role != role {
		if err := s.audit.Append(ctx, tx, audit.ForActor(actor, "set_site_role", "user", id, nil), "succeeded", nil); err != nil {
			return core.PlatformUser{}, err
		}
	}
	return PresentUser(id, current.Name, role), tx.Commit()
}

func (roles RoleStore) RequireSuperAdmin(ctx context.Context, tx *sql.Tx, actor core.Actor) error {
	role, err := roles.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return err
	}
	if role != core.SuperAdmin {
		return core.ErrForbidden
	}
	return nil
}

func (roles RoleStore) RequireSiteManager(ctx context.Context, tx *sql.Tx, actor core.Actor) error {
	role, err := roles.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return err
	}
	if !IsSiteAdmin(role) {
		return core.ErrForbidden
	}
	return nil
}

func (s *Service) SetWorkspaceMember(ctx context.Context, actor core.Actor, workspaceID, userID string, role MemberRole) (WorkspaceMember, error) {
	if role != WorkspaceAdmin && role != WorkspaceQA && role != NoMemberRole {
		return WorkspaceMember{}, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkspaceMember{}, err
	}
	defer tx.Rollback()
	actorRole, err := s.store.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return WorkspaceMember{}, err
	}
	// A workspace-row lock covers additions as well as edits and removals.
	workspaceID, err = s.store.lockMembershipWorkspace(ctx, tx, workspaceID)
	if err != nil {
		return WorkspaceMember{}, err
	}
	if !IsSiteAdmin(actorRole) {
		actorMember, err := s.store.ReadMemberRole(ctx, tx, workspaceID, actor.User.ID)
		if err != nil {
			return WorkspaceMember{}, err
		}
		current, err := s.store.ReadMemberRole(ctx, tx, workspaceID, userID)
		if err != nil {
			return WorkspaceMember{}, err
		}
		if actorMember != WorkspaceAdmin || role == WorkspaceAdmin || current == WorkspaceAdmin {
			return WorkspaceMember{}, core.ErrForbidden
		}
	}
	name, err := s.store.userName(ctx, tx, userID)
	if err != nil {
		return WorkspaceMember{}, err
	}
	member := WorkspaceMember{ID: userID, Name: name, Role: role}
	changed, err := s.store.saveMembership(ctx, tx, workspaceID, userID, role)
	if err != nil {
		return WorkspaceMember{}, err
	}
	if changed > 0 {
		if err := s.audit.Append(ctx, tx, audit.ForActor(actor, "set_workspace_member", "user", userID, &workspaceID), "succeeded", nil); err != nil {
			return WorkspaceMember{}, err
		}
	}
	return member, tx.Commit()
}
