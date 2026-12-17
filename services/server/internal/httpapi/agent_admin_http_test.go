package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

const (
	wsA   = "11111111-1111-4111-8111-111111111111"
	wsB   = "22222222-2222-4222-8222-222222222222"
	srcS  = "aaaaaaaa-0000-4000-8000-000000000001"
	rqID1 = "req-0001"
)

// fakeAdmin models only what the HTTP layer relies on: ownership, grants,
// revisions and revocation making an assignment unusable.
type fakeAdmin struct {
	sources     map[string]agentaccess.Source
	grants      map[string]map[string]map[agentaccess.Role]bool // source -> ws -> roles
	assigned    map[string]map[agentaccess.Role]string          // ws -> role -> source
	rev         map[string]int64
	policy      agentaccess.Policy
	defaults    map[agentaccess.Role]string
	creates     int
	nextID      int
	lastCfg     agentaccess.SourceConfig
	lastCreated agentaccess.CreateSourceInput
	receipts    map[string]fakeReceipt
	health      map[string]agentaccess.SourceHealth
}

type fakeReceipt struct {
	body   []byte
	result json.RawMessage
}

func newFake() *fakeAdmin {
	return &fakeAdmin{sources: map[string]agentaccess.Source{}, grants: map[string]map[string]map[agentaccess.Role]bool{},
		assigned: map[string]map[agentaccess.Role]string{}, rev: map[string]int64{}, defaults: map[agentaccess.Role]string{}}
}

func (f *fakeAdmin) id() string {
	f.nextID++
	return "bbbbbbbb-0000-4000-8000-" + strings.Repeat("0", 11) + string(rune('0'+f.nextID))
}

func (f *fakeAdmin) CreateSource(_ context.Context, _ agentaccess.Actor, in agentaccess.CreateSourceInput) (agentaccess.Source, error) {
	f.creates++
	f.lastCreated = in
	s := agentaccess.Source{ID: f.id(), Scope: agentaccess.ScopeSite, Kind: in.Kind, Name: in.Name, Enabled: in.Enabled, Roles: in.Roles, Revision: 1, Version: 1, Config: in.Config, UpdatedAt: time.Now()}
	if in.WorkspaceID != nil {
		s.Scope, s.OwnerWorkspaceID = agentaccess.ScopeWorkspace, *in.WorkspaceID
	}
	f.sources[s.ID] = s
	return s, nil
}

func (f *fakeAdmin) UpdateSource(_ context.Context, _ agentaccess.Actor, id string, in agentaccess.UpdateSourceInput) (agentaccess.Source, error) {
	s := f.sources[id]
	if in.ExpectedRevision != s.Revision {
		return s, &agentaccess.Error{Code: "revision_conflict", Status: 409}
	}
	if in.Config != nil {
		s.Config, s.Version = *in.Config, s.Version+1
		f.lastCfg = *in.Config
	}
	if in.Enabled != nil {
		s.Enabled = *in.Enabled
	}
	s.Revision++
	f.sources[id] = s
	return s, nil
}

func (f *fakeAdmin) GetSource(_ context.Context, id string) (agentaccess.Source, error) {
	s, ok := f.sources[id]
	if !ok {
		return s, core.ErrNotFound
	}
	return s, nil
}

