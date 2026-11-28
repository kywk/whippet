//go:build integration

package server

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/migrations"
)

func TestTEAM2LegacyNodeMigrationPostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	must(err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `CREATE TABLE schema_migrations(name text PRIMARY KEY,applied_at timestamptz NOT NULL DEFAULT now())`)
	must(err)
	entries, err := migrations.Files.ReadDir(".")
	must(err)
	for _, file := range entries {
		name := file.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "045" {
			continue
		}
		sql, err := migrations.Files.ReadFile(name)
		must(err)
		_, err = tx.ExecContext(ctx, string(sql))
		must(err)
		_, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(name) VALUES($1)`, name)
		must(err)
	}
	const oldID = "legacy/node"
	_, err = tx.ExecContext(ctx, `INSERT INTO managers(id,capacity) VALUES($1,1)`, oldID)
	must(err)
	run, attempt := NewID(), NewID()
	_, err = tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,workspace_id,version_id,script_snapshot,script_hash,script_origin,timeout_ms,
 workspace_settings,workspace_context,status,manager_id,attempt_id,slot_released,acknowledged_at)
 SELECT $1,t.id,t.workspace_id,v.id,v.script,v.script_hash,'manual',v.timeout_ms,v.workspace_settings,v.workspace_context,
 'running',$2,$3,false,now() FROM tests t JOIN test_versions v ON t.published_version_id=v.id WHERE t.id=$4`, run, oldID, attempt, admTestID)
	must(err)
	_, err = tx.ExecContext(ctx, `INSERT INTO artifacts(run_id,name,attempt_id,storage_key,size_bytes,sha256)
 VALUES($1,'report.html',$2,'old-report',1,$3)`, run, attempt, scriptHash("old-report"))
	must(err)
	token, digest, err := mintTeamBearer()
	must(err)
	_, err = tx.ExecContext(ctx, `INSERT INTO agent_tokens(id,workspace_id,name,token_hash) VALUES($1,$2,'Old Agent',$3)`, token.TokenID, admWorkspaceID, digest)
	must(err)
	must(tx.Commit())

	must(p.Migrate(ctx))
	must(p.Migrate(ctx))
	legacy, err := p.authorizeNode(ctx, "", true)
	must(err)
	if legacy.ID != oldID || !legacy.Legacy {
		t.Fatal("legacy deployment credential was not bound to the original node")
	}
	must(p.RegisterManager(ctx, oldID, 1))
	if err = p.RegisterManager(ctx, "another-shared-node", 1); !errors.Is(err, ErrConflict) {
		t.Fatal("the shared credential could enroll a second node", err)
	}
	item, err := p.Run(ctx, run)
	must(err)
	if item.Team != nil || item.Status != "running" || item.ReportURL == "" {
		t.Fatal("migration changed the old in-flight Run or report")
	}
	oldToken, err := p.AuthorizeAgentToken(ctx, token.Token)
	must(err)
	if oldToken.ID != token.TokenID || oldToken.TeamWorkerID != "" {
		t.Fatal("migration changed the old agent role")
	}
	must(p.Complete(ctx, oldID, run, attempt, Result{Status: "failed", Error: "fixture"}))
	must(p.ReleaseSlots(ctx, oldID, nil))
	item, err = p.Run(ctx, run)
	must(err)
	if item.Status != "failed" || item.ReportURL == "" {
		t.Fatal("old node could not finish the original attempt with its report")
	}

	actor := platformActor{user: platformUser{ID: "dev-admin"}}
	reissued, _, err := p.changeTeamNodeAccess(ctx, actor, oldID, teamAccessRequest{RequestID: NewID()}, false)
	must(err)
	if _, err = p.authorizeNode(ctx, "", true); !errors.Is(err, ErrNotFound) {
		t.Fatal("shared bearer still authorizes the migrated dedicated node")
	}
	node, err := p.authorizeNode(ctx, reissued.Token, false)
	must(err)
	if node.ID != oldID || node.TokenID != reissued.TokenID {
		t.Fatal("dedicated credential changed the stable legacy node ID")
	}
}

func TestTEAM3LegacyExternalRestartPostgres(t *testing.T) {
	f := newArchiveFixture(t)
	_, first := f.enqueueAuthor()
	claim := func() ExternalTask {
		t.Helper()
		var out struct{ Task *ExternalTask }
		f.decode(f.mcp("task_claim", map[string]string{"requestId": NewID()}, ""), &out)
		if out.Task == nil {
			t.Fatal("legacy token did not acquire a claim")
		}
		return *out.Task
	}
	original := claim()
	if original.RunID != first.ID {
		t.Fatal("unexpected old claim")
	}
	lease := map[string]string{"runId": first.ID, "attemptId": original.AttemptID, "leaseId": original.LeaseID}
	if err := f.store.RecoverExternalClaims(f.ctx); err != nil {
		t.Fatal(err)
	}
	var item Run
	f.decode(f.platform("GET", "/api/runs/"+first.ID, "", 200).Body.Bytes(), &item)
	if item.Status != "interrupted" || item.Team != nil {
		t.Fatalf("v11 startup recovery changed: %+v", item)
	}
	f.mcp("task_heartbeat", lease, "tool unavailable")
	_, next := f.enqueueAuthor()
	current := claim()
	if current.RunID != next.ID || current.LeaseID == original.LeaseID {
		t.Fatal("legacy token did not receive a fresh claim after recovery")
	}
	var submitted ExternalSubmitResult
	f.decode(f.mcp("task_submit", map[string]any{"runId": next.ID, "attemptId": current.AttemptID, "leaseId": current.LeaseID,
		"submitId": NewID(), "output": json.RawMessage(`{"message":"已確認測試內容","requestValidation":false}`)}, ""), &submitted)
	if submitted.State != "submitted" {
		t.Fatal("legacy token could not submit a fresh claim after restart")
	}
}
