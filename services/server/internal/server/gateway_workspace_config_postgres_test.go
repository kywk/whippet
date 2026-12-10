//go:build integration

package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
)

func TestMigration060DrainAndUpgrade(t *testing.T) {
	p, ctx := workspaceTestDB(t)
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	applyTeamMigrationsBefore(t, ctx, tx, "060")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	gatewayConfigExec(t, ctx, p.DB, `UPDATE workspaces SET gateway_mode='gateway',
		gateway_author_agent_id='old-author',gateway_external_agent_id='old-external',gateway_browser_agent_id='old-browser' WHERE id=$1`, admWorkspaceID)

	assertBlocked := func(kind string) {
		t.Helper()
		err := p.Migrate(ctx)
		if err == nil || !strings.Contains(err.Error(), "060_gateway_single_track.sql") || !strings.Contains(err.Error(), "drain Corgi tasks and browser leases") {
			t.Fatalf("%s did not block migration 060: %v", kind, err)
		}
		gatewayConfigAssertSQL(t, ctx, p.DB, `SELECT to_regclass('workspace_gateway_configs') IS NULL
			AND NOT EXISTS (SELECT FROM schema_migrations WHERE name='060_gateway_single_track.sql')`)
	}
	run := addGatewayConfigDispatch(t, p, ctx, admWorkspaceID)
	assertBlocked("unsettled dispatch")
	gatewayConfigExec(t, ctx, p.DB, `UPDATE gateway_author_dispatches SET settled_at=now() WHERE run_id=$1`, run)
	session := addGatewayConfigBrowser(t, p, ctx, admWorkspaceID)
	assertBlocked("unsettled browser reservation")
	gatewayConfigExec(t, ctx, p.DB, `UPDATE gateway_browser_reservations SET settled_at=now() WHERE session_id=$1`, session)

	if err := p.Migrate(ctx); err != nil {
		t.Fatal("migration 060 after drain", err)
	}
	gatewayConfigAssertSQL(t, ctx, p.DB, `SELECT gateway_mode='gateway' AND gateway_author_agent_id IS NULL
		AND gateway_external_agent_id IS NULL AND gateway_browser_agent_id IS NULL FROM workspaces WHERE id=$1`, admWorkspaceID)
	gatewayConfigAssertSQL(t, ctx, p.DB, `SELECT project_id='legacy-project' AND settled_at IS NOT NULL
		AND corgi_workspace_id='' AND corgi_project_id='' AND target_type='agent' AND target_id=''
		AND assigned_agent_id IS NULL AND last_gateway_status IS NULL AND last_reason_code IS NULL AND retry_after IS NULL
		FROM gateway_author_dispatches WHERE run_id=$1`, run)
	gatewayConfigAssertSQL(t, ctx, p.DB, `SELECT project_id='legacy-project' AND settled_at IS NOT NULL
		AND corgi_workspace_id='' AND corgi_project_id='' AND retry_after IS NULL
		FROM gateway_browser_reservations WHERE session_id=$1`, session)
}

