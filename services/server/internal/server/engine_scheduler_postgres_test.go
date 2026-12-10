//go:build integration

package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"
)

func TestTeamDispatchFenceSurvivesTickCancellation(t *testing.T) {
	p, ctx := workspaceTestDB(t)

	manualSeedVersions(t, p, ctx)
	run, err := p.CreateRun(ctx, "10000000-0000-4000-8000-000000000002")
	if err != nil {
		t.Fatal(err)
	}
	actor := platformActor{user: presentUser(developmentAdmin, "Super Admin", superAdmin)}
	const node = "team-dispatch-fence-fixture"
	_, access, err := p.createTeamNode(ctx, actor, createTeamNodeRequest{NodeID: node, WorkspaceIDs: []string{run.WorkspaceID}, RequestID: NewID()})
	if err != nil {
		t.Fatal(err)
	}
	supervisor, worker, attempt := NewID(), NewID(), NewID()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO team_supervisors (id,name,model_source) VALUES($1,'fixture','self_managed')`, supervisor)
	exec(`INSERT INTO team_workers (id,workspace_id,name,supervisor_id,node_id,launch_id,created_by_supervisor_id,launch_engine,launch_deadline,process_state)
 VALUES($1,$2,'fixture',$3,$4,$5,$3,'builtin',clock_timestamp()+interval '1 minute','ready')`, worker, run.WorkspaceID, supervisor, node, NewID())
	exec(`UPDATE runs SET team_mode='managed',status='dispatched',manager_id=$2,attempt_id=$3 WHERE id=$1`, run.ID, node, attempt)
	exec(`INSERT INTO team_dispatches (id,run_id,workspace_id,supervisor_id,worker_id,assignment_version,registration_id,heartbeat_sequence,
 supervisor_config_version,mode,state,attempt_id,node_id) VALUES($1,$2,$3,$4,$5,1,$6,1,1,'managed','active',$7,$8)`,
		NewID(), run.ID, run.WorkspaceID, supervisor, worker, NewID(), attempt, node)

	started, released, done := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(released) }) }
	session := &Session{managerID: node, tokenID: access.TokenID, peer: isolationPeer(func(Envelope) error {
		started <- struct{}{}
		<-released
		return nil
	})}
	assignment := Assignment{Run: run, ManagerID: node, AttemptID: attempt}
	frame := NewEnvelope("dispatch", node, run.ID, attempt, struct{}{})
	writeCtx, cancel := context.WithCancel(ctx)
	var sent bool
	var sendErr error
	go func() {
		defer close(done)
		sent, sendErr = p.sendCurrentTeamDispatch(writeCtx, session, assignment, frame)
	}()
	defer func() {
		cancel()
		release()
		<-done
	}()
	select {
	case <-started:
	case <-done:
		t.Fatalf("dispatch exited before the write: %v", sendErr)
	case <-ctx.Done():
		t.Fatal("dispatch did not reach the writer")
	}
	cancel()
	assertLocked := func(query, id string) {
		t.Helper()
		var found string
		err := p.DB.QueryRowContext(ctx, query, id).Scan(&found)
		var pgErr *pq.Error
		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			t.Fatalf("write lost its database fence after tick cancellation: %v", err)
		}
	}
	assertLocked(`SELECT id FROM managers WHERE id=$1 FOR UPDATE NOWAIT`, node)
	assertLocked(`SELECT id FROM runs WHERE id=$1 FOR UPDATE NOWAIT`, run.ID)
	release()
	<-done
	if !sent || sendErr != nil {
		t.Fatalf("write did not finish: sent=%v err=%v", sent, sendErr)
	}

	if cancelled, err := p.Cancel(ctx, run.ID); err != nil || cancelled.Status != "cancelling" {
		t.Fatalf("cancel after write: status=%s err=%v", cancelled.Status, err)
	}
	if sent, err := p.sendCurrentTeamDispatch(ctx, session, assignment, frame); err != nil || sent {
		t.Fatalf("cancelled attempt could be dispatched: sent=%v err=%v", sent, err)
	}
	if _, _, err := p.changeTeamNodeAccess(ctx, actor, node, teamAccessRequest{Expected: &access.TokenID}, true); err != nil {
		t.Fatal(err)
	}
	if sent, err := p.sendCurrentTeamDispatch(ctx, session, assignment, frame); !errors.Is(err, errTeamNodeForbidden) || sent {
		t.Fatalf("revoked node could still dispatch: sent=%v err=%v", sent, err)
	}
}

func TestEngineAcknowledgedRunSkipsBundleReplay(t *testing.T) {
	p, ctx, item, editing, stage := m10PlanFixture(t)
	config := WorkspaceConfig{Name: "scope", TimeoutMS: 60000, Targets: []WorkspaceOrigin{{Name: "target", Origin: "https://example.test"}}}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET lifecycle='active',scope_status='confirmed',canonical_config=$2,authorization_revision=1 WHERE id=$1`, item.WorkspaceID, jsonText(config)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DiscardEditingSession(ctx, item.ID, editing.ID, editing.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	editing, _, err := p.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := p.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []PlanStageInput{stage})
	if err != nil {
		t.Fatal(err)
	}
	plan, err = p.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil || plan.ValidationRunID == nil {
		t.Fatal("confirm bundled validation", err)
	}
	peer := &recordPeer{}
	engine := NewEngine(p, slog.Default())
	session, err := engine.attachNode(ctx, nodePrincipal{Legacy: true}, "manager-test", peer, ManagerHello{Capacity: 1, GatewayAuthor: true}, nil, true, nil)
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
	active := []ActiveAttempt{{RunID: frame.RunID, AttemptID: frame.AttemptID}}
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
	engine := NewEngine(p, slog.Default())
	session, err := engine.Attach(ctx, "manager-test", 1, &recordPeer{})
	if err != nil {
		t.Fatal(err)
	}
	testHeartbeat(t, engine, session, nil)
	plan, err := p.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []PlanStageInput{stage})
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
	takeover := NewEngine(&Postgres{DB: p.DB, Secrets: p.Secrets, gateway: p.gateway}, slog.Default())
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
	for i := 0; i <= planRecoveryBatch; i++ {
		if i != 0 {
			var err error
			item, err = p.CreatePlatformTest(ctx, item.WorkspaceID, "recovery page", "", "usecase", nil)
			if err != nil {
				t.Fatal(err)
			}
			editing, _, err = p.StartEditingSession(ctx, item.ID)
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []PlanStageInput{stage}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE plans SET status='running',gateway_actor_id='dev-admin'`); err != nil {
		t.Fatal(err)
	}
	var cursor planRecoveryCursor
	for _, remaining := range []int{1, 0} {
		if err := p.recoverPlanWork(ctx, &cursor); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM plans WHERE status='running'`).Scan(&count); err != nil || count != remaining {
			t.Fatalf("remaining running plans = %d, want %d: %v", count, remaining, err)
		}
		if (cursor.id == "") != (remaining == 0) {
			t.Fatalf("recovery cursor at an unexpected page boundary: %+v", cursor)
		}
	}
}
