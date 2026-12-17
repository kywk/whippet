//go:build integration

package agentaccess

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	serverdb "github.com/whippet/whippet/services/server/db"
	"github.com/whippet/whippet/services/server/internal/core"
)

func ptr[T any](v T) *T { return &v }

func extSource(t *testing.T, s *Service, ctx context.Context, name string, roles ...Role) Source {
	t.Helper()
	src, err := s.CreateSource(ctx, super, CreateSourceInput{Kind: KindExternal, Name: name, Enabled: true, Roles: roles})
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if CodeOf(err) != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func tx(t *testing.T, db *sql.DB, ctx context.Context) *sql.Tx {
	t.Helper()
	x, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Rollback() })
	return x
}

func TestEmptyBaselineHasNoSeedsAndChecksumIsStrict(t *testing.T) {
	db, ctx := newDB(t)
	for _, table := range []string{"platform_users", "workspaces", "workspace_memberships", "agent_sources", "role_defaults"} {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s seeded: %d %v", table, n, err)
		}
	}
	if err := serverdb.CheckSchemaVersion(ctx, db); err != nil {
		t.Fatal(err)
	}
	if !serverdb.MatchesBaseline(ctx, db, serverdb.ExpectedChecksum()) {
		t.Fatal("health probe rejects the clean baseline")
	}
	mustExec(t, db, `UPDATE flyway_schema_history SET checksum=checksum+1`)
	err := serverdb.CheckSchemaVersion(ctx, db)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("startup accepted a foreign checksum: %v", err)
	}
	if serverdb.MatchesBaseline(ctx, db, serverdb.ExpectedChecksum()) {
		t.Fatal("health accepted a foreign checksum")
	}
}