func (f *fakeAdmin) ListSources(_ context.Context, ws *string) ([]agentaccess.Source, error) {
	var out []agentaccess.Source
	for _, s := range f.sources {
		switch {
		case ws == nil && s.Scope == agentaccess.ScopeSite:
			out = append(out, s)
		case ws != nil && s.OwnerWorkspaceID == *ws:
			out = append(out, s)
		case ws != nil && s.Scope == agentaccess.ScopeSite && len(f.grants[s.ID][*ws]) > 0:
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeAdmin) GetPolicy(context.Context) (agentaccess.Policy, error) { return f.policy, nil }
func (f *fakeAdmin) UpdatePolicy(_ context.Context, _ agentaccess.Actor, exp int64, in agentaccess.Policy) (agentaccess.Policy, error) {
	if exp != f.policy.Revision {
		return f.policy, &agentaccess.Error{Code: "revision_conflict", Status: 409}
	}
	in.Revision = exp + 1
	f.policy = in
	return in, nil
}

func (f *fakeAdmin) SetGrants(_ context.Context, _ agentaccess.Actor, src, ws string, roles []agentaccess.Role) error {
	if f.grants[src] == nil {
		f.grants[src] = map[string]map[agentaccess.Role]bool{}
	}
	m := map[agentaccess.Role]bool{}
	for _, r := range roles {
		m[r] = true
	}
	f.grants[src][ws] = m
	return nil
}

func (f *fakeAdmin) ListGrants(_ context.Context, src string) ([]agentaccess.Grant, error) {
	var out []agentaccess.Grant
	for ws, roles := range f.grants[src] {
		for r := range roles {
			out = append(out, agentaccess.Grant{SourceID: src, WorkspaceID: ws, Role: r})
		}
	}
	return out, nil
}

func (f *fakeAdmin) ListRoleDefaults(context.Context) ([]agentaccess.RoleDefault, error) {
	var out []agentaccess.RoleDefault
	for r, s := range f.defaults {
		out = append(out, agentaccess.RoleDefault{Role: r, SourceID: s})
	}
	return out, nil
}

func (f *fakeAdmin) SetRoleDefault(_ context.Context, _ agentaccess.Actor, r agentaccess.Role, id *string) error {
	if id == nil {
		delete(f.defaults, r)
	} else {
		f.defaults[r] = *id
	}
	return nil
}

func (f *fakeAdmin) ApplyPolicy(ctx context.Context, actor agentaccess.Actor, exp int64, in agentaccess.PolicyBundle) (agentaccess.Policy, error) {
	p, err := f.UpdatePolicy(ctx, actor, exp, in.Policy)
	if err != nil {
		return p, err
	}
	for r, id := range in.Defaults {
		_ = f.SetRoleDefault(ctx, actor, r, id)
	}
	for _, g := range in.Grants {
		_ = f.SetGrants(ctx, actor, g.SourceID, g.WorkspaceID, g.Roles)
	}
	return p, nil
}

// WithReceipt is an in-memory stand-in; the real one is delivery_receipts.
func (f *fakeAdmin) WithReceipt(_ context.Context, sc agentaccess.ReceiptScope, body []byte, fn func(*sql.Tx) (json.RawMessage, error)) (agentaccess.Receipt, error) {
	if f.receipts == nil {
		f.receipts = map[string]fakeReceipt{}
	}
	key := sc.PrincipalID + "|" + sc.Action + "|" + sc.RequestID
	if r, ok := f.receipts[key]; ok {
		if string(r.body) != string(body) {
			return agentaccess.Receipt{}, &agentaccess.Error{Code: "idempotency_conflict", Status: 409}
		}
		return agentaccess.Receipt{Result: r.result, Replayed: true}, nil
	}
	res, err := fn(nil)
	if err != nil {
		return agentaccess.Receipt{}, err
	}
	f.receipts[key] = fakeReceipt{body: body, result: res}
	return agentaccess.Receipt{Result: res}, nil
}

func (f *fakeAdmin) RecordHealth(_ context.Context, _ agentaccess.Actor, id, status string, checks []agentaccess.ProbeCheck, reason, trace string) (agentaccess.SourceHealth, error) {
	if f.health == nil {
		f.health = map[string]agentaccess.SourceHealth{}
	}
	h := agentaccess.SourceHealth{SourceID: id, SourceVersion: f.sources[id].Version, Status: status, Checks: checks, Reason: reason, TraceID: trace, CheckedAt: time.Now()}
	f.health[id] = h
	return h, nil
}

func (f *fakeAdmin) ReadHealth(_ context.Context, id string) (agentaccess.SourceHealth, error) {
	if h, ok := f.health[id]; ok {
		return h, nil
	}
	return agentaccess.SourceHealth{SourceID: id, Status: "unknown"}, nil
}

func (f *fakeAdmin) GetAssignments(_ context.Context, ws string) (agentaccess.Assignments, error) {
	out := agentaccess.Assignments{Revision: f.rev[ws]}
	for _, role := range agentaccess.Roles {
		v := agentaccess.AssignmentView{Role: role, State: agentaccess.StateUnassigned}
		if id := f.assigned[ws][role]; id != "" {
			s := f.sources[id]
			v.State, v.SourceID, v.Usable = agentaccess.StateAssigned, id, true
			if s.Scope == agentaccess.ScopeSite && !f.grants[id][ws][role] {
				v.Usable, v.Reason = false, "grant_revoked"
			}
		}
		out.Assignments = append(out.Assignments, v)
	}
	return out, nil
}

func (f *fakeAdmin) SetAssignments(ctx context.Context, _ agentaccess.Actor, ws string, exp int64, in []agentaccess.AssignmentInput) (agentaccess.Assignments, error) {
	if exp != f.rev[ws] {
		return agentaccess.Assignments{}, &agentaccess.Error{Code: "revision_conflict", Status: 409, Reason: "stale"}
	}
	if f.assigned[ws] == nil {
		f.assigned[ws] = map[agentaccess.Role]string{}
	}
	for _, it := range in {
		if it.SourceID == nil {
			delete(f.assigned[ws], it.Role)
		} else {
			f.assigned[ws][it.Role] = *it.SourceID
		}
	}
	f.rev[ws]++
	return f.GetAssignments(ctx, ws)
}

type fakeSecrets struct{ puts []string }

func (s *fakeSecrets) AgentSecretsAvailable() bool { return true }
func (s *fakeSecrets) NewAgentSecretRef() string {
	return "secret-ref-" + string(rune('1'+len(s.puts)))
}
func (s *fakeSecrets) StoreAgentSecret(_ context.Context, _, _ string, plain string) error {
	s.puts = append(s.puts, plain)
	return nil
}
func (s *fakeSecrets) AgentSecretConfigured(context.Context, string) (bool, error) { return true, nil }

type agentFixture struct {
	api     http.Handler
	admin   *fakeAdmin
	secrets *fakeSecrets
	cookies map[string]*http.Cookie
}

type userLookup map[string]core.PlatformUser

func (u userLookup) PlatformUser(_ context.Context, id string) (core.PlatformUser, error) {
	if v, ok := u[id]; ok {
		return v, nil
	}
	return core.PlatformUser{}, core.ErrNotFound
}

type memberRoles map[string]access.MemberRole // user|ws

func (m memberRoles) MemberRole(_ context.Context, ws, user string) (access.MemberRole, error) {
	if v, ok := m[user+"|"+ws]; ok {
		return v, nil
	}
	return access.NoMemberRole, nil
}

func newAgentFixture(t *testing.T) *agentFixture {
	t.Helper()
	sessions := access.NewSessions()
	users := userLookup{
		"super": access.PresentUser("super", "S", core.SuperAdmin),
		"site":  access.PresentUser("site", "T", core.SiteAdmin),
		"wsadm": access.PresentUser("wsadm", "W", core.NoSiteRole),
		"qa":    access.PresentUser("qa", "Q", core.NoSiteRole),
		"other": access.PresentUser("other", "O", core.NoSiteRole),
	}
	roles := memberRoles{"wsadm|" + wsA: access.WorkspaceAdmin, "qa|" + wsA: access.WorkspaceQA, "other|" + wsB: access.WorkspaceAdmin}
	admin, secrets := newFake(), &fakeSecrets{}
	api := New(Dependencies{Sessions: sessions, Users: users, WorkspaceRoles: roles}, nil, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil))).
		WithAgentAdmin(AgentAdmin{Admin: admin, Secrets: secrets, Prober: fakeProber{}})
	f := &agentFixture{api: api.Handler(nil), admin: admin, secrets: secrets, cookies: map[string]*http.Cookie{}}
	for id := range users {
		value, _ := sessions.Issue(id, "")
		f.cookies[id] = &http.Cookie{Name: access.AdminCookieName, Value: value}
	}
	return f
}

