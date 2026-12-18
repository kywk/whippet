//go:build integration

package assembly

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// fixtureRouter routes each Workspace to one fixed source snapshot. Domain tests
// use it instead of a model provider: a managed (direct) route is claimed by a
// fixture Manager and an external route is pulled through MCP.
type fixtureRouter struct {
	mu     sync.Mutex
	routes map[string]agentaccess.RouteSnapshot
}

func (f *fixtureRouter) set(workspace string, snapshot agentaccess.RouteSnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.routes == nil {
		f.routes = map[string]agentaccess.RouteSnapshot{}
	}
	f.routes[workspace] = snapshot
}

func (f *fixtureRouter) clear(workspace string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.routes, workspace)
}

func (f *fixtureRouter) ResolveRoute(_ context.Context, _ *sql.Tx, req agentaccess.RouteRequest) (agentaccess.RouteSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.routes[req.WorkspaceID]
	if !ok {
		return agentaccess.RouteSnapshot{}, core.ErrAgentUnavailable
	}
	s.WorkspaceID, s.Role, s.Stage = req.WorkspaceID, req.Role, req.Stage
	return s, nil
}

func (f *fixtureRouter) RecordDispatch(ctx context.Context, tx *sql.Tx, runID string, r agentaccess.RouteSnapshot, digest string) (agentaccess.Dispatch, error) {
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_dispatches(run_id,workspace_id,role,source_id,source_version,source_kind,assignment_revision,execution,stage,request_digest)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, runID, r.WorkspaceID, r.Role, r.SourceID, r.SourceVersion, r.SourceKind, r.AssignmentRevision, r.Execution, string(r.Stage), digest)
	return agentaccess.Dispatch{RunID: runID, Route: r, RequestDigest: digest}, err
}

func (f *fixtureRouter) ReadDispatch(context.Context, interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, string) (agentaccess.Dispatch, error) {
	return agentaccess.Dispatch{}, core.ErrNotFound
}

var fixtureSources sync.Map // database name + source name -> source id

// fixtureSource returns a site-scope source of kind with the given engine, creating it once per database.
func fixtureSource(t *testing.T, ctx context.Context, p *services, kind, engine string) string {
	t.Helper()
	var db string
	if err := p.DB.QueryRowContext(ctx, `SELECT current_database()`).Scan(&db); err != nil {
		t.Fatal(err)
	}
	name := "fixture-" + kind + "-" + engine
	key := db + "/" + name
	if id, ok := fixtureSources.Load(key); ok {
		return id.(string)
	}
	id := core.NewID()
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO agent_sources(id,scope,kind,name,roles) VALUES($1,'site',$2,$3,'{workspace-setup,qa-author}')`, id, kind, name); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO agent_source_versions(source_id,version,engine) VALUES($1,1,$2)`, id, engine); err != nil {
		t.Fatal(err)
	}
	fixtureSources.Store(key, id)
	return id
}

func fixtureRouterOf(t *testing.T, p *services) *fixtureRouter {
	t.Helper()
	router, ok := p.AgentRouter.(*fixtureRouter)
	if !ok {
		return nil
	}
	return router
}

// configureTestAuthorTarget routes the Workspace's author work: engine "external"
// to an external (MCP pull) source, anything else to a managed direct source
// whose frozen engine is engine.
func configureTestAuthorTarget(t *testing.T, p *services, ctx context.Context, workspace, engine string) error {
	t.Helper()
	router := fixtureRouterOf(t, p)
	if router == nil {
		return nil // the test installed its own router and sources
	}
	snapshot := agentaccess.RouteSnapshot{SourceVersion: 1, AssignmentRevision: 1, Execution: agentaccess.ExecutionManaged}
	if engine == "external" {
		snapshot.SourceKind, snapshot.SourceID = agentaccess.KindExternal, fixtureSource(t, ctx, p, "external", "")
	} else {
		snapshot.SourceKind, snapshot.SourceID = agentaccess.KindDirect, fixtureSource(t, ctx, p, "direct", engine)
	}
	for _, role := range []string{"workspace-setup", "qa-author"} {
		if _, err := p.DB.ExecContext(ctx, `INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, snapshot.SourceID, workspace, role); err != nil {
			return err
		}
	}
	router.set(workspace, snapshot)
	return nil
}

// setFixtureEngine freezes engine for the Workspace's next managed author Run.
func setFixtureEngine(t *testing.T, p *services, ctx context.Context, workspace, engine string) {
	t.Helper()
	if err := configureTestAuthorTarget(t, p, ctx, workspace, engine); err != nil {
		t.Fatal(err)
	}
}

// claimFixtureAssignment lets a fixture Manager claim the next managed Run.
func claimFixtureAssignment(ctx context.Context, p *services, manager string, capacity int) (*rundomain.Assignment, error) {
	conn := p.Nodes.Connection(manager)
	var known bool
	if err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM managers WHERE id=$1)`, manager).Scan(&known); err != nil {
		return nil, err
	}
	if !known { // registering again would reset a worker revision the test recorded
		if err := p.Nodes.RegisterManager(ctx, manager, capacity); err != nil {
			return nil, err
		}
	}
	conn.ManagerID, conn.ManagedAuthor, conn.ManagedBrowser, conn.LastHeartbeat = manager, true, true, time.Now()
	p.Nodes.PublishHeartbeat(conn)
	return p.managerWork().Claim(ctx, manager, capacity)
}

func completeFixtureAssignment(ctx context.Context, p *services, manager, run, attempt string, result rundomain.Result) error {
	if err := p.RunService.Complete(ctx, manager, run, attempt, result); err != nil {
		return err
	}
	// The Manager reclaims the finished attempt's seat on its next heartbeat.
	return p.managerWork().ReleaseSlots(ctx, manager, nil)
}

func managedAuthorTestWorkspace(t *testing.T, ctx context.Context, p *services, name string) (workspacedomain.Workspace, error) {
	t.Helper()
	w, err := p.WorkspaceService.CreateWorkspace(ctx, name)
	if err != nil {
		return w, err
	}
	// Fixture identities: creation adds no implicit member.
	if _, err := p.DB.ExecContext(ctx, `INSERT INTO workspace_memberships(workspace_id,user_id,role) VALUES($1,$2,'workspace_admin'),($1,$3,'qa')`,
		w.ID, access.DevelopmentWorkspaceAdmin, access.DevelopmentQA); err != nil {
		return w, err
	}
	return w, configureTestAuthorTarget(t, p, ctx, w.ID, "builtin")
}

func enableSeedAuthorGateway(t *testing.T, ctx context.Context, p *services) context.Context {
	t.Helper()
	if err := configureTestAuthorTarget(t, p, ctx, admWorkspaceID, "builtin"); err != nil {
		t.Fatal(err)
	}
	return withActor(ctx, platformActor{user: access.PresentUser(access.DevelopmentAdmin, "Super Admin", core.SuperAdmin)})
}

// runFixtureBrowserLeases is kept for call-site symmetry: MCP opens task and
// anonymous browser leases directly, so there is no reconciler to run.
func runFixtureBrowserLeases(t *testing.T, ctx context.Context, p *services, manager string, engine *server.Engine) {
	t.Helper()
	conn := p.Nodes.Connection(manager)
	conn.ManagerID, conn.ManagedBrowser, conn.LastHeartbeat = manager, true, time.Now()
	p.Nodes.PublishHeartbeat(conn)
}
