package assembly

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestWorkspaceScopeAndIndependentCapabilities(t *testing.T) {
	w := workspacedomain.Workspace{ID: core.NewID(), Lifecycle: "draft", Roles: []workspacedomain.RoleRef{}}
	snapshot := workspacedomain.ScopeContext(w)
	if _, _, err := workspacedomain.ExecutionBinding(w, "manual", snapshot); err != nil {
		t.Fatal("manual execution required targets/key")
	}
	for origin, want := range map[string]error{"ai": workspacedomain.ErrScopeConfirmation, "invalid": core.ErrInvalid, "": core.ErrInvalid} {
		if _, _, err := workspacedomain.ExecutionBinding(w, origin, snapshot); !errors.Is(err, want) {
			t.Fatal("unknown or AI origin granted manual exemption")
		}
	}
	c := workspacedomain.Capabilities(w, false, false)
	if !c.ManualExecution.Available || c.AIExecution.Available || c.AIExploration.Available || c.CredentialLogin.Available {
		t.Fatalf("independent gates: %+v", c)
	}
	config, err := workspacedomain.NormalizeConfig(workspaceConfigFixture(), true)
	if err != nil {
		t.Fatal(err)
	}
	w.Settings = &config
	w.Lifecycle = "active"
	w.ScopeStatus = "confirmed"
	snapshot = workspacedomain.ScopeContext(w)
	if _, _, err := workspacedomain.ExecutionBinding(w, "ai", snapshot); err != nil {
		t.Fatal(err)
	}
	c = workspacedomain.Capabilities(w, false, true)
	if !c.AIExecution.Available || !c.AIExploration.Available || !c.ManualExecution.Available || core.StringValue(c.CredentialLogin.Reason) != "secrets_unavailable" {
		t.Fatal("missing key locked unrelated execution")
	}
	old := *snapshot
	oldConfig := workspaceConfigFixture()
	oldConfig.Targets[0].Origin = "https://revoked.test"
	old.Config = &oldConfig
	if _, _, err := workspacedomain.ExecutionBinding(w, "ai", &old); !errors.Is(err, workspacedomain.ErrScopeConfirmation) {
		t.Fatal("old AI snapshot silently gained new permission")
	}
	if _, _, err := workspacedomain.ExecutionBinding(w, "manual", &old); !errors.Is(err, workspacedomain.ErrScopeConfirmation) {
		t.Fatal("manual execution retained a revoked scope")
	}
	w.Settings = nil
	w.Lifecycle = "draft"
	w.CurrentProposal = &workspacedomain.WorkspaceProposal{ID: core.NewID(), BaseRevision: w.Revision, Status: "stale", ScopeConfirmed: true, Content: config, InvalidationReason: core.StringPointer("context_changed")}
	context, proposal := workspacedomain.SelectedContext(w, true)
	if context.Config == nil || proposal == nil {
		t.Fatal("follow-up lost confirmed candidate context")
	}
	if _, _, err := workspacedomain.ScopeBinding(w, context, proposal); err != nil {
		t.Fatal("confirmed candidate cannot explore")
	}
	roleID := core.NewID()
	w.CurrentProposal.Content.LoginRoles[0].RoleID = &roleID
	if !workspacedomain.RoleEligible(w, roleID) {
		t.Fatal("confirmed candidate role disappeared during follow-up exploration")
	}
	w.CurrentProposal.Status = "cancelled"
	if workspacedomain.RoleEligible(w, roleID) {
		t.Fatal("cancelled candidate grants new credential writes")
	}
	if _, _, err := workspacedomain.ScopeBinding(w, context, proposal); !errors.Is(err, workspacedomain.ErrScopeConfirmation) {
		t.Fatal("cancelled candidate still authorized")
	}
}