func (f *agentFixture) do(user, method, path string, body any) (int, string) {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, "http://localhost"+path, rd)
	r.RemoteAddr = "127.0.0.1:1"
	r.AddCookie(f.cookies[user])
	r.Header.Set("Origin", "http://localhost")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func directBody(req, secret string) map[string]any {
	return map[string]any{"requestId": req, "name": "d", "kind": "direct", "enabled": true,
		"config": map[string]any{"baseURL": "https://api.example.test/v1", "protocol": "responses", "model": "m", "secret": secret}}
}

func TestAgentAdminPermissions(t *testing.T) {
	f := newAgentFixture(t)
	if c, _ := f.do("site", "POST", "/api/admin/agent-sources", directBody(rqID1, "x")); c != 403 {
		t.Fatalf("site admin create want 403 got %d", c)
	}
	if c, _ := f.do("wsadm", "GET", "/api/admin/agent-sources", nil); c != 403 {
		t.Fatalf("workspace admin site list want 403 got %d", c)
	}
	if c, _ := f.do("site", "GET", "/api/admin/agent-sources", nil); c != 200 {
		t.Fatalf("site admin list want 200 got %d", c)
	}
	if c, _ := f.do("super", "POST", "/api/admin/agent-sources", directBody(rqID1, "x")); c != 201 {
		t.Fatalf("superadmin create want 201 got %d", c)
	}
	if c, _ := f.do("qa", "GET", "/api/workspaces/"+wsA+"/agent-assignments", nil); c != 200 {
		t.Fatalf("qa read want 200 got %d", c)
	}
	for _, p := range []struct{ m, path string }{
		{"PUT", "/api/workspaces/" + wsA + "/agent-assignments"},
		{"POST", "/api/workspaces/" + wsA + "/agent-sources"},
		{"GET", "/api/workspaces/" + wsA + "/agent-sources"},
	} {
		if c, _ := f.do("qa", p.m, p.path, directBody("req-qa-1", "x")); c != 403 {
			t.Fatalf("qa %s %s want 403 got %d", p.m, p.path, c)
		}
	}
	// Cross-region: a member of B can not see anything of A.
	for _, p := range []struct{ m, path string }{
		{"GET", "/api/workspaces/" + wsA + "/agent-assignments"},
		{"GET", "/api/workspaces/" + wsA + "/agent-sources"},
		{"POST", "/api/workspaces/" + wsA + "/agent-sources"},
	} {
		if c, _ := f.do("other", p.m, p.path, directBody("req-x-1", "x")); c != 404 {
			t.Fatalf("other %s %s want 404 got %d", p.m, p.path, c)
		}
	}
}