func TestGatewayWorkspaceConfigCacheAndRotation(t *testing.T) {
	p, ctx := gatewayConfigTestDB(t)
	other, err := p.CreateWorkspace(ctx, "Other Gateway workspace")
	if err != nil {
		t.Fatal(err)
	}
	firstKey, otherKey := "fixture-project-initial", "fixture-project-independent"
	rotatedKeys := []string{"fixture-project-rotation-one", "fixture-project-rotation-two"}
	expires := time.Now().AddDate(0, 1, 0).Truncate(time.Second)
	update := GatewayWorkspaceConfigUpdate{Routing: gatewayConfigTestRouting(), ProjectKey: &firstKey, KeyExpiresAt: &expires}
	config, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, update)
	if err != nil || config.KeyVersion != 1 || config.KeyExpiresAt == nil || !config.KeyExpiresAt.Equal(expires) ||
		config.AuthorTarget == nil || *config.AuthorTarget != *update.Routing.AuthorTarget || config.ExternalTarget != nil {
		t.Fatalf("unexpected initial configuration: %+v, %v", config, err)
	}
	update.ProjectKey = &otherKey
	if _, err := p.SaveGatewayWorkspaceConfig(ctx, other.ID, update); err != nil {
		t.Fatal(err)
	}
	var nonce, ciphertext []byte
	if err := p.DB.QueryRowContext(ctx, `SELECT key_nonce,key_ciphertext FROM workspace_gateway_configs WHERE workspace_id=$1`, admWorkspaceID).Scan(&nonce, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if len(nonce) != 12 || len(ciphertext) <= len(firstKey) || bytes.Contains(ciphertext, []byte(firstKey)) {
		t.Fatal("Project Key was not stored as AES-GCM ciphertext")
	}
	stored, err := p.GatewayWorkspaceConfig(ctx, admWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal(stored)
	if err != nil || bytes.Contains(public, []byte(firstKey)) || bytes.Contains(public, []byte(base64.StdEncoding.EncodeToString(ciphertext))) {
		t.Fatal("configuration metadata exposes Project Key material")
	}

	keys := map[string]string{"initial": firstKey, "other": otherKey, "rotate-a": rotatedKeys[0], "rotate-b": rotatedKeys[1]}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/tasks/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		key := keys[r.PathValue("id")]
		if key == "" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("consumer used the wrong Workspace Project Key")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	endpoint := httptest.NewServer(mux)
	t.Cleanup(endpoint.Close)
	cache := NewGatewayWorkspaceClientCache(p, endpoint.URL)
	first, _, err := cache.Client(ctx, admWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Cancel(ctx, "fixture-user", "initial"); err != nil {
		t.Fatal(err)
	}
	if again, _, err := cache.Client(ctx, admWorkspaceID); err != nil || again != first {
		t.Fatal("client was not reused for the same key version", err)
	}
	independent, _, err := cache.Client(ctx, strings.ToUpper(other.ID))
	if err != nil || independent == first {
		t.Fatal("Workspaces shared a client for the same key version", err)
	}
	if _, err := independent.Cancel(ctx, "fixture-user", "other"); err != nil {
		t.Fatal(err)
	}

	withoutVault := &Postgres{DB: p.DB}
	if _, err := withoutVault.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, GatewayWorkspaceConfigUpdate{ProjectKey: &rotatedKeys[0]}); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatal("rotation succeeded without SecretVault", err)
	}
	type rotation struct {
		version int
		task    string
		err     error
	}
	results := make(chan rotation, len(rotatedKeys))
	start := make(chan struct{})
	for i, task := range []string{"rotate-a", "rotate-b"} {
		go func() {
			<-start
			updated, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, GatewayWorkspaceConfigUpdate{ProjectKey: &rotatedKeys[i]})
			results <- rotation{updated.KeyVersion, task, err}
		}()
	}
	close(start)
	byVersion := make(map[int]string)
	for range rotatedKeys {
		result := <-results
		if result.err != nil {
			t.Error("concurrent rotation failed", result.err)
		}
		byVersion[result.version] = result.task
	}
	if byVersion[2] == "" || byVersion[3] == "" {
		t.Fatal("concurrent rotations did not allocate consecutive key versions")
	}
	current, config, err := cache.Client(ctx, admWorkspaceID)
	if err != nil || current == first || config.KeyVersion != 3 || config.KeyExpiresAt == nil || !config.KeyExpiresAt.Equal(expires) ||
		config.AuthorTarget == nil || *config.AuthorTarget != *update.Routing.AuthorTarget {
		t.Fatalf("key rotation lost routing or returned a stale client: %+v, %v", config, err)
	}
	if _, err := current.Cancel(ctx, "fixture-user", byVersion[3]); err != nil {
		t.Fatal(err)
	}
	if again, config, err := cache.Client(ctx, other.ID); err != nil || again != independent || config.KeyVersion != 1 {
		t.Fatal("rotation invalidated another Workspace's client", err)
	}
}

