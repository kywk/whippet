//go:build integration

package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/migrations"
)

func applyTeamMigrationsBefore(t *testing.T, ctx context.Context, tx *sql.Tx, before string) {
	t.Helper()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE schema_migrations(name text PRIMARY KEY,applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range entries {
		name := file.Name()
		if !strings.HasSuffix(name, ".sql") || name >= before {
			continue
		}
		sql, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.ExecContext(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", name, err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(name) VALUES($1)`, name); err != nil {
			t.Fatal(err)
		}
	}
}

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
	applyTeamMigrationsBefore(t, ctx, tx, "045")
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

func TestTeamRoutingUpgradePostgres(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	applyTeamMigrationsBefore(t, ctx, tx, "047")

	// Routing policy may have changed since admission. Repair the frozen mode
	// without using the workspace's current author engine or selected kinds.
	if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET author_engine='external',team_run_kinds=ARRAY['run'] WHERE id=$1`, admWorkspaceID); err != nil {
		t.Fatal(err)
	}
	const secondTestID = "10000000-0000-4000-8000-000000000002"
	if _, err := tx.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin)
 SELECT t.id,1,v.script,encode(sha256(convert_to(v.script,'UTF8')),'hex'),v.timeout_ms,v.workspace_settings,v.workspace_context,'manual'
 FROM tests t JOIN test_versions v ON v.id=t.published_version_id WHERE t.id IN ($1,$2)`, admTestID, secondTestID); err != nil {
		t.Fatal(err)
	}
	type entry struct {
		kind, engine, status, oldMode, wantMode string
		id, snapshot                            string
	}
	cases := []entry{
		{kind: "run", engine: "builtin", status: "queued", oldMode: "external", wantMode: "managed"},
		{kind: "validation", engine: "builtin", status: "queued", oldMode: "external", wantMode: "managed"},
		{kind: "author", engine: "builtin", status: "queued", oldMode: "external", wantMode: "managed"},
		{kind: "author", engine: "external", status: "queued", oldMode: "managed", wantMode: "external"},
		{kind: "run", engine: "builtin", status: "queued"},
		{kind: "run", engine: "builtin", status: "failed", oldMode: "external", wantMode: "external"},
	}
	for i := range cases {
		c := &cases[i]
		c.id = NewID()
		testID := admTestID
		if c.kind == "author" && c.engine == "external" {
			testID = secondTestID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,workspace_id,version_id,draft_revision,script_snapshot,script_hash,script_origin,
 timeout_ms,workspace_settings,workspace_context,status,kind,author_payload,author_engine,team_mode)
 SELECT $1,t.id,t.workspace_id,CASE WHEN $3='run' THEN v.id END,CASE WHEN $3<>'run' THEN 1 END,v.script,d.script_hash,'manual',
 v.timeout_ms,v.workspace_settings,v.workspace_context,$4,$3,CASE WHEN $3='author' THEN '{"skillId":"test-author"}'::jsonb END,$5,NULLIF($6,'')
 FROM tests t JOIN test_versions v ON v.id=t.published_version_id JOIN draft_revisions d ON d.test_id=t.id AND d.revision=1
 WHERE t.id=$2`, c.id, testID, c.kind, c.status, c.engine, c.oldMode); err != nil {
			t.Fatalf("seed %s %s %s: %v", c.status, c.kind, c.engine, err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT to_jsonb(r)-'team_mode' FROM runs r WHERE id=$1`, c.id).Scan(&c.snapshot); err != nil {
			t.Fatal(err)
		}
	}
	supervisor, worker, offer := NewID(), NewID(), NewID()
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_supervisors(id,name,model_source) VALUES($1,'Route fixture','self_managed')`, supervisor); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_workers(id,workspace_id,name,supervisor_id) VALUES($1,$2,'Route worker',$3)`, worker, admWorkspaceID, supervisor); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_dispatches(id,run_id,workspace_id,supervisor_id,worker_id,assignment_version,
 registration_id,heartbeat_sequence,supervisor_config_version,mode,state,offer_expires_at)
 VALUES($1,$2,$3,$4,$5,1,$6,1,1,'external','offered',now()+interval '90 seconds')`,
		offer, cases[2].id, admWorkspaceID, supervisor, worker, NewID()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		var mode, snapshot string
		var activityUntouched, customReportUnset bool
		// Migrations 055 and 057 add columns that start NULL on legacy runs.
		if err := p.DB.QueryRowContext(ctx, `SELECT COALESCE(team_mode,''),
			to_jsonb(r)-ARRAY['team_mode','activity_xid','activity_completion_xid','custom_report'],
			activity_xid IS NULL AND activity_completion_xid IS NULL, custom_report IS NULL
			FROM runs r WHERE id=$1`, c.id).Scan(&mode, &snapshot, &activityUntouched, &customReportUnset); err != nil {
			t.Fatal(err)
		}
		if mode != c.wantMode || snapshot != c.snapshot || !activityUntouched || !customReportUnset {
			t.Fatalf("%s %s %s route = %q, want %q, snapshot preserved = %t, activity untouched = %t, custom report unset = %t",
				c.status, c.kind, c.engine, mode, c.wantMode, snapshot == c.snapshot, activityUntouched, customReportUnset)
		}
	}
	var state string
	var expired bool
	if err := p.DB.QueryRowContext(ctx, `SELECT state,offer_expires_at IS NULL FROM team_dispatches WHERE id=$1`, offer).Scan(&state, &expired); err != nil {
		t.Fatal(err)
	}
	if state != "withdrawn" || !expired {
		t.Fatalf("offer on repaired route should retain its withdrawn receipt, got %s", state)
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE workspaces SET team_run_kinds=ARRAY['run','validation','author'] WHERE id=$1`, admWorkspaceID); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases[:4] {
		var mode string
		if err := p.DB.QueryRowContext(ctx, `SELECT whippet_team_route($1,$2,$3)`, admWorkspaceID, c.kind, c.engine).Scan(&mode); err != nil {
			t.Fatal(err)
		}
		if mode != c.wantMode {
			t.Fatalf("new %s %s route = %q, want %q", c.kind, c.engine, mode, c.wantMode)
		}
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