func TestAgentAdminSecretsNeverReturned(t *testing.T) {
	f := newAgentFixture(t)
	c, body := f.do("super", "POST", "/api/admin/agent-sources", directBody(rqID1, "sk-very-secret"))
	if c != 201 {
		t.Fatalf("create %d %s", c, body)
	}
	var created struct {
		ID     string `json:"id"`
		Config struct {
			CredentialConfigured bool `json:"credentialConfigured"`
		} `json:"config"`
		Revision int64 `json:"revision"`
	}
	_ = json.Unmarshal([]byte(body), &created)
	if !created.Config.CredentialConfigured || strings.Contains(body, "sk-very-secret") || strings.Contains(body, "secret-ref") || strings.Contains(strings.ToLower(body), "credentialref") {
		t.Fatalf("secret leaked or flag missing: %s", body)
	}
	_, list := f.do("super", "GET", "/api/admin/agent-sources", nil)
	if strings.Contains(list, "sk-very-secret") || strings.Contains(list, "secret-ref") {
		t.Fatalf("list leaked: %s", list)
	}
	// Update without a secret keeps the reference; rotation replaces it.
	upd := map[string]any{"requestId": "req-upd-1", "expectedRevision": created.Revision, "config": map[string]any{"baseURL": "https://api.example.test/v1", "protocol": "responses", "model": "m2"}}
	if c, b := f.do("super", "PUT", "/api/admin/agent-sources/"+created.ID, upd); c != 200 {
		t.Fatalf("update %d %s", c, b)
	}
	if f.admin.lastCfg.CredentialRef != "secret-ref-1" || len(f.secrets.puts) != 1 {
		t.Fatalf("secret not carried: %+v puts=%v", f.admin.lastCfg, f.secrets.puts)
	}
	upd = map[string]any{"requestId": "req-upd-2", "expectedRevision": created.Revision + 1, "config": map[string]any{"baseURL": "https://api.example.test/v1", "protocol": "responses", "model": "m2", "rotateSecret": "sk-new"}}
	if c, b := f.do("super", "PUT", "/api/admin/agent-sources/"+created.ID, upd); c != 200 || strings.Contains(b, "sk-new") {
		t.Fatalf("rotate %d %s", c, b)
	}
	if f.admin.lastCfg.CredentialRef != "secret-ref-2" {
		t.Fatalf("not rotated: %+v", f.admin.lastCfg)
	}
	// Foreign credential references and plain-text secrets over open transport are rejected.
	bad := directBody("req-bad-1", "")
	bad["config"].(map[string]any)["credentialRef"] = "other-ref"
	if c, _ := f.do("super", "POST", "/api/admin/agent-sources", bad); c != 400 {
		t.Fatalf("credentialRef accepted: %d", c)
	}
	raw, _ := json.Marshal(directBody("req-open-1", "sk-x"))
	r := httptest.NewRequest("POST", "http://public.example/api/admin/agent-sources", bytes.NewReader(raw))
	r.RemoteAddr = "10.1.1.1:5"
	r.AddCookie(f.cookies["super"])
	r.Header.Set("Origin", "http://public.example")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatalf("secret over open transport want 400 got %d %s", w.Code, w.Body)
	}
}

