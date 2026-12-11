//go:build integration

package assembly

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestEngineAcknowledgedRunSkipsBundleReplay(t *testing.T) {
	p, ctx, item, editing, stage := m10PlanFixture(t)
	config := workspacedomain.WorkspaceConfig{Name: "scope", TimeoutMS: 60000, Targets: []workspacedomain.WorkspaceOrigin{{Name: "target", Origin: "https://example.test"}}}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',canonical_config=$2,authorization_revision=1 WHERE id=$1`, item.WorkspaceID, core.JSONText(config)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.TestcaseService.DiscardEditingSession(ctx, item.ID, editing.ID, editing.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	editing, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []plandomain.PlanStageInput{stage})
	if err != nil {
		t.Fatal(err)
	}
	plan, err = p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil || plan.ValidationRunID == nil {
		t.Fatal("confirm bundled validation", err)
	}
	peer := &recordPeer{}
	engine := newFixtureEngine(p, slog.Default())
	session, err := engine.AttachAuthenticatedManager(node.WithPrincipal(ctx, node.Principal{DeploymentToken: true}), "manager-test", peer, core.ManagerHello{Capacity: 1, GatewayAuthor: true}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	testHeartbeat(t, engine, session, nil)
	if _, err := claimFixtureAssignment(ctx, p, "manager-test", 1); err != nil {
		t.Fatal(err)
	}
	if err := engine.Tick(ctx); err != nil || len(peer.messages) != 1 || peer.messages[0].RunID != *plan.ValidationRunID {
		t.Fatalf("dispatch bundled validation: %d frames, %v", len(peer.messages), err)
	}
	frame := peer.messages[0]
	active := []core.ActiveAttempt{{RunID: frame.RunID, AttemptID: frame.AttemptID}}
	testHeartbeat(t, engine, session, active) // The Manager journal recovers the lost ACK.
	// Make the fixture's immutable dispatch bundle unreadable after receipt.
	// State reconciliation and cancellation still have the original attempt.
	if _, err := p.DB.ExecContext(ctx, `ALTER TABLE runs DISABLE TRIGGER immutable_run_bundle`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE runs SET bundle_hash=repeat('0',64) WHERE id=$1`, frame.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `ALTER TABLE runs ENABLE TRIGGER immutable_run_bundle`); err != nil {
		t.Fatal(err)
	}
	if err := engine.Tick(ctx); err != nil || len(peer.messages) != 1 {
		t.Fatalf("acknowledged attempt reloaded its bundle: %d frames, %v", len(peer.messages), err)
	}
	testHeartbeat(t, engine, session, active)
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET scope_status='revoking',authorization_revision=2 WHERE id=$1`, item.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	if err := engine.Tick(ctx); err != nil || len(peer.messages) != 2 || peer.messages[1].Type != "cancel" || peer.messages[1].AttemptID != frame.AttemptID {
		t.Fatalf("scope revocation did not cancel the original attempt: %d frames, %v", len(peer.messages), err)
	}
}

func TestManagerHeartbeatLeavesUnrelatedRunningPlanForRecovery(t *testing.T) {
	p, ctx, item, editing, stage := m10PlanFixture(t)
	engine := newFixtureEngine(p, slog.Default())
	session, err := engine.Attach(ctx, "manager-test", 1, &recordPeer{})
	if err != nil {
		t.Fatal(err)
	}
	testHeartbeat(t, engine, session, nil)
	plan, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []plandomain.PlanStageInput{stage})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE plans SET status='running',gateway_actor_id='dev-admin' WHERE id=$1`, plan.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		testHeartbeat(t, engine, session, nil)
	}
	var status string
	if err := p.DB.QueryRowContext(ctx, `SELECT status FROM plans WHERE id=$1`, plan.ID).Scan(&status); err != nil || status != "running" {
		t.Fatal("unrelated heartbeat advanced the plan", status, err)
	}
	engine.Close()
	takeover := newFixtureEngine((&services{DB: p.DB, Nodes: newFixtureNodeService(p), Corgi: p.Corgi}).WithRun(nil).WithTestcase().WithAccess(p.AccessService, p.accessRoles, p.accessTokens, p.accessAudits).WithWorkspace(workspacedomain.Config{Secrets: p.WorkspaceService.SecretVault()}).WithBrowser().WithPlan().WithAuthor(), slog.Default())
	takeoverCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		takeover.Run(takeoverCtx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := p.DB.QueryRowContext(takeoverCtx, `SELECT status FROM plans WHERE id=$1`, plan.ID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "composed" {
			return
		}
		select {
		case <-ticker.C:
		case <-takeoverCtx.Done():
			t.Fatal("restarted Server did not recover the plan without a Manager", status)
		}
	}
}

func TestPlanRecoveryAdvancesOnePageAtATime(t *testing.T) {
	p, ctx, item, editing, stage := m10PlanFixture(t)
	for i := 0; i <= plandomain.RecoveryBatch; i++ {
		if i != 0 {
			var err error
			item, err = p.TestcaseService.CreatePlatformTest(ctx, item.WorkspaceID, "recovery page", "", "usecase", nil)
			if err != nil {
				t.Fatal(err)
			}
			editing, _, err = p.TestcaseService.StartEditingSession(ctx, item.ID)
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []plandomain.PlanStageInput{stage}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE plans SET status='running',gateway_actor_id='dev-admin'`); err != nil {
		t.Fatal(err)
	}
	var cursor plandomain.RecoveryCursor
	for _, remaining := range []int{1, 0} {
		if err := p.PlanService.RecoverWork(ctx, &cursor); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM plans WHERE status='running'`).Scan(&count); err != nil || count != remaining {
			t.Fatalf("remaining running plans = %d, want %d: %v", count, remaining, err)
		}
		if (cursor.ID == "") != (remaining == 0) {
			t.Fatalf("recovery cursor at an unexpected page boundary: %+v", cursor)
		}
	}
}