func TestTwoLevelAuthorizationAndRevocation(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	a, b := newWorkspace(t, db, "A"), newWorkspace(t, db, "B")
	src := extSource(t, s, ctx, "shared", RoleQAAuthor) // site cap: qa-author only

	set := func(ws string, role Role, id *string) (Assignments, error) {
		cur, _ := s.GetAssignments(ctx, ws)
		return s.SetAssignments(ctx, wsAdm, ws, cur.Revision, []AssignmentInput{{Role: role, SourceID: id}})
	}
	_, err := set(a, RoleQAAuthor, &src.ID)
	wantCode(t, err, "grant_revoked") // no workspace grant
	if err := s.SetGrants(ctx, super, src.ID, a, []Role{RoleQAAuthor, RoleWorkspaceSetup}); err != nil {
		t.Fatal(err)
	}
	_, err = set(a, RoleWorkspaceSetup, &src.ID)
	wantCode(t, err, "grant_revoked") // a grant cannot widen the site cap
	if _, err = set(a, RoleQAAuthor, &src.ID); err != nil {
		t.Fatal(err)
	}
	_, err = set(b, RoleQAAuthor, &src.ID)
	wantCode(t, err, "grant_revoked") // B never granted
	if v, _ := s.GetAssignments(ctx, b); v.Assignments[1].State != StateUnassigned {
		t.Fatalf("B sees A's assignment: %+v", v)
	}
	wantCode(t, s.SetGrants(ctx, Actor{ID: "x", Site: core.SiteAdmin}, src.ID, b, []Role{RoleQAAuthor}), "forbidden")
	_, err = s.CreateSource(ctx, wsAdm, CreateSourceInput{Kind: KindExternal, Name: "x", Roles: []Role{RoleQAAuthor}})
	wantCode(t, err, "forbidden")

	route := func(ws string) (RouteSnapshot, error) {
		x := tx(t, db, ctx)
		defer x.Rollback()
		return s.ResolveRoute(ctx, x, RouteRequest{WorkspaceID: ws, Role: RoleQAAuthor, Stage: "validate"})
	}
	snap, err := route(a)
	if err != nil || snap.SourceID != src.ID || snap.SourceVersion != 1 || snap.Execution != ExecutionManaged {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	if err := s.SetGrants(ctx, super, src.ID, a, nil); err != nil {
		t.Fatal(err)
	}
	_, err = route(a)
	wantCode(t, err, "grant_revoked")
	if v, _ := s.GetAssignments(ctx, a); v.Assignments[1].Usable || v.Assignments[1].Reason != "grant_revoked" {
		t.Fatalf("view still usable: %+v", v)
	}
	if err := s.SetGrants(ctx, super, src.ID, a, []Role{RoleQAAuthor}); err != nil {
		t.Fatal(err)
	}
	if _, err = route(a); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.GetSource(ctx, src.ID)
	if _, err = s.UpdateSource(ctx, super, src.ID, UpdateSourceInput{ExpectedRevision: cur.Revision, Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	_, err = route(a)
	wantCode(t, err, "grant_revoked")
	if _, err = set(a, RoleQAAuthor, nil); err != nil {
		t.Fatal(err)
	}
	_, err = route(a)
	wantCode(t, err, "not_configured")
}

func TestWorkspaceSourceStaysInItsWorkspace(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	a, b := newWorkspace(t, db, "A"), newWorkspace(t, db, "B")
	_, err := s.CreateSource(ctx, wsAdm, CreateSourceInput{WorkspaceID: &a, Kind: KindCorgi, Name: "c"})
	wantCode(t, err, "forbidden")
	direct := CreateSourceInput{WorkspaceID: &a, Kind: KindDirect, Name: "d", Enabled: true, Roles: []Role{RoleQAAuthor},
		Config: SourceConfig{Endpoint: "https://llm.example.test/v1", Protocol: "responses", Model: "m"}}
	_, err = s.CreateSource(ctx, wsAdm, direct)
	wantCode(t, err, "forbidden") // origin not approved
	if _, err = s.UpdatePolicy(ctx, super, 1, Policy{AllowedOrigins: []string{"https://llm.example.test"}, AllowWorkspaceDirect: true, AllowWorkspaceExternal: true}); err != nil {
		t.Fatal(err)
	}
	own, err := s.CreateSource(ctx, wsAdm, direct)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetAssignments(ctx, wsAdm, a, 0, []AssignmentInput{{Role: RoleQAAuthor, SourceID: &own.ID}}); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetAssignments(ctx, wsAdm, b, 0, []AssignmentInput{{Role: RoleQAAuthor, SourceID: &own.ID}})
	wantCode(t, err, "grant_revoked")
	if l, _ := s.ListSources(ctx, &b); len(l) != 0 {
		t.Fatalf("B lists A's private source: %+v", l)
	}
	if _, err = s.UpdatePolicy(ctx, super, 2, Policy{AllowWorkspaceExternal: true}); err != nil {
		t.Fatal(err)
	}
	x := tx(t, db, ctx)
	_, err = s.ResolveRoute(ctx, x, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor})
	wantCode(t, err, "grant_revoked")
}

func TestDefaultsCopiedWithoutGrantsAndNotRetroactive(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	setup, qa := extSource(t, s, ctx, "setup", RoleWorkspaceSetup), extSource(t, s, ctx, "qa", RoleQAAuthor)
	for role, id := range map[Role]string{RoleWorkspaceSetup: setup.ID, RoleQAAuthor: qa.ID} {
		if err := s.SetRoleDefault(ctx, super, role, ptr(id)); err != nil {
			t.Fatal(err)
		}
	}
	wantCode(t, s.SetRoleDefault(ctx, super, RoleQAAuthor, &setup.ID), "invalid_request")
	wantCode(t, s.SetRoleDefault(ctx, wsAdm, RoleQAAuthor, &qa.ID), "forbidden")

	ws := newWorkspace(t, db, "new")
	mustExec(t, db, `INSERT INTO source_grants(source_id,workspace_id,role) VALUES($1,$2,'qa-author')`, qa.ID, ws)
	x := tx(t, db, ctx)
	if err := s.CopyDefaults(ctx, x, ws, "creator"); err != nil {
		t.Fatal(err)
	}
	if err := x.Commit(); err != nil {
		t.Fatal(err)
	}
	v, _ := s.GetAssignments(ctx, ws)
	if v.Assignments[0].Role != RoleWorkspaceSetup || v.Assignments[0].State != StatePendingSetup || v.Assignments[0].SourceID != "" {
		t.Fatalf("unauthorised default must be pending_setup: %+v", v.Assignments[0])
	}
	if v.Assignments[1].State != StateAssigned || v.Assignments[1].SourceID != qa.ID || !v.Assignments[1].Usable {
		t.Fatalf("authorised default must be copied: %+v", v.Assignments[1])
	}
	var grants, policies int
	db.QueryRow(`SELECT count(*) FROM source_grants WHERE workspace_id=$1`, ws).Scan(&grants)
	db.QueryRow(`SELECT count(*) FROM execution_policies WHERE workspace_id=$1`, ws).Scan(&policies)
	if grants != 1 || policies != 0 {
		t.Fatalf("copy created grants/policies: %d/%d", grants, policies)
	}
	other := extSource(t, s, ctx, "qa2", RoleQAAuthor)
	if err := s.SetRoleDefault(ctx, super, RoleQAAuthor, &other.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ = s.GetAssignments(ctx, ws); v.Assignments[1].SourceID != qa.ID {
		t.Fatalf("default change was retroactive: %+v", v.Assignments[1])
	}
	empty := newWorkspace(t, db, "none")
	if v, _ = s.GetAssignments(ctx, empty); v.Assignments[0].State != StateUnassigned {
		t.Fatalf("%+v", v)
	}
}

func TestConcurrentReassignmentSingleWinnerAndVersionsImmutable(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	ws := newWorkspace(t, db, "A")
	var ids []string
	for i := 0; i < 6; i++ {
		src := extSource(t, s, ctx, "s"+string(rune('a'+i)), RoleQAAuthor)
		if err := s.SetGrants(ctx, super, src.ID, ws, []Role{RoleQAAuthor}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, src.ID)
	}
	rev := func() int64 { v, _ := s.GetAssignments(ctx, ws); return v.Revision }
	base := rev()
	var wg sync.WaitGroup
	results := make([]error, len(ids))
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = s.SetAssignments(ctx, wsAdm, ws, base, []AssignmentInput{{Role: RoleQAAuthor, SourceID: &ids[i]}})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range results {
		if err == nil {
			ok++
		} else {
			wantCode(t, err, "revision_conflict")
		}
	}
	if ok != 1 || rev() != base+1 {
		t.Fatalf("winners=%d revision=%d", ok, rev())
	}
	src := extSource(t, s, ctx, "dir", RoleQAAuthor)
	if _, err := db.ExecContext(ctx, `UPDATE agent_source_versions SET model='x' WHERE source_id=$1`, src.ID); err == nil {
		t.Fatal("version row was mutated")
	}
	_, err := s.UpdateSource(ctx, super, src.ID, UpdateSourceInput{ExpectedRevision: src.Revision + 5, Enabled: ptr(true)})
	wantCode(t, err, "revision_conflict")
}

func TestRouteSnapshotDispatchIdempotencyAndDelegation(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	a, b := newWorkspace(t, db, "A"), newWorkspace(t, db, "B")
	src := extSource(t, s, ctx, "ext", RoleQAAuthor)
	_ = s.SetGrants(ctx, super, src.ID, a, []Role{RoleQAAuthor})
	cur, _ := s.GetAssignments(ctx, a)
	if _, err := s.SetAssignments(ctx, wsAdm, a, cur.Revision, []AssignmentInput{{Role: RoleQAAuthor, SourceID: &src.ID}}); err != nil {
		t.Fatal(err)
	}
	runID := newRun(t, db, a)
	digest := "sha256:" + strings.Repeat("a", 64)

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			x, err := db.BeginTx(ctx, nil)
			if err != nil {
				errs[i] = err
				return
			}
			defer x.Rollback()
			snap, err := s.ResolveRoute(ctx, x, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor, Stage: "validate"})
			if err == nil {
				_, err = s.RecordDispatch(ctx, x, runID, snap, digest)
			}
			if err == nil {
				err = x.Commit()
			}
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("duplicate create must be idempotent: %v", err)
		}
	}
	var rows int
	db.QueryRow(`SELECT count(*) FROM agent_dispatches`).Scan(&rows)
	if rows != 1 {
		t.Fatalf("rows=%d", rows)
	}
	x := tx(t, db, ctx)
	snap, _ := s.ResolveRoute(ctx, x, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor})
	_, err := s.RecordDispatch(ctx, x, runID, snap, "sha256:"+strings.Repeat("b", 64))
	wantCode(t, err, "idempotency_conflict")
	other := snap
	other.WorkspaceID = b
	_, err = s.RecordDispatch(ctx, x, runID, other, digest)
	wantCode(t, err, "not_found")

	x.Rollback() // source rows stay share-locked until the task transaction ends
	if _, err := s.UpdateSource(ctx, super, src.ID, UpdateSourceInput{ExpectedRevision: 1, Config: &SourceConfig{Extra: []byte(`{"k":1}`)}}); err != nil {
		t.Fatal(err)
	}
	d, err := s.ReadDispatch(ctx, db, runID)
	if err != nil || d.Route.SourceVersion != 1 || d.Route.SourceID != src.ID {
		t.Fatalf("%+v %v", d, err)
	}
	x2 := tx(t, db, ctx)
	if n, _ := s.ResolveRoute(ctx, x2, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor}); n.SourceVersion != 2 {
		t.Fatalf("new tasks must use v2: %+v", n)
	}

	inst, pol := core.NewID(), core.NewID()
	mustExec(t, db, `INSERT INTO agent_instances(id,source_id,installation_id,credential_hash,roles,workspace_ids) VALUES($1,$2,'i1','\x01',ARRAY['qa-author'],ARRAY[$3]::uuid[])`, inst, src.ID, a)
	mustExec(t, db, `INSERT INTO execution_policies(id,workspace_id,instance_id,revision,stages) VALUES($1,$2,$3,3,ARRAY['script_trial'])`, pol, a, inst)
	x3a := tx(t, db, ctx)
	_, err = s.ResolveRoute(ctx, x3a, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor, Stage: "script_trial", InstanceID: inst})
	wantCode(t, err, "not_configured") // no valid probe: delegation refused, no automatic switch
	x3a.Rollback()
	if err := TestSeedValidProbe(ctx, db, a, inst); err != nil {
		t.Fatal(err)
	}
	x3 := tx(t, db, ctx)
	snap, err = s.ResolveRoute(ctx, x3, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor, Stage: "script_trial", InstanceID: inst})
	if err != nil || snap.Execution != ExecutionDelegated || snap.PolicyRevision != 3 || snap.PolicyID != pol {
		t.Fatalf("%+v %v", snap, err)
	}
	_, err = s.ResolveRoute(ctx, x3, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor, Stage: "explore", InstanceID: inst})
	wantCode(t, err, "grant_revoked")
	x2.Rollback()
	x3.Rollback() // the route share-locks the instance row until the task transaction ends
	mustExec(t, db, `UPDATE agent_instances SET revoked_at=now() WHERE id=$1`, inst)
	x4 := tx(t, db, ctx)
	_, err = s.ResolveRoute(ctx, x4, RouteRequest{WorkspaceID: a, Role: RoleQAAuthor, Stage: "script_trial", InstanceID: inst})
	wantCode(t, err, "grant_revoked")
}