func TestAgentAdminWorkspaceSources(t *testing.T) {
	f := newAgentFixture(t)
	corgi := map[string]any{"requestId": "req-cg-1", "name": "c", "kind": "corgi", "enabled": true, "config": map[string]any{}}
	if c, _ := f.do("wsadm", "POST", "/api/workspaces/"+wsA+"/agent-sources", corgi); c != 403 {
		t.Fatalf("workspace corgi want 403 got %d", c)
	}
	c, body := f.do("wsadm", "POST", "/api/workspaces/"+wsA+"/agent-sources", directBody("req-ws-1", "s"))
	if c != 201 || f.admin.lastCreated.WorkspaceID == nil || *f.admin.lastCreated.WorkspaceID != wsA {
		t.Fatalf("workspace create %d %s", c, body)
	}
	var made struct{ ID string }
	_ = json.Unmarshal([]byte(body), &made)
	// Another workspace can neither read nor update it.
	if c, _ := f.do("other", "GET", "/api/workspaces/"+wsB+"/agent-sources/"+made.ID, nil); c != 404 {
		t.Fatalf("cross read want 404 got %d", c)
	}
	if c, _ := f.do("other", "PUT", "/api/workspaces/"+wsB+"/agent-sources/"+made.ID, map[string]any{"requestId": "req-u-1", "expectedRevision": 1, "enabled": false}); c != 404 {
		t.Fatalf("cross update want 404 got %d", c)
	}
	// A site source is not editable through a workspace path.
	_, sb := f.do("super", "POST", "/api/admin/agent-sources", directBody("req-site-1", "s"))
	var site struct{ ID string }
	_ = json.Unmarshal([]byte(sb), &site)
	f.admin.SetGrants(context.Background(), agentaccess.Actor{}, site.ID, wsA, agentaccess.Roles)
	if c, _ := f.do("wsadm", "PUT", "/api/workspaces/"+wsA+"/agent-sources/"+site.ID, map[string]any{"requestId": "req-u-2", "expectedRevision": 1, "enabled": false}); c != 403 {
		t.Fatalf("shared site source update want 403 got %d", c)
	}
	if c, _ := f.do("wsadm", "GET", "/api/workspaces/"+wsA+"/agent-sources/"+site.ID, nil); c != 200 {
		t.Fatalf("shared site source read want 200 got %d", c)
	}
	// Ungranted site source is invisible.
	if c, _ := f.do("other", "GET", "/api/workspaces/"+wsB+"/agent-sources/"+site.ID, nil); c != 404 {
		t.Fatalf("ungranted site source want 404 got %d", c)
	}
}

func TestAgentAdminIdempotency(t *testing.T) {
	f := newAgentFixture(t)
	c1, b1 := f.do("super", "POST", "/api/admin/agent-sources", directBody(rqID1, "s"))
	c2, b2 := f.do("super", "POST", "/api/admin/agent-sources", directBody(rqID1, "s"))
	if c1 != 201 || c2 != 201 || b1 != b2 || f.admin.creates != 1 || len(f.secrets.puts) != 1 {
		t.Fatalf("replay: %d %d creates=%d puts=%d", c1, c2, f.admin.creates, len(f.secrets.puts))
	}
	other := directBody(rqID1, "s")
	other["name"] = "different"
	if c, b := f.do("super", "POST", "/api/admin/agent-sources", other); c != 409 || !strings.Contains(b, "idempotency_conflict") {
		t.Fatalf("changed body want 409 got %d %s", c, b)
	}
}