func TestGatewayWorkspaceConfigRejectsTampering(t *testing.T) {
	p, ctx := gatewayConfigTestDB(t)
	other, err := p.CreateWorkspace(ctx, "Project Key replay fixture")
	if err != nil {
		t.Fatal(err)
	}
	key := "fixture-project-aad"
	update := GatewayWorkspaceConfigUpdate{Routing: gatewayConfigTestRouting(), ProjectKey: &key}
	for _, id := range []string{admWorkspaceID, other.ID} {
		if _, err := p.SaveGatewayWorkspaceConfig(ctx, id, update); err != nil {
			t.Fatal(err)
		}
	}
	cache := NewGatewayWorkspaceClientCache(p, "https://gateway.example.invalid")
	if _, _, err := cache.Client(ctx, admWorkspaceID); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, change, restore string }{
		{"corgi-workspace", `corgi_workspace_id='wrong-workspace'`, `corgi_workspace_id='team:scope'`},
		{"corgi-project", `corgi_project_id='wrong-project'`, `corgi_project_id='fixture-project'`},
		{"scope-boundary", `corgi_workspace_id='team',corgi_project_id='scope:fixture-project'`, `corgi_workspace_id='team:scope',corgi_project_id='fixture-project'`},
		{"key-version", `key_version=2`, `key_version=1`},
	} {
		t.Run(test.name, func(t *testing.T) {
			gatewayConfigExec(t, ctx, p.DB, `UPDATE workspace_gateway_configs SET `+test.change+` WHERE workspace_id=$1`, admWorkspaceID)
			if client, _, err := cache.Client(ctx, admWorkspaceID); client != nil || !errors.Is(err, ErrSecretsUnavailable) {
				t.Error("tampered credential was accepted by a warm cache", err)
			}
			gatewayConfigExec(t, ctx, p.DB, `UPDATE workspace_gateway_configs SET `+test.restore+` WHERE workspace_id=$1`, admWorkspaceID)
		})
	}
	if _, _, err := cache.Client(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	gatewayConfigExec(t, ctx, p.DB, `UPDATE workspace_gateway_configs a SET key_nonce=b.key_nonce,key_ciphertext=b.key_ciphertext
		FROM workspace_gateway_configs b WHERE a.workspace_id=$1 AND b.workspace_id=$2`, other.ID, admWorkspaceID)
	if client, _, err := cache.Client(ctx, other.ID); client != nil || !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatal("ciphertext replayed into another Whippet Workspace was accepted", err)
	}
}

func TestGatewayWorkspaceConfigScopeAndHealth(t *testing.T) {
	p, ctx := gatewayConfigTestDB(t)
	key := "fixture-project-before-drain"
	routing := gatewayConfigTestRouting()
	if _, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, GatewayWorkspaceConfigUpdate{Routing: routing, ProjectKey: &key}); err != nil {
		t.Fatal(err)
	}
	changed := *routing
	changed.CorgiProjectID = "next-project"
	rebind := GatewayWorkspaceConfigUpdate{Routing: &changed}
	run := addGatewayConfigDispatch(t, p, ctx, admWorkspaceID)
	if _, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, rebind); !errors.Is(err, ErrConflict) {
		t.Fatal("in-flight dispatch did not protect the Corgi scope", err)
	}
	gatewayConfigExec(t, ctx, p.DB, `UPDATE gateway_author_dispatches SET settled_at=now() WHERE run_id=$1`, run)
	session := addGatewayConfigBrowser(t, p, ctx, admWorkspaceID)
	if _, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, rebind); !errors.Is(err, ErrConflict) {
		t.Fatal("in-flight browser reservation did not protect the Corgi scope", err)
	}
	if err := p.RecordGatewayWorkspaceHealth(ctx, admWorkspaceID, 1, "credential_suspended"); err != nil {
		t.Fatal(err)
	}
	broken, err := p.GatewayWorkspaceConfig(ctx, admWorkspaceID)
	if err != nil || stringValue(broken.LastHealthErrorCode) != "credential_suspended" || broken.LastHealthCheckedAt == nil {
		t.Fatalf("health error was not recorded: %+v, %v", broken, err)
	}
	key = "fixture-project-after-rotation"
	rotated, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, GatewayWorkspaceConfigUpdate{ProjectKey: &key})
	if err != nil || rotated.KeyVersion != 2 || rotated.CorgiProjectID != routing.CorgiProjectID {
		t.Fatalf("hot rotation while the lease was in flight: %+v, %v", rotated, err)
	}
	if err := p.RecordGatewayWorkspaceHealth(ctx, admWorkspaceID, 2, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.RecordGatewayWorkspaceHealth(ctx, admWorkspaceID, 1, "unauthenticated"); err != nil {
		t.Fatal(err)
	}
	healthy, err := p.GatewayWorkspaceConfig(ctx, admWorkspaceID)
	if err != nil || healthy.LastHealthErrorCode != nil || healthy.LastHealthCheckedAt == nil || healthy.LastHealthCheckedAt.Before(*broken.LastHealthCheckedAt) {
		t.Fatalf("health clear or stale result guard failed: %+v, %v", healthy, err)
	}
	gatewayConfigExec(t, ctx, p.DB, `UPDATE gateway_browser_reservations SET settled_at=now() WHERE session_id=$1`, session)
	updated, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, rebind)
	if err != nil || updated.CorgiProjectID != changed.CorgiProjectID || updated.KeyVersion != 3 {
		t.Fatalf("scope update after drain failed: %+v, %v", updated, err)
	}
	var sealed gatewayWorkspaceKey
	if _, err := readGatewayWorkspaceConfig(ctx, p.DB, admWorkspaceID, &sealed); err != nil {
		t.Fatal(err)
	}
	if opened, err := sealed.open(p.Secrets, updated); err != nil || opened != key {
		t.Fatal("key was not resealed under the new scope", err)
	}
}

