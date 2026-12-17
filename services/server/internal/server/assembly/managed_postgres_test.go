//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/modelchannel"
	managernode "github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// fakeRouter stands in for the AA-01 service: it resolves one fixed snapshot
// and records it in agent_dispatches exactly like the real RecordDispatch.
type fakeRouter struct {
	snapshot agentaccess.RouteSnapshot
	err      error
}

func (f *fakeRouter) ResolveRoute(_ context.Context, _ *sql.Tx, req agentaccess.RouteRequest) (agentaccess.RouteSnapshot, error) {
	if f.err != nil {
		return agentaccess.RouteSnapshot{}, f.err
	}
	s := f.snapshot
	s.WorkspaceID, s.Role, s.Stage = req.WorkspaceID, req.Role, req.Stage
	return s, nil
}

func (f *fakeRouter) RecordDispatch(ctx context.Context, tx *sql.Tx, runID string, r agentaccess.RouteSnapshot, digest string) (agentaccess.Dispatch, error) {
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_dispatches(run_id,workspace_id,role,source_id,source_version,source_kind,assignment_revision,execution,stage,request_digest)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, runID, r.WorkspaceID, r.Role, r.SourceID, r.SourceVersion, r.SourceKind, r.AssignmentRevision, r.Execution, string(r.Stage), digest)
	return agentaccess.Dispatch{RunID: runID, Route: r, RequestDigest: digest}, err
}

func (f *fakeRouter) ReadDispatch(context.Context, interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, string) (agentaccess.Dispatch, error) {
	return agentaccess.Dispatch{}, core.ErrNotFound
}

type managedFixture struct {
	p        *services
	ctx      context.Context
	ws       workspacedomain.Workspace
	source   string
	provider *httptest.Server
	hits     *int
	router   *fakeRouter
}

func newManagedFixture(t *testing.T) *managedFixture {
	t.Helper()
	p, ctx := workspaceTestDB(t)
	ctx = withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})
	ws, err := p.WorkspaceService.CreateWorkspace(ctx, "Managed direct")
	if err != nil {
		t.Fatal(err)
	}
	vault, err := workspacedomain.NewSecretVault("QkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkI=")
	if err != nil {
		t.Fatal(err)
	}
	hits := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		io.Copy(io.Discard, r.Body)
		if r.Header.Get("Authorization") != "Bearer sk-managed-test" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "c1", "model": "m", "choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": `{"message":"完成"}`}}}})
	}))
	t.Cleanup(provider.Close)
	source, secret := core.NewID(), core.NewID()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := p.DB.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO agent_sources(id,scope,kind,name,roles) VALUES($1,'site','direct','direct-fixture','{workspace-setup,qa-author}')`, source)
	exec(`INSERT INTO agent_source_versions(source_id,version,endpoint,protocol,model,engine,credential_ref) VALUES($1,1,$2,'chat_completions','m','builtin',$3)`, source, provider.URL+"/v1", secret)
	nonce, sealed, err := vault.SealModelKey(modelchannel.KeyAAD(source, secret), "sk-managed-test")
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO agent_source_secrets(secret_ref,source_id,secret_version,nonce,ciphertext) VALUES($1,$2,1,$3,$4)`, secret, source, nonce, sealed)
	for _, role := range []string{"workspace-setup", "qa-author"} {
		exec(`INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,$3)`, source, ws.ID, role)
	}
	exec(`UPDATE agent_policy SET allowed_origins=$1`, "{"+provider.URL+"/v1}")
	router := &fakeRouter{snapshot: agentaccess.RouteSnapshot{SourceID: source, SourceVersion: 1, SourceKind: agentaccess.KindDirect, Execution: agentaccess.ExecutionManaged, AssignmentRevision: 1}}
	p.AgentRouter = router
	p.WithAuthor()
	store := modelchannel.PGStore{DB: p.DB, Keys: vault, ToolLimits: p.managedLimits}
	p.ManagedStore, p.ManagedRelay = &store, &modelchannel.Relay{Store: store}
	return &managedFixture{p: p, ctx: ctx, ws: ws, source: source, provider: provider, hits: &hits, router: router}
}

// registerManager registers the single deployment-token Manager on first use
// and republishes its advertised capability each time.
func (f *managedFixture) registerManager(t *testing.T, id string, managed bool) {
	t.Helper()
	if f.p.Nodes.Connection(id).ManagerID == "" {
		if err := f.p.Nodes.RegisterManager(f.ctx, id, 1); err != nil {
			t.Fatal(err)
		}
	}
	f.p.Nodes.PublishHeartbeat(managernode.Connection{ManagerID: id, ManagedAuthor: managed, LastHeartbeat: time.Now()})
}