func TestWorkspacePublicationOriginAndStrictAuthorOutput(t *testing.T) {
	id := core.NewID()
	d := testcase.DraftState{Draft: testcase.Draft{TestID: core.NewID(), Revision: 1, Script: "fixed", ScriptOrigin: "manual", ValidationRunID: &id, WorkspaceSettings: &workspacedomain.WorkspaceSettings{TimeoutMS: 60000}}, TimeoutMS: 60000, Hash: core.ScriptHash("fixed")}
	proof := testcase.PublicationProof{ID: id, TestID: d.TestID, Kind: "validation", Status: "succeeded", Revision: 1, Script: d.Script, Hash: d.Hash, TimeoutMS: 60000, Settings: d.WorkspaceSettings, ReportReady: true, ScriptOrigin: "manual"}
	if err := testcase.CheckPublication(1, true, d, proof); err != nil {
		t.Fatal(err)
	}
	proof.ScriptOrigin = "ai"
	if err := testcase.CheckPublication(1, true, d, proof); !errors.Is(err, core.ErrConflict) {
		t.Fatal("different-source evidence published")
	}
	for _, raw := range []string{`{"message":"x","script":"fixed","requestValidation":false,"scriptOrigin":"manual"}`, `{"message":"x","proposal":{},"scriptOrigin":"manual"}`} {
		if _, err := decodeAuthorOutput([]byte(raw)); err == nil {
			t.Fatal("model selected manual provenance")
		}
	}
}

type managerCredentialResolveStore struct {
	fixtureWorkspace
	*flowStore
	calls   int
	manager string
	request workspacedomain.CredentialRequest
}

func (s *managerCredentialResolveStore) ResolveWorkspaceCredentials(_ context.Context, manager, run, attempt string, request workspacedomain.CredentialRequest) (workspacedomain.CredentialResolution, error) {
	s.calls++
	s.manager = manager
	s.request = request
	return workspacedomain.CredentialResolution{WorkspaceID: core.NewID(), RunID: run, AttemptID: attempt, RoleID: request.RoleID, SecretRef: request.SecretRef, SecretVersion: request.SecretVersion, LoginOrigin: "https://login.example.test", Username: "synthetic-user", Password: "synthetic-password"}, nil
}
func TestManagerCredentialResolutionHTTP(t *testing.T) {
	store := &managerCredentialResolveStore{flowStore: newFlowStore()}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(store, log)
	defer engine.Close()
	ctx := context.Background()
	session := attachDispatchTest(t, engine, "bound-manager", &recordPeer{})
	if err := engine.Handle(ctx, session, core.NewEnvelope("heartbeat", "bound-manager", "", "", map[string][]core.ActiveAttempt{"active": {}})); err != nil {
		t.Fatal(err)
	}
	handler := newFixtureAPI(store, nil, engine, "synthetic-manager-token", log).Handler(nil)
	run, attempt, role, ref := core.NewID(), core.NewID(), core.NewID(), core.NewID()
	body := core.JSONText(workspacedomain.CredentialRequest{RoleID: role, SecretRef: ref, SecretVersion: 1})
	request := func(secure, auth bool, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost/api/manager/runs/"+run+"/attempts/"+attempt+"/credentials/resolve", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("X-Forwarded-Proto", "https")
		if secure {
			r.TLS = &tls.ConnectionState{}
		}
		if auth {
			r.Header.Set("Authorization", "Bearer synthetic-manager-token")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request(true, false, body); w.Code != 401 {
		t.Fatal("resolve exposed to ordinary caller")
	}
	if w := request(false, true, body); w.Code != 400 || !strings.Contains(w.Body.String(), "protected_transport_required") {
		t.Fatal("resolve accepted plaintext loopback/header")
	}
	if w := request(true, true, `{"roleId":"`+role+`","secretRef":"`+ref+`","secretVersion":1,"workspaceId":"`+core.NewID()+`"}`); w.Code != 400 {
		t.Fatal("caller chose owner")
	}
	if store.calls != 0 {
		t.Fatal("rejected resolve reached storage")
	}
	w := request(true, true, body)
	var result workspacedomain.CredentialResolution
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.RunID != run || result.AttemptID != attempt || result.RoleID != role || result.SecretRef != ref || result.SecretVersion != 1 || result.Password != "synthetic-password" || w.Header().Get("Cache-Control") != "no-store" || store.manager != "bound-manager" {
		t.Fatalf("bound resolve response %d", w.Code)
	}
	engine.Detach(session)
	if w := request(true, true, body); w.Code != 409 || store.calls != 1 {
		t.Fatal("disconnected control session resolved credentials")
	}
}
