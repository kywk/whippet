//go:build integration

package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	_ "github.com/lib/pq"
)

// Explicit opt-in: creates and removes its own schema in an existing test database.
// The historical migration seed predates script provenance. These fixtures are
// hand-written local specs, so copy them as manual versions for execution tests.
func manualSeedVersions(t *testing.T, p *Postgres, ctx context.Context) {
	t.Helper()
	for _, seed := range []string{"20000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002"} {
		id := NewID()
		result, err := p.DB.ExecContext(ctx, `INSERT INTO test_versions(description,background_summary,id,test_id,version,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin)
 SELECT 'Fixture version','Fixture background',$1,test_id,2,script,script_hash,timeout_ms,workspace_settings,workspace_context,'manual' FROM test_versions WHERE id=$2`, id, seed)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := result.RowsAffected()
		if err != nil || rows != 1 {
			t.Fatal("manual seed fixture missing", err)
		}
		result, err = p.DB.ExecContext(ctx, `UPDATE tests SET published_version_id=$1 WHERE published_version_id=$2`, id, seed)
		if err != nil {
			t.Fatal(err)
		}
		rows, err = result.RowsAffected()
		if err != nil || rows != 1 {
			t.Fatal("manual seed publication missing", err)
		}
	}
}

func TestPostgresQueueAndAttemptInvariants(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	db := p.DB
	manualSeedVersions(t, p, ctx)
	workspaces, err := p.Workspaces(ctx)
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("seed workspace: %+v %v", workspaces, err)
	}
	tests, err := p.Tests(ctx, workspaces[0].ID)
	if err != nil || len(tests) != 2 || tests[0].PublishedVersionID == nil {
		t.Fatalf("seed tests: %+v %v", tests, err)
	}
	first, err := p.CreateRun(ctx, tests[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.CreateRun(ctx, tests[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.RegisterManager(ctx, "integration-manager", 1); err != nil {
		t.Fatal(err)
	}
	if err := p.RegisterManager(ctx, "other-manager", 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("second Manager must be rejected: %v", err)
	}
	a, err := p.Claim(ctx, "integration-manager", 1)
	if err != nil || a == nil || a.ID != first.ID || !strings.Contains(a.Script, "page.setContent") {
		t.Fatalf("FIFO immutable snapshot: %+v %v", a, err)
	}
	blocked, err := p.Claim(ctx, "integration-manager", 1)
	if err != nil || blocked != nil {
		t.Fatalf("capacity exceeded: %+v %v", blocked, err)
	}
	if err := p.Complete(ctx, a.ManagerID, a.ID, NewID(), Result{Status: "failed"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale attempt accepted: %v", err)
	}
	if err := p.Complete(ctx, a.ManagerID, a.ID, a.AttemptID, Result{Status: "succeeded"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("success without reports accepted: %v", err)
	}
	event := Event{EventID: NewID(), Kind: "started", Message: "started"}
	for i := 0; i < 2; i++ {
		if err := p.AddEvent(ctx, a.ManagerID, a.ID, a.AttemptID, event); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM run_events WHERE run_id=$1`, a.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("event dedup count=%d, %v", count, err)
	}
	for _, name := range []string{"report.html", "results.json"} {
		artifact := Artifact{RunID: a.ID, AttemptID: a.AttemptID, Name: name, StorageKey: "test-key", Size: 1, SHA256: "test-hash"}
		if err := p.SaveArtifact(ctx, artifact); err != nil {
			t.Fatal(err)
		}
		if err := p.SaveArtifact(ctx, artifact); err != nil {
			t.Fatalf("idempotent artifact retry: %v", err)
		}
		artifact.SHA256 = "conflicting-hash"
		if err := p.SaveArtifact(ctx, artifact); !errors.Is(err, ErrConflict) {
			t.Fatalf("conflicting artifact overwrite accepted: %v", err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := p.Complete(ctx, a.ManagerID, a.ID, a.AttemptID, Result{Status: "succeeded"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Complete(ctx, a.ManagerID, a.ID, a.AttemptID, Result{Status: "failed"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("terminal result mutated: %v", err)
	}
	completed, err := p.Run(ctx, first.ID)
	if err != nil || completed.ReportURL == "" || completed.FinishedAt == nil {
		t.Fatalf("completed run: %+v %v", completed, err)
	}
	blocked, err = p.Claim(ctx, a.ManagerID, 1)
	if err != nil || blocked != nil {
		t.Fatal("completion released a slot before cleanup")
	}
	if err := p.ReleaseSlots(ctx, a.ManagerID, []ActiveAttempt{{RunID: a.ID, AttemptID: a.AttemptID}}); err != nil {
		t.Fatal(err)
	}
	blocked, err = p.Claim(ctx, a.ManagerID, 1)
	if err != nil || blocked != nil {
		t.Fatal("active terminal Worker released its slot")
	}
	if err := p.ReleaseSlots(ctx, a.ManagerID, nil); err != nil {
		t.Fatal(err)
	}
	b, err := p.Claim(ctx, a.ManagerID, 1)
	if err != nil || b == nil || b.ID != second.ID {
		t.Fatalf("next task not dispatched: %+v %v", b, err)
	}
	if cancelled, err := p.Cancel(ctx, second.ID); err != nil || cancelled.Status != "cancelling" {
		t.Fatalf("active cancellation: %+v %v", cancelled, err)
	}
}