func (f *managedFixture) addWorkspace(t *testing.T, name string) workspacedomain.Workspace {
	t.Helper()
	ws, err := f.p.WorkspaceService.CreateWorkspace(f.ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"workspace-setup", "qa-author"} {
		if _, err := f.p.DB.ExecContext(f.ctx, `INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,$3)`, f.source, ws.ID, role); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

func (f *managedFixture) interview(t *testing.T, ws workspacedomain.Workspace, text string) rundomain.Run {
	t.Helper()
	w, err := f.p.WorkspaceService.Workspace(f.ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := f.p.AuthorService.CreateWorkspaceAuthor(f.ctx, ws.ID, text, w.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}
	return sub.Run
}

// Without any Corgi configuration, the interview, claim, model relay and
// completion all work; Corgi tables stay empty.
func TestPostgresManagedDirectAuthorWithoutCorgi(t *testing.T) {
	f := newManagedFixture(t)
	p, ctx := f.p, f.ctx
	if p.Corgi.Configured() {
		t.Fatal("fixture must not configure Corgi")
	}
	run := f.interview(t, f.ws, "請確認合成測試的範圍。")
	var corgiRows, managedRows int
	var overlay string
	if err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM gateway_author_dispatches), count(*), coalesce(max(remote->'authorSnapshot'->'companyAgent'->>'harness'),'') FROM agent_dispatches WHERE run_id=$1`, run.ID).Scan(&corgiRows, &managedRows, &overlay); err != nil {
		t.Fatal(err)
	}
	if corgiRows != 0 || managedRows != 1 || overlay != "builtin" {
		t.Fatalf("corgi=%d managed=%d harness=%q", corgiRows, managedRows, overlay)
	}

	// A Manager that does not advertise managedAuthor never claims it.
	f.registerManager(t, "managed-manager", false)
	if a, err := p.managerWork().Claim(ctx, "managed-manager", 1); err != nil || a != nil {
		t.Fatalf("plain manager claimed managed work: %v %v", a, err)
	}
	// An external or Corgi route is not claimable by a local Manager.
	for _, kind := range []string{"external", "corgi"} {
		if _, err := p.DB.ExecContext(ctx, `UPDATE agent_dispatches SET source_kind=$2 WHERE run_id=$1`, run.ID, kind); err != nil {
			t.Fatal(err)
		}
		f.registerManager(t, "managed-manager", true)
		if a, err := p.managerWork().Claim(ctx, "managed-manager", 1); err != nil || a != nil {
			t.Fatalf("%s route claimed locally: %v %v", kind, a, err)
		}
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE agent_dispatches SET source_kind='direct' WHERE run_id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}

	a, err := p.managerWork().Claim(ctx, "managed-manager", 1)
	if err != nil || a == nil {
		var status, reason string
		_ = p.DB.QueryRowContext(ctx, `SELECT status,coalesce(error,'') FROM runs WHERE id=$1`, run.ID).Scan(&status, &reason)
		t.Fatalf("managed manager did not claim: %v (run %s %s)", err, status, reason)
	}
	if !a.Managed || a.Gateway || a.Author == nil || a.Author.CompanyAgent == nil || a.Author.CompanyAgent.Harness != "builtin" ||
		a.Author.Runtime == nil || a.Author.Runtime.Engine != "builtin" {
		t.Fatalf("assignment: managed=%v gateway=%v", a.Managed, a.Gateway)
	}
	wire := core.JSONText(server.DispatchFor(*a).Payload)
	if !strings.Contains(wire, `"agentGateway":true`) || !strings.Contains(wire, `"managedModel":true`) || strings.Contains(wire, "sk-managed-test") {
		t.Fatalf("wire payload: %s", wire)
	}

	// Capacity 1: a second managed run waits while the first is unreclaimed.
	f.interview(t, f.addWorkspace(t, "Managed direct two"), "再確認另一個範圍。")
	if b, err := p.managerWork().Claim(ctx, "managed-manager", 1); err != nil || b != nil {
		t.Fatalf("second run claimed at capacity 1: %v %v", b, err)
	}

	// Model relay: only the bound attempt of the bound Manager, key stays on the Server.
	relay := p.ManagedRelay
	body := json.RawMessage(`{"messages":[{"role":"system","content":"s"},{"role":"user","content":"u"}],"stream":false,"max_completion_tokens":256}`)
	rid := core.NewID()
	if _, err := relay.Model(ctx, "other-manager", a.ID, a.AttemptID, rid, body); !errors.Is(err, modelchannel.ErrNoAttempt) {
		t.Fatalf("foreign manager: %v", err)
	}
	out, err := relay.Model(ctx, "managed-manager", a.ID, a.AttemptID, rid, body)
	if err != nil || !strings.Contains(string(out), "完成") || *f.hits != 1 || strings.Contains(string(out), "sk-managed-test") {
		t.Fatalf("relay: %s %v hits=%d", out, err, *f.hits)
	}
	// Revoking the grant stops model use at once.
	if _, err := p.DB.ExecContext(ctx, `DELETE FROM source_grants WHERE source_id=$1 AND workspace_id=$2`, f.source, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := relay.Model(ctx, "managed-manager", a.ID, a.AttemptID, core.NewID(), body); !errors.Is(err, modelchannel.ErrNoAttempt) || *f.hits != 1 {
		t.Fatalf("revoked grant still served: %v hits=%d", err, *f.hits)
	}

	// The sweeper cancels the in-flight Run of the revoked grant (and only it).
	if err := p.cancelRevokedManaged(ctx); err != nil {
		t.Fatal(err)
	}
	var live, other string
	_ = p.DB.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, a.ID).Scan(&live)
	_ = p.DB.QueryRowContext(ctx, `SELECT status FROM runs WHERE id<>$1 AND kind='author'`, a.ID).Scan(&other)
	if live != "cancelling" || other != "queued" {
		t.Fatalf("revoked run=%s untouched run=%s", live, other)
	}
	// Cancelling without reclaim keeps the seat; a failed result never becomes success.
	if b, err := p.managerWork().Claim(ctx, "managed-manager", 1); err != nil || b != nil {
		t.Fatalf("cancelling attempt released its seat early: %v %v", b, err)
	}
	if err := p.RunService.Complete(ctx, "managed-manager", a.ID, a.AttemptID, rundomain.Result{Status: "failed", Error: "provider_failed"}); err != nil {
		t.Logf("complete after cancel: %v", err)
	}
	var status string
	if err := p.DB.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, a.ID).Scan(&status); err != nil || status == "succeeded" {
		t.Fatalf("status=%s %v", status, err)
	}
}

// Not configured: a route error is returned instead of a Corgi error, and no Run is created.
func TestPostgresManagedRouteMissingIsReported(t *testing.T) {
	f := newManagedFixture(t)
	f.router.err = &agentaccess.Error{Code: "not_configured", Status: 409}
	w, err := f.p.WorkspaceService.Workspace(f.ctx, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.p.AuthorService.CreateWorkspaceAuthor(f.ctx, f.ws.ID, "請確認合成測試的範圍。", w.Revision, 0)
	if agentaccess.CodeOf(err) != "not_configured" || errors.Is(err, corgi.ErrUnavailable) {
		t.Fatalf("error = %v", err)
	}
	var runs int
	if err := f.p.DB.QueryRowContext(f.ctx, `SELECT count(*) FROM runs WHERE workspace_id=$1`, f.ws.ID).Scan(&runs); err != nil || runs != 0 {
		t.Fatalf("runs=%d %v", runs, err)
	}
}

// D1 regression: message acceptance and processing need no workspace_gateway_configs
// row when the route is a managed direct source (workspace and test targets).
func TestPostgresManagedMessagesWithoutCorgiRows(t *testing.T) {
	f := newManagedFixture(t)
	p, ctx := f.p, f.ctx
	var rows int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM workspace_gateway_configs`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("fixture has %d Corgi config rows: %v", rows, err)
	}
	w, err := p.WorkspaceService.Workspace(ctx, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	grant := func(op core.WorkspaceAccess) context.Context {
		return core.WithWorkspaceGrant(ctx, core.WorkspaceGrant{WorkspaceID: f.ws.ID, Operation: op, Permissions: access.PermissionsForWorkspace(core.SuperAdmin, "")})
	}
	receipt, err := p.AuthorService.AcceptMessage(grant(core.ManageSettings), core.NewID(), author.MessageInput{TargetID: f.ws.ID, Content: "請確認合成測試的範圍。", Revision: w.Revision})
	if err != nil {
		t.Fatalf("workspace message without Corgi rows: %v", err)
	}
	if receipt.RequestID == "" {
		t.Fatal("no receipt")
	}
	item, err := p.TestcaseService.CreateTest(ctx, f.ws.ID, "Managed test", "")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := p.TestcaseService.StartEditingSession(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.AuthorService.AcceptMessage(grant(core.UseTests), core.NewID(), author.MessageInput{TargetID: item.ID, SessionID: session.ID, Content: "請驗證頁面的標題。", Revision: session.Draft.Revision}); err != nil {
		t.Fatalf("test message without Corgi rows: %v", err)
	}
	for i := 0; i < 4; i++ {
		if _, err := p.AuthorService.ProcessMessage(ctx); err != nil {
			t.Fatalf("process: %v", err)
		}
	}
	var dispatches int
	if err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM agent_dispatches WHERE workspace_id=$1`, f.ws.ID).Scan(&dispatches); err != nil || dispatches == 0 {
		t.Fatalf("processing produced no managed dispatch: %d %v", dispatches, err)
	}
	if err := p.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM workspace_gateway_configs)+(SELECT count(*) FROM gateway_author_dispatches)`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("Corgi rows appeared: %d %v", rows, err)
	}
}
