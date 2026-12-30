//go:build integration

package assembly

import (
	"context"
	"errors"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// browserRoleLease opens a ready browser session for a role whose synthetic
// credentials are saved, checks who may read them, and returns a function that
// asks again as the rightful Manager.
func browserRoleLease(t *testing.T, p *services, ctx context.Context, workspaceID, role string) func() error {
	t.Helper()
	const manager = "m7-test"
	token, _, err := p.AccessService.CreateAgentToken(ctx, workspaceID, "role browser")
	if err != nil {
		t.Fatal(err)
	}
	w, err := p.WorkspaceService.Workspace(ctx, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	session, lease, epoch := core.NewID(), core.NewID(), core.NewID()
	if _, err = p.DB.ExecContext(ctx, `INSERT INTO agent_browser_leases(session_id,lease_id,request_id,token_id,workspace_id,manager_id,manager_epoch,
 registry_version,registry_sha256,workspace_context,authorization_revision,state,deadline_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,'1',repeat('a',64),$8,$9,'ready',now()+interval '30 minutes')`, session, lease, core.NewID(), token.ID, workspaceID, manager, epoch,
		core.JSONText(workspacedomain.ScopeContext(w)), w.AuthorizationRevision); err != nil {
		t.Fatal(err)
	}
	resolve := func(manager, epoch, session, lease, role string) error {
		got, err := p.BrowserService.ResolveBrowserSessionCredentials(ctx, manager, epoch, session, lease, role)
		if err != nil && (got.Username != "" || got.Password != "") {
			t.Fatal("a refused request still returned credentials")
		}
		if err == nil && (got.Password != "synthetic-m9-password" || got.RoleID != role || got.SessionID != session || got.WorkspaceID != workspaceID || got.LoginOrigin == "") {
			t.Fatal("resolved another binding")
		}
		return err
	}
	current := func() error { return resolve(manager, epoch, session, lease, role) }
	if err = current(); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"another Manager":    resolve("other-manager", epoch, session, lease, role),
		"another connection": resolve(manager, core.NewID(), session, lease, role),
		"another role":       resolve(manager, epoch, session, lease, core.NewID()),
	} {
		if !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if resolve(manager, epoch, session, core.NewID(), role) == nil || resolve(manager, epoch, "not-an-id", lease, role) != core.ErrInvalid {
		t.Error("wrong lease or malformed session accepted")
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE agent_browser_leases SET deadline_at=now()-interval '1 second' WHERE session_id=$1`, session); err != nil {
		t.Fatal(err)
	}
	if err = current(); !errors.Is(err, workspacedomain.ErrCredentialUnavailable) {
		t.Error("expired lease still resolves", err)
	}
	if _, err = p.DB.ExecContext(ctx, `UPDATE agent_browser_leases SET deadline_at=now()+interval '30 minutes' WHERE session_id=$1`, session); err != nil {
		t.Fatal(err)
	}

	items, err := p.BrowserService.BrowserSessions(ctx, workspaceID, manager, epoch)
	if err != nil || len(items) != 1 || items[0].SessionID != session || items[0].State != "ready" {
		t.Fatalf("%+v %v", items, err)
	}
	if target, err := p.BrowserService.BrowserSessionLiveTarget(ctx, session, lease); err != nil || target.WorkspaceID != workspaceID {
		t.Fatalf("%+v %v", target, err)
	}
	if items, err = p.BrowserService.BrowserSessions(ctx, workspaceID, manager, core.NewID()); err != nil || len(items) != 0 {
		t.Fatalf("listed another connection's session: %+v %v", items, err)
	}
	if _, err = p.BrowserService.BrowserSessions(ctx, core.NewID(), manager, epoch); !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
	// A lease opened for other settings can be neither listed nor watched.
	setBackground := func(from, to string) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET canonical_config=replace(canonical_config::text,$2,$3)::jsonb WHERE id=$1`, workspaceID, from, to); err != nil {
			t.Fatal(err)
		}
	}
	setBackground("M9 new confirmed background", "changed")
	if items, err = p.BrowserService.BrowserSessions(ctx, workspaceID, manager, epoch); err != nil || len(items) != 0 {
		t.Fatalf("listed a lease with outdated settings: %+v %v", items, err)
	}
	if _, err = p.BrowserService.BrowserSessionLiveTarget(ctx, session, lease); !errors.Is(err, core.ErrNotFound) {
		t.Fatal("watched a lease with outdated settings", err)
	}
	setBackground("changed", "M9 new confirmed background")
	return current
}
