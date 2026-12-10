package workspace

import (
	"context"
	"database/sql"
	"github.com/whippet/whippet/services/server/internal/core"

	"github.com/whippet/whippet/services/server/internal/access"
)

type workspaceListItem struct {
	workspace      Workspace
	proposalID     *string
	membershipRole access.MemberRole
}

func (s *Service) Workspaces(ctx context.Context) ([]Workspace, error) {
	return s.listWorkspaces(ctx, nil)
}

func (s *Service) MemberWorkspaces(ctx context.Context, userID string) ([]Workspace, error) {
	return s.listWorkspaces(ctx, &userID)
}

func (s *Service) listWorkspaces(ctx context.Context, userID *string) ([]Workspace, error) {
	// Membership, settings, and the referenced rows must come from one snapshot.
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items, err := listWorkspaceCores(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := loadWorkspaceListProposals(ctx, tx, items); err != nil {
		return nil, err
	}
	if err := loadWorkspaceListRoles(ctx, tx, items); err != nil {
		return nil, err
	}
	credentials, err := loadWorkspaceListCredentials(ctx, tx, items)
	if err != nil {
		return nil, err
	}
	for i := range items {
		w := &items[i].workspace
		if err := populateWorkspaceLogin(ctx, tx, w, credentials); err != nil {
			return nil, err
		}
		if w.CurrentProposal != nil {
			if err := populateProposalLogin(ctx, tx, w.CurrentProposal, credentials); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	workspaces := make([]Workspace, 0, len(items))
	for _, item := range items {
		workspace := item.workspace
		setWorkspaceAvailability(&workspace, s.config.Secrets != nil, s.config.CredentialTLS)
		if userID != nil {
			workspace = Present(workspace, access.PermissionsForWorkspace(core.NoSiteRole, item.membershipRole))
		}
		workspaces = append(workspaces, workspace)
	}
	return workspaces, nil
}