func TestAgentAssignmentsConflictAndRevocation(t *testing.T) {
	f := newAgentFixture(t)
	_, sb := f.do("super", "POST", "/api/admin/agent-sources", directBody("req-site-1", "s"))
	var site struct{ ID string }
	_ = json.Unmarshal([]byte(sb), &site)
	pol := func(req string, rev int64, workspaces []map[string]any) map[string]any {
		return map[string]any{"requestId": req, "expectedRevision": rev, "allowedOrigins": []string{}, "allowWorkspaceDirect": true,
			"defaults": map[string]any{"qa-author": site.ID}, "grants": []map[string]any{{"sourceId": site.ID, "workspaces": workspaces}}}
	}
	if c, b := f.do("super", "PUT", "/api/admin/agent-policy", pol("req-pol-1", 0, []map[string]any{{"workspaceId": wsA, "roles": []string{"qa-author"}}})); c != 200 {
		t.Fatalf("policy %d %s", c, b)
	}
	if c, b := f.do("super", "PUT", "/api/admin/agent-policy", pol("req-pol-x", 0, nil)); c != 409 || !strings.Contains(b, "revision_conflict") {
		t.Fatalf("stale policy want 409 got %d %s", c, b)
	}
	assign := func(req string, rev int64) (int, string) {
		return f.do("wsadm", "PUT", "/api/workspaces/"+wsA+"/agent-assignments", map[string]any{"requestId": req, "expectedRevision": rev,
			"assignments": []map[string]any{{"role": "qa-author", "sourceId": site.ID}, {"role": "workspace-setup", "sourceId": nil}}})
	}
	if c, b := assign("req-as-1", 0); c != 200 {
		t.Fatalf("assign %d %s", c, b)
	}
	if c, b := assign("req-as-2", 0); c != 409 || !strings.Contains(b, "revision_conflict") {
		t.Fatalf("stale assign want 409 got %d %s", c, b)
	}
	// Reread shows the new revision and a usable assignment.
	_, view := f.do("qa", "GET", "/api/workspaces/"+wsA+"/agent-assignments", nil)
	if !strings.Contains(view, `"usable":true`) || !strings.Contains(view, `"revision":1`) {
		t.Fatalf("view %s", view)
	}
	// Revoke the grant: the very next read reports it unusable.
	if c, b := f.do("super", "PUT", "/api/admin/agent-policy", pol("req-pol-2", 1, nil)); c != 200 {
		t.Fatalf("revoke %d %s", c, b)
	}
	_, view = f.do("qa", "GET", "/api/workspaces/"+wsA+"/agent-assignments", nil)
	if !strings.Contains(view, "grant_revoked") {
		t.Fatalf("revocation not visible: %s", view)
	}
	if c, _ := f.do("wsadm", "PUT", "/api/workspaces/"+wsA+"/agent-assignments", map[string]any{"requestId": "req-as-3", "expectedRevision": 1, "assignments": []map[string]any{{"role": "bogus", "sourceId": nil}}}); c != 400 {
		t.Fatalf("bad role want 400 got %d", c)
	}
}

type fakeProber struct{}

func (fakeProber) ProbeSource(_ context.Context, s agentaccess.Source, checks []string) (AgentProbeResult, error) {
	items := []AgentProbeItem{}
	for _, c := range checks {
		items = append(items, AgentProbeItem{Check: c, Status: "ok"})
	}
	return AgentProbeResult{TraceID: "t1", CheckedAt: time.Now(), Items: items}, nil
}

func TestAgentProbeUpdatesHealth(t *testing.T) {
	f := newAgentFixture(t)
	_, sb := f.do("super", "POST", "/api/admin/agent-sources", directBody("req-site-1", "s"))
	var site struct{ ID string }
	_ = json.Unmarshal([]byte(sb), &site)
	if c, _ := f.do("site", "POST", "/api/admin/agent-sources/"+site.ID+"/probe", map[string]any{"requestId": "req-pr-1"}); c != 403 {
		t.Fatalf("site admin probe want 403 got %d", c)
	}
	c, b := f.do("super", "POST", "/api/admin/agent-sources/"+site.ID+"/probe", map[string]any{"requestId": "req-pr-2", "checks": []string{"model", "tool"}})
	if c != 200 || !strings.Contains(b, `"check":"tool"`) || !strings.Contains(b, "traceId") {
		t.Fatalf("probe %d %s", c, b)
	}
	if c, _ := f.do("super", "POST", "/api/admin/agent-sources/"+site.ID+"/probe", map[string]any{"requestId": "req-pr-3", "checks": []string{"shell"}}); c != 400 {
		t.Fatalf("free-form check want 400 got %d", c)
	}
	_, got := f.do("super", "GET", "/api/admin/agent-sources/"+site.ID, nil)
	if !strings.Contains(got, `"health":"ok"`) {
		t.Fatalf("health not recorded: %s", got)
	}
}
