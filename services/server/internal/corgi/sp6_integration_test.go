//go:build integration

package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// upstreamCount asks the real Gateway (directly, not through the fault proxy)
// how many subprojects exist for a workspace's external id.
func (e *env) upstreamCount(t *testing.T, ws string) int {
	t.Helper()
	o := corgisdk.Options{Endpoint: e.up.Endpoint, APIKey: e.up.Token, Projects: []string{e.up.Parent}, AllowInsecureHTTP: true}
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	sc, err := corgisdk.NewSubprojectClient(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	page, err := sc.ListSubprojects(ctx, corgisdk.ListSubprojectsQuery{ExternalProjectID: ExternalProjectID(ws)})
	if err != nil {
		t.Fatal(err)
	}
	return len(page.Subprojects)
}

func (e *env) link(t *testing.T, ws string) Link {
	t.Helper()
	l, err := linkStore{e.db}.Read(e.ctx, e.db, ws)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (e *env) links(t *testing.T) int {
	var n int
	if err := e.db.QueryRowContext(e.ctx, `SELECT count(*) FROM corgi_links`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// T14: two roles chosen together create one subproject; repeats reuse the intent.
func TestTwoRolesShareOneSubproject(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	defer m.Close()
	ws := e.workspace(t, "shop")
	e.assign(t, ws, &e.corgi.ID, &e.corgi.ID)
	first, created, err := m.RecordIntent(e.ctx, ws)
	if err != nil || !created || first.Status != LinkCreating || first.ProjectID != "" {
		t.Fatalf("intent: %+v created=%v err=%v", first, created, err)
	}
	if e.proxy.count("POST create") != 0 {
		t.Fatal("RecordIntent called the upstream")
	}
	again, created, err := m.RecordIntent(e.ctx, ws)
	if err != nil || created || again.LinkID != first.LinkID || again.CreateKey != first.CreateKey {
		t.Fatalf("second intent must reuse the first: %+v created=%v err=%v", again, created, err)
	}
	if err := m.Process(e.ctx); err != nil {
		t.Fatal(err)
	}
	l := e.link(t, ws)
	if !strings.HasPrefix(l.ProjectID, "prj_") || l.Status != LinkPendingSet || l.ExternalProjectID != "whippet-"+ws {
		t.Fatalf("created link: %+v", l)
	}
	if e.links(t) != 1 || e.upstreamCount(t, ws) != 1 || e.proxy.count("POST create") != 1 {
		t.Fatalf("links=%d upstream=%d creates=%d", e.links(t), e.upstreamCount(t, ws), e.proxy.count("POST create"))
	}
	// A second pass must not create anything.
	if err := m.Process(e.ctx); err != nil || e.proxy.count("POST create") != 1 {
		t.Fatalf("reprocess created again: %v", err)
	}
}

// T14: two workspaces, two subprojects, even with two managers racing.
func TestTwoWorkspacesTwoSubprojectsUnderRace(t *testing.T) {
	e := newEnv(t)
	a, b := e.workspace(t, "alpha"), e.workspace(t, "beta")
	e.assign(t, a, &e.corgi.ID, nil)
	e.assign(t, b, nil, &e.corgi.ID)
	m1, m2 := e.manager(), e.manager()
	defer m1.Close()
	defer m2.Close()
	if err := m1.EnsureIntents(e.ctx); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, m := range []*Subprojects{m1, m2, m1, m2} {
		wg.Add(1)
		go func(m *Subprojects) { defer wg.Done(); _ = m.Process(e.ctx) }(m)
	}
	wg.Wait()
	la, lb := e.link(t, a), e.link(t, b)
	if la.ProjectID == "" || lb.ProjectID == "" || la.ProjectID == lb.ProjectID {
		t.Fatalf("want two distinct subprojects: %q %q", la.ProjectID, lb.ProjectID)
	}
	if e.upstreamCount(t, a) != 1 || e.upstreamCount(t, b) != 1 {
		t.Fatal("racing managers created duplicates upstream")
	}
	if e.proxy.count("POST create") != 2 {
		t.Fatalf("creates=%d want 2 (one per workspace)", e.proxy.count("POST create"))
	}
}

// T14: workspaces that never choose Corgi get no link and no subproject.
func TestUnselectedWorkspaceHasNoSubproject(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	defer m.Close()
	ws := e.workspace(t, "plain")
	e.assign(t, ws, &e.ext.ID, &e.ext.ID)
	if _, _, err := m.RecordIntent(e.ctx, ws); !errors.Is(err, ErrNoCorgiAssignment) {
		t.Fatalf("want ErrNoCorgiAssignment, got %v", err)
	}
	if err := m.EnsureIntents(e.ctx); err != nil {
		t.Fatal(err)
	}
	_ = m.Process(e.ctx)
	if e.links(t) != 0 || e.upstreamCount(t, ws) != 0 || e.proxy.count("POST create") != 0 {
		t.Fatal("unselected workspace produced a link or subproject")
	}
	if _, err := m.Reconcile(e.ctx, ws); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("reconcile without intent must not create: %v", err)
	}
}

// T14: the response of the creation is lost and Whippet restarts; the original
// request is looked up, never re-created.
func TestLostCreateResponseThenRestart(t *testing.T) {
	e := newEnv(t)
	m1 := e.manager()
	ws := e.workspace(t, "restart")
	e.assign(t, ws, &e.corgi.ID, &e.corgi.ID)
	if _, _, err := m1.RecordIntent(e.ctx, ws); err != nil {
		t.Fatal(err)
	}
	key := e.link(t, ws).CreateKey
	// The Gateway really creates the child, but neither the create response nor
	// the follow-up lookup reaches Whippet.
	e.proxy.set("POST create", &fault{drop: true, left: -1})
	e.proxy.set("GET list", &fault{drop: true, left: -1})
	_ = m1.Process(e.ctx)
	l := e.link(t, ws)
	if l.ProjectID != "" || l.Status != LinkCreating || l.Runtime.LastError != "unknown_result" || l.Runtime.RetryAt == nil {
		t.Fatalf("unknown result must stay pending: %+v", l)
	}
	if e.upstreamCount(t, ws) != 1 {
		t.Fatal("the Gateway should hold exactly the one child it created")
	}
	// Simulate a crash before even the first response could be recorded.
	mustExec(t, e.db, `UPDATE corgi_links SET create_payload=jsonb_set(create_payload,'{runtime}','{"claimUntil":"2000-01-01T00:00:00Z"}'::jsonb) WHERE workspace_id=$1`, ws)
	m1.Close() // restart
	e.proxy.set("POST create", nil)
	e.proxy.set("GET list", nil)
	creates := e.proxy.count("POST create")
	m2 := e.manager()
	defer m2.Close()
	got, err := m2.Reconcile(e.ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProjectID == "" || got.CreateKey != key || got.Status != LinkPendingSet {
		t.Fatalf("restart must adopt the existing child with the same key: %+v", got)
	}
	if e.proxy.count("POST create") != creates {
		t.Fatal("restart re-sent a create instead of looking the child up")
	}
	if e.upstreamCount(t, ws) != 1 {
		t.Fatal("duplicate subproject after restart")
	}
}

// T14: removing every assignment keeps the mapping; choosing Corgi again reuses it.
func TestUnassignKeepsMappingAndReselectReuses(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	defer m.Close()
	ws := e.workspace(t, "toggle")
	e.assign(t, ws, &e.corgi.ID, &e.corgi.ID)
	if _, _, err := m.RecordIntent(e.ctx, ws); err != nil {
		t.Fatal(err)
	}
	_ = m.Process(e.ctx)
	before := e.link(t, ws)
	e.assign(t, ws, nil, nil)
	_ = m.EnsureIntents(e.ctx)
	_ = m.Process(e.ctx)
	_ = m.RefreshStatuses(e.ctx)
	mid := e.link(t, ws)
	if mid.ProjectID != before.ProjectID || mid.CreateKey != before.CreateKey {
		t.Fatalf("mapping changed after unassign: %+v", mid)
	}
	e.assign(t, ws, &e.ext.ID, &e.corgi.ID)
	again, created, err := m.RecordIntent(e.ctx, ws)
	if err != nil || created || again.ProjectID != before.ProjectID || again.LinkID != before.LinkID {
		t.Fatalf("reselect must reuse: %+v created=%v err=%v", again, created, err)
	}
	if e.proxy.count("POST create") != 1 || e.upstreamCount(t, ws) != 1 || e.links(t) != 1 {
		t.Fatalf("reselect rebuilt: creates=%d", e.proxy.count("POST create"))
	}
}

// T14: 429 keeps the original key; 404, 403 and 409 are not blindly re-sent;
// an unrelated source stays routable throughout.
func TestUpstreamFailuresDoNotRebuildAndOtherSourceStaysUsable(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	defer m.Close()
	ws := e.workspace(t, "faults")
	e.assign(t, ws, &e.corgi.ID, &e.ext.ID)
	l0, _, err := m.RecordIntent(e.ctx, ws)
	if err != nil {
		t.Fatal(err)
	}

	routeOK := func() {
		t.Helper()
		tx, err := e.db.BeginTx(e.ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		snap, err := e.svc.ResolveRoute(e.ctx, tx, agentaccess.RouteRequest{WorkspaceID: ws, Role: agentaccess.RoleQAAuthor, Stage: "explore"})
		if err != nil || snap.SourceKind != agentaccess.KindExternal {
			t.Fatalf("external source must stay routable: %+v %v", snap, err)
		}
	}

	// 429 with Retry-After: stays creating with the same key, no second create.
	e.proxy.set("POST create", &fault{status: 429, retryAfter: "2", left: -1})
	_ = m.Process(e.ctx)
	l := e.link(t, ws)
	if l.Status != LinkCreating || l.Runtime.LastError != "rate_limited" || l.Runtime.RetryAt == nil || l.CreateKey != l0.CreateKey {
		t.Fatalf("429: %+v", l)
	}
	routeOK()
	sent := e.proxy.count("POST create")
	_ = m.Process(e.ctx) // retryAt in the future: nothing is sent
	if e.proxy.count("POST create") != sent {
		t.Fatal("429 retried before Retry-After")
	}

	if _, err := m.Reconcile(e.ctx, ws); err != nil || e.proxy.count("POST create") != sent {
		t.Fatal("manual reconcile ignored Retry-After")
	}
	mustExec(t, e.db, `UPDATE corgi_links SET create_payload=create_payload #- '{runtime,retryAt}' WHERE workspace_id=$1`, ws)
	for _, c := range []struct {
		status int
		want   string
		reason string
	}{{404, LinkNoAccess, "parent_not_visible"}, {403, LinkNoAccess, "create_forbidden"}, {409, LinkUnavailable, "create_conflict"}} {
		e.proxy.set("POST create", &fault{status: c.status, left: -1})
		if _, err := m.Reconcile(e.ctx, ws); err != nil {
			t.Fatal(err)
		}
		l = e.link(t, ws)
		if l.Status != c.want || l.Runtime.LastError != c.reason || l.ProjectID != "" || l.CreateKey != l0.CreateKey {
			t.Fatalf("%d: %+v", c.status, l)
		}
		n := e.proxy.count("POST create")
		_ = m.Process(e.ctx)
		_ = m.Process(e.ctx)
		if e.proxy.count("POST create") != n {
			t.Fatalf("%d was retried automatically", c.status)
		}
		if e.upstreamCount(t, ws) != 0 {
			t.Fatalf("%d: a subproject exists after rejection", c.status)
		}
		routeOK()
	}

	// The administrator fixes the cause; a manual reconcile reuses the original key.
	e.proxy.set("POST create", nil)
	got, err := m.Reconcile(e.ctx, ws)
	if err != nil || got.ProjectID == "" || got.CreateKey != l0.CreateKey || e.upstreamCount(t, ws) != 1 {
		t.Fatalf("recovery: %+v %v", got, err)
	}
	routeOK()
}

// SubprojectStatuses is called with at most 100 external ids per batch.
func TestStatusRefreshBatchesAtMostOneHundred(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	defer m.Close()
	for i := 0; i < 130; i++ {
		ws := core.NewID()
		mustExec(t, e.db, `INSERT INTO workspaces(id,name) VALUES($1,$2)`, ws, fmt.Sprintf("w%03d", i))
		mustExec(t, e.db, `INSERT INTO corgi_links(workspace_id,source_id,parent_project_id,external_project_id,create_key,create_payload,project_id,status)
VALUES($1,$2,'testing',$3,$4,'{"name":"x","runtime":{}}',$5,'pending_setup')`, ws, e.corgi.ID, ExternalProjectID(ws), core.NewID(), "prj_"+core.NewID())
	}
	if err := m.RefreshStatuses(e.ctx); err != nil {
		t.Fatal(err)
	}
	sizes := e.proxy.bodies["POST status-query"]
	total := 0
	for _, n := range sizes {
		if n < 1 || n > 100 {
			t.Fatalf("batch of %d", n)
		}
		total += n
	}
	if len(sizes) != 2 || total != 130 {
		t.Fatalf("batches=%v", sizes)
	}
	var denied int
	e.db.QueryRowContext(e.ctx, `SELECT count(*) FROM corgi_links WHERE status='no_access'`).Scan(&denied)
	if denied != 130 {
		t.Fatalf("hidden children must show no_access, got %d", denied)
	}
}

// Open/Close references: the first Acquire opens, the last Release closes.
func TestLeaseRefCountsOpenAndClose(t *testing.T) {
	e := newEnv(t)
	m := e.manager()
	defer m.Close()
	ws := e.workspace(t, "lease")
	e.assign(t, ws, &e.corgi.ID, &e.corgi.ID)
	if _, _, err := m.RecordIntent(e.ctx, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Acquire(e.ctx, ws); !errors.Is(err, ErrSubprojectUnavailable) {
		t.Fatalf("a link without a subproject must refuse: %v", err)
	}
	_ = m.Process(e.ctx)
	if _, err := m.Acquire(e.ctx, ws); !errors.Is(err, ErrSubprojectUnavailable) {
		t.Fatalf("PENDING_CONFIGURATION must refuse new work: %v", err)
	}
	// Force the stored status only to exercise Open/Close; the live check below
	// still reads the real, pending state from Corgi.
	mustExec(t, e.db, `UPDATE corgi_links SET status='available' WHERE workspace_id=$1`, ws)
	a, err := m.Acquire(e.ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Acquire(e.ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.opened) != 1 || m.opened[ws].refs != 2 {
		t.Fatalf("shared open expected: %+v", m.opened)
	}
	if v, err := a.Requirement(e.ctx, "qa-author"); !errors.Is(err, ErrSubprojectUnavailable) {
		t.Fatalf("AVAILABLE in Whippet must still be re-verified against Corgi: %+v %v", v, err)
	}
	a.Release()
	a.Release() // idempotent
	if m.opened[ws] == nil || m.opened[ws].refs != 1 {
		t.Fatal("first release must keep the heartbeat")
	}
	b.Release()
	if len(m.opened) != 0 {
		t.Fatal("last release must close")
	}
}

// Parent diagnostics against the real Gateway.
func TestParentDiagnosticsAgainstRealGateway(t *testing.T) {
	e := newEnv(t)
	s, err := (&Subprojects{db: e.db, open: VaultKeyOpener(e.db, func() ModelKeyVault { return e.vault }, e.aad)}).Settings(e.ctx, e.corgi.ID)
	if err != nil || !s.Configured() || s.APIKey != e.up.Token {
		t.Fatalf("settings: %+v %v", s, err)
	}
	v := ValidateParent(e.skills, s)
	if !v.OK || !strings.HasPrefix(v.ManifestHash, "sha256:") {
		t.Fatalf("validate: %+v", v)
	}
	ctx, cancel := context.WithTimeout(e.ctx, 30*time.Second)
	defer cancel()
	plan := PlanParent(ctx, e.skills, s)
	raw, _ := json.Marshal(plan)
	if strings.Contains(string(raw), e.up.Token) {
		t.Fatal("report leaked the API key")
	}
	t.Logf("plan ok=%v checks=%+v", plan.OK, plan.Checks)
	if len(plan.Checks) < 2 || plan.Checks[0].Check != "manifest" {
		t.Fatalf("plan checks: %+v", plan.Checks)
	}
	// A different expected Access Client must be reported, not accepted.
	bad := s
	bad.AccessClient = "ac_" + strings.Repeat("x", 43)
	mis := PlanParent(ctx, e.skills, bad)
	t.Logf("mismatch ok=%v checks=%+v", mis.OK, mis.Checks)
	if mis.OK {
		t.Fatal("access client mismatch was accepted")
	}
	// Missing key: configuration failure, no network.
	none := s
	none.APIKey = ""
	if r := PlanParent(ctx, e.skills, none); r.OK || r.Checks[0].Reason != "not_configured" {
		t.Fatalf("unconfigured: %+v", r)
	}
}

var _ = sql.ErrNoRows