func TestApplyPolicyIsAtomic(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	ws := newWorkspace(t, db, "A")
	src := extSource(t, s, ctx, "qa", RoleQAAuthor)
	good := PolicyBundle{Policy: Policy{AllowWorkspaceDirect: true}, Defaults: map[Role]*string{RoleQAAuthor: &src.ID},
		Grants: []GrantSet{{SourceID: src.ID, WorkspaceID: ws, Roles: []Role{RoleQAAuthor}}}}
	bad := good
	bad.Policy.AllowWorkspaceDirect = false // schema default is true
	bad.Grants = append([]GrantSet{}, good.Grants...)
	bad.Grants = append(bad.Grants, GrantSet{SourceID: src.ID, WorkspaceID: core.NewID(), Roles: []Role{RoleQAAuthor}}) // unknown workspace
	_, err := s.ApplyPolicy(ctx, super, 1, bad)
	wantCode(t, err, "not_found")
	if p, _ := s.GetPolicy(ctx); p.Revision != 1 || !p.AllowWorkspaceDirect {
		t.Fatalf("partial write survived: %+v", p)
	}
	if d, _ := s.ListRoleDefaults(ctx); len(d) != 0 {
		t.Fatalf("default survived: %+v", d)
	}
	if _, err = s.ApplyPolicy(ctx, super, 9, good); CodeOf(err) != "revision_conflict" {
		t.Fatalf("stale revision: %v", err)
	}
	p, err := s.ApplyPolicy(ctx, super, 1, good)
	if err != nil || p.Revision != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if g, _ := s.ListGrants(ctx, src.ID); len(g) != 1 {
		t.Fatalf("grants: %+v", g)
	}
}

