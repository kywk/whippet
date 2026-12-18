//go:build integration

package assembly

import (
	"context"
	"testing"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// Workspace creation copies the usable site default in its own transaction,
// writes no implicit member, and leaves an unauthorised role pending.
func TestCreateWorkspaceCopiesAgentDefaultsWithoutImplicitMembers(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	svc := agentaccess.NewService(p.DB)
	super := agentaccess.Actor{ID: "fixture-super", Site: core.SuperAdmin}
	src, err := svc.CreateSource(ctx, super, agentaccess.CreateSourceInput{Kind: agentaccess.KindExternal, Name: "fx-qa", Enabled: true, Roles: []agentaccess.Role{agentaccess.RoleQAAuthor}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetRoleDefault(ctx, super, agentaccess.RoleQAAuthor, &src.ID); err != nil {
		t.Fatal(err)
	}
	w, err := p.WorkspaceService.CreateWorkspace(ctx, "defaults fixture")
	if err != nil {
		t.Fatal(err)
	}
	var members int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM workspace_memberships WHERE workspace_id=$1`, w.ID).Scan(&members); err != nil || members != 0 {
		t.Fatalf("implicit members: %d %v", members, err)
	}
	v, err := svc.GetAssignments(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The new workspace holds no grant yet, so the default is pending, not copied.
	if got := v.Assignments[1]; got.State != agentaccess.StatePendingSetup || got.SourceID != "" {
		t.Fatalf("unauthorised default must be pending_setup: %+v", got)
	}
	_ = context.Background
}