func TestGatewayWorkspaceConfigTargetConstraints(t *testing.T) {
	p, ctx := gatewayConfigTestDB(t)
	key := "fixture-project-targets"
	routing := gatewayConfigTestRouting()
	routing.ExternalTarget = routing.AuthorTarget
	if _, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, GatewayWorkspaceConfigUpdate{Routing: routing, ProjectKey: &key}); !errors.Is(err, ErrInvalid) {
		t.Fatal("duplicate Corgi target was accepted", err)
	}
	routing.ExternalTarget = nil
	if _, err := p.SaveGatewayWorkspaceConfig(ctx, admWorkspaceID, GatewayWorkspaceConfigUpdate{Routing: routing, ProjectKey: &key}); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"author_target", "external_target", "browser_target"} {
		for _, pair := range []struct{ kind, id any }{{nil, "fixture"}, {"agent", nil}, {"group", ""}, {"provider", "fixture"}} {
			_, err := p.DB.ExecContext(ctx, `UPDATE workspace_gateway_configs SET `+column+`_type=$2,`+column+`_id=$3 WHERE workspace_id=$1`, admWorkspaceID, pair.kind, pair.id)
			var pgErr *pq.Error
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Errorf("%s accepted malformed target (%v, %v): %v", column, pair.kind, pair.id, err)
			}
		}
	}
}

func gatewayConfigTestDB(t *testing.T) (*Postgres, context.Context) {
	t.Helper()
	p, ctx := workspaceTestDB(t)
	if err := p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var err error
	p.Secrets, err = NewSecretVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return p, ctx
}

func gatewayConfigTestRouting() *GatewayWorkspaceRouting {
	return &GatewayWorkspaceRouting{
		CorgiWorkspaceID: "team:scope", CorgiProjectID: "fixture-project",
		AuthorTarget:  &GatewayWorkspaceTarget{Type: "group", ID: "fixture-author"},
		BrowserTarget: &GatewayWorkspaceTarget{Type: "agent", ID: "fixture-browser"},
	}
}

func addGatewayConfigDispatch(t *testing.T, p *Postgres, ctx context.Context, workspace string) string {
	t.Helper()
	run := NewID()
	gatewayConfigExec(t, ctx, p.DB, `INSERT INTO runs(id,workspace_id,kind,script_snapshot,timeout_ms,workspace_settings,author_payload)
		VALUES($1,$2,'author','',60000,'{}','{"skillId":"workspace-author","skillVersion":"1"}')`, run, workspace)
	gatewayConfigExec(t, ctx, p.DB, `INSERT INTO gateway_author_dispatches(run_id,workspace_id,project_id,actor_id,submission)
		VALUES($1,$2,'legacy-project',$3,'{}')`, run, workspace, developmentAdmin)
	return run
}

func addGatewayConfigBrowser(t *testing.T, p *Postgres, ctx context.Context, workspace string) string {
	t.Helper()
	const manager = "gateway-config-test-manager"
	token, session := NewID(), NewID()
	gatewayConfigExec(t, ctx, p.DB, `INSERT INTO managers(id,capacity) VALUES($1,1)`, manager)
	gatewayConfigExec(t, ctx, p.DB, `INSERT INTO agent_tokens(id,workspace_id,name,token_hash) VALUES($1,$2,'fixture',$3)`, token, workspace, []byte(token))
	gatewayConfigExec(t, ctx, p.DB, `INSERT INTO agent_browser_leases(session_id,lease_id,request_id,token_id,workspace_id,
		manager_id,manager_epoch,registry_version,registry_sha256,workspace_context,authorization_revision,state,deadline_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,'fixture','fixture','{}',0,'opening',now()+interval '1 hour')`, session, NewID(), NewID(), token, workspace, manager, NewID())
	gatewayConfigExec(t, ctx, p.DB, `INSERT INTO gateway_browser_reservations(session_id,project_id,node_id)
		VALUES($1,'legacy-project',$2)`, session, manager)
	return session
}

func gatewayConfigExec(t *testing.T, ctx context.Context, db *sql.DB, statement string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, statement, args...); err != nil {
		t.Fatal(err)
	}
}

func gatewayConfigAssertSQL(t *testing.T, ctx context.Context, db *sql.DB, statement string, args ...any) {
	t.Helper()
	var ok bool
	if err := db.QueryRowContext(ctx, statement, args...).Scan(&ok); err != nil || !ok {
		t.Fatalf("database invariant failed (%v): %s", err, statement)
	}
}