func TestReceiptsAreIdempotentPerScope(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	ws := newWorkspace(t, db, "A")
	other := newWorkspace(t, db, "B")
	sc := ReceiptScope{PrincipalKind: "user", PrincipalID: "u1", WorkspaceID: &ws, Action: "assign", RequestID: "op-1"}
	calls := 0
	do := func(sc ReceiptScope, body string) (Receipt, error) {
		return s.WithReceipt(ctx, sc, []byte(body), func(*sql.Tx) (json.RawMessage, error) {
			calls++
			return json.RawMessage(`{"n":` + string(rune('0'+calls)) + `}`), nil
		})
	}
	first, err := do(sc, "body")
	if err != nil || first.Replayed {
		t.Fatalf("%+v %v", first, err)
	}
	again, err := do(sc, "body")
	if err != nil || !again.Replayed || again.ID != first.ID || !sameJSON(again.Result, first.Result) || calls != 1 {
		t.Fatalf("replay: %+v %v calls=%d", again, err, calls)
	}
	_, err = do(sc, "different")
	wantCode(t, err, "idempotency_conflict")
	// Another workspace or principal with the same requestId is a separate scope.
	sc2 := sc
	sc2.WorkspaceID = &other
	if r, err := do(sc2, "different"); err != nil || r.Replayed {
		t.Fatalf("%+v %v", r, err)
	}
	// A failed command leaves no receipt, so it may be retried.
	sc3 := sc
	sc3.RequestID = "op-2"
	if _, err := s.WithReceipt(ctx, sc3, []byte("x"), func(*sql.Tx) (json.RawMessage, error) { return nil, errInvalid("boom") }); err == nil {
		t.Fatal("expected failure")
	}
	if r, err := do(sc3, "x"); err != nil || r.Replayed {
		t.Fatalf("%+v %v", r, err)
	}
	// Concurrent same-key calls execute once.
	sc4 := sc
	sc4.RequestID = "op-3"
	var wg sync.WaitGroup
	var mu sync.Mutex
	runs := 0
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.WithReceipt(ctx, sc4, []byte("c"), func(*sql.Tx) (json.RawMessage, error) {
				mu.Lock()
				runs++
				mu.Unlock()
				return json.RawMessage(`{}`), nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if runs != 1 {
		t.Fatalf("command ran %d times", runs)
	}
}

func TestSourceHealthPersists(t *testing.T) {
	db, ctx := newDB(t)
	s := NewService(db)
	src := extSource(t, s, ctx, "h", RoleQAAuthor)
	if h, _ := s.ReadHealth(ctx, src.ID); h.Status != "unknown" {
		t.Fatalf("%+v", h)
	}
	h, err := s.RecordHealth(ctx, super, src.ID, "failed", []ProbeCheck{{Name: "model", Status: "failed", Detail: "credential"}}, "credential rejected", "tr-1")
	if err != nil || h.Status != "failed" || h.SourceVersion != 1 || len(h.Checks) != 1 {
		t.Fatalf("%+v %v", h, err)
	}
	wantCode(t, func() error { _, e := s.RecordHealth(ctx, wsAdm, src.ID, "ok", nil, "", ""); return e }(), "forbidden")
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && func() bool { p, _ := json.Marshal(x); q, _ := json.Marshal(y); return string(p) == string(q) }()
}
