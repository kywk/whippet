package assembly

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func workspaceConfigFixture() workspacedomain.WorkspaceConfig {
	return workspacedomain.WorkspaceConfig{Name: "工作區", Purpose: "驗收", BackgroundSummary: "本機測試背景", TimeoutMS: 60000,
		TestAccounts:   []workspacedomain.TestAccount{},
		Targets:        []workspacedomain.WorkspaceOrigin{{TestScope: workspacedomain.TestScopeGuest, Name: "網站", Origin: "https://example.test", Purpose: "測試"}},
		Dependencies:   []workspacedomain.WorkspaceOrigin{{Name: "登入", Purpose: "login", Origin: "https://login.example.test"}},
		LoginRoles:     []workspacedomain.WorkspaceRole{{Name: "測試角色", LoginMethod: "form", LoginOrigin: "https://login.example.test"}},
		DefaultTestURL: "https://example.test/start"}
}

func TestWorkspaceConfigurationBoundaries(t *testing.T) {
	c := workspaceConfigFixture()
	c.Targets[0].Origin = "https://EXAMPLE.test:0443/"
	valid, err := workspacedomain.NormalizeConfig(c, true)
	if err != nil || valid.Targets[0].Origin != "https://example.test" {
		t.Fatalf("origin normalization: %+v %v", valid, err)
	}
	for _, change := range []func(*workspacedomain.WorkspaceConfig){
		func(c *workspacedomain.WorkspaceConfig) { c.Name = strings.Repeat("字", 67) },
		func(c *workspacedomain.WorkspaceConfig) { c.BackgroundSummary = strings.Repeat("x", 8193) },
		func(c *workspacedomain.WorkspaceConfig) {
			c.Targets = append(c.Targets, workspacedomain.WorkspaceOrigin{Name: "重複", Origin: "https://EXAMPLE.test:443/"})
		},
		func(c *workspacedomain.WorkspaceConfig) { c.Dependencies[0].Origin = "https://example.test/" },
		func(c *workspacedomain.WorkspaceConfig) { c.Dependencies[0].Purpose = "arbitrary" },
		func(c *workspacedomain.WorkspaceConfig) { c.ExcludedOrigins = []string{"https://EXAMPLE.test:443/"} },
		func(c *workspacedomain.WorkspaceConfig) {
			c.ExcludedOrigins = []string{"https://other.test", "https://OTHER.test:443/"}
		},
		func(c *workspacedomain.WorkspaceConfig) { c.LoginRoles[0].LoginOrigin = "https://unapproved.test" },
		func(c *workspacedomain.WorkspaceConfig) { c.DefaultTestURL = "https://example.test.evil/start" },
		func(c *workspacedomain.WorkspaceConfig) { c.Targets[0].Origin = "https://example.test/path" },
		func(c *workspacedomain.WorkspaceConfig) { c.Targets[0].Origin = "https://*.example.test" },
		func(c *workspacedomain.WorkspaceConfig) { c.Targets[0].Origin = "https://user:synthetic@example.test" },
		func(c *workspacedomain.WorkspaceConfig) { c.Targets[0].Origin = "https://example.test?query=1" },
		func(c *workspacedomain.WorkspaceConfig) { c.TimeoutMS = 0 },
	} {
		c := workspaceConfigFixture()
		change(&c)
		if _, err := workspacedomain.NormalizeConfig(c, false); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("invalid config accepted: %+v %v", c, err)
		}
	}
	incomplete := workspacedomain.WorkspaceConfig{Name: "訪談中", TimeoutMS: 60000}
	if _, err := workspacedomain.NormalizeConfig(incomplete, false); err != nil {
		t.Fatalf("incomplete interview proposal: %v", err)
	}
	if _, err := workspacedomain.NormalizeConfig(incomplete, true); !errors.Is(err, core.ErrInvalid) {
		t.Fatal("incomplete configuration confirmed")
	}
	for _, body := range []string{
		`{"message":"ok","requiredPolicyVersion":1}`, `{"message":"ok","mode":"workspace"}`,
		`{"message":"ok","proposal":{"name":"x","timeoutMs":60000,"secretRef":"synthetic"}}`,
		`{"message":"ok","proposal":{"name":"x","timeoutMs":60000,"env":{}}}`,
	} {
		if _, err := decodeWorkspaceAuthorOutput([]byte(body)); err == nil {
			t.Fatalf("unknown field accepted: %s", body)
		}
	}
}

func TestWorkspaceSecretVaultBinding(t *testing.T) {
	vault, err := workspacedomain.NewSecretVault(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{17}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	values := workspacedomain.CredentialValues{Username: "synthetic-user", Password: "synthetic-password"}
	nonce, sealed, err := vault.Seal("workspace", "role", "ref", 1, values)
	if err != nil || bytes.Contains(sealed, []byte(values.Password)) {
		t.Fatal("plaintext or failed seal")
	}
	opened, err := vault.Open("workspace", "role", "ref", 1, nonce, sealed)
	if err != nil || opened != values {
		t.Fatal("synthetic AEAD round trip failed")
	}
	otherNonce, _, err := vault.Seal("workspace", "role", "ref", 1, values)
	if err != nil || bytes.Equal(nonce, otherNonce) {
		t.Fatal("nonce reused")
	}
	for _, parts := range [][3]string{{"other", "role", "ref"}, {"workspace", "other", "ref"}, {"workspace", "role", "other"}} {
		if _, err := vault.Open(parts[0], parts[1], parts[2], 1, nonce, sealed); err == nil {
			t.Fatal("cross-scope ciphertext accepted")
		}
	}
	if _, err := vault.Open("workspace", "role", "ref", 2, nonce, sealed); err == nil {
		t.Fatal("old secret version accepted")
	}
	sealed[0] ^= 1
	if _, err := vault.Open("workspace", "role", "ref", 1, nonce, sealed); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	if v, err := workspacedomain.NewSecretVault(""); v != nil || err != nil {
		t.Fatal("missing key must disable storage")
	}
	if _, err := workspacedomain.NewSecretVault("invalid"); !errors.Is(err, workspacedomain.ErrSecretsUnavailable) {
		t.Fatal("invalid key accepted")
	}
	if _, err := workspacedomain.NewService(nil, workspacedomain.Config{}, nil, nil, nil, nil, nil).SaveWorkspaceCredentials(context.Background(), core.NewID(), core.NewID(), 0, values); !errors.Is(err, workspacedomain.ErrSecretsUnavailable) {
		t.Fatal("missing key did not fail closed")
	}
}

type workspaceCredentialHTTPStore struct {
	fixtureWorkspace
	fixtureWorkspaceAuthor
	fixtureTests
	w          workspacedomain.Workspace
	missingKey bool
	saved      int
}

func (s *workspaceCredentialHTTPStore) ResourceWorkspace(_ context.Context, _, id string) (string, error) {
	if id != s.w.ID {
		return "", core.ErrNotFound
	}
	return s.w.ID, nil
}
func (s *workspaceCredentialHTTPStore) Workspace(_ context.Context, _ string) (workspacedomain.Workspace, error) {
	return s.w, nil
}
func (s *workspaceCredentialHTTPStore) SaveWorkspaceCredentials(_ context.Context, _, role string, expected int, _ workspacedomain.CredentialValues) (workspacedomain.RoleRef, error) {
	if s.missingKey {
		return workspacedomain.RoleRef{}, workspacedomain.ErrSecretsUnavailable
	}
	if expected != 0 {
		return workspacedomain.RoleRef{}, core.ErrConflict
	}
	s.saved++
	v := 1
	return workspacedomain.RoleRef{RoleID: role, SecretRef: core.StringPointer(core.NewID()), SecretVersion: &v, Configured: true}, nil
}

func TestWorkspaceCredentialHTTPAndOwner(t *testing.T) {
	store := &workspaceCredentialHTTPStore{w: workspacedomain.Workspace{ID: core.NewID()}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(store, log)
	defer engine.Close()
	h := newFixtureAPI(store, nil, engine, "test", log).WithAdminAccess(fixtureAdminKey, "").Handler(nil)
	endpoint := "/api/workspaces/" + store.w.ID
	rolePath := endpoint + "/roles/" + core.NewID() + "/credentials"
	request := func(method, path, body string, secure bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("X-Whippet-Admin-Token", fixtureAdminKey)
		r.RemoteAddr = "172.18.0.2:45678"
		r.Header.Set("X-Forwarded-Proto", "https")
		if secure {
			r.TLS = &tls.ConnectionState{}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	valid := `{"expectedSecretVersion":0,"username":"synthetic-user","password":"synthetic-password"}`
	if w := request("PUT", rolePath, valid, false); w.Code != 400 || !strings.Contains(w.Body.String(), "protected_transport_required") {
		t.Fatal("proxy HTTP incorrectly trusted")
	}
	for _, body := range []string{`{}`, `{"expectedSecretVersion":null}`, `{"expectedSecretVersion":-1}`, `{"expectedSecretVersion":1.5}`, `{"expectedSecretVersion":0,"env":{}}`} {
		if w := request("PUT", rolePath, body, true); w.Code != 400 {
			t.Fatalf("invalid credential lock accepted: %d %s", w.Code, w.Body)
		}
	}
	if store.saved != 0 {
		t.Fatal("invalid request reached storage")
	}
	w := request("PUT", rolePath, valid, true)
	var ref workspacedomain.RoleRef
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ref) != nil || !ref.Configured || ref.SecretVersion == nil || *ref.SecretVersion != 1 || strings.Contains(w.Body.String(), "synthetic-") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("credential response: %d %s", w.Code, w.Body)
	}
	store.missingKey = true
	if w := request("PUT", rolePath, valid, true); w.Code != 503 || !strings.Contains(w.Body.String(), "secrets_unavailable") {
		t.Fatal("missing-key response must be 503")
	}
	if w := request("GET", endpoint, "", true); w.Code != http.StatusOK {
		t.Fatal("owner-derived URL requires no query")
	}
	if w := request("GET", endpoint+"?workspaceId="+core.NewID(), "", true); w.Code != 404 {
		t.Fatal("mismatched scope accepted")
	}
}

func TestWorkspaceDispatchAndExecutionGate(t *testing.T) {
	w := workspacedomain.Workspace{ID: core.NewID(), Roles: []workspacedomain.RoleRef{}, WorkspaceSettings: workspacedomain.WorkspaceSettings{Revision: 1, Sites: []workspacedomain.WorkspaceSite{}, TimeoutMS: 60000}}
	a := rundomain.Assignment{Run: rundomain.Run{ID: core.NewID(), WorkspaceID: w.ID, Kind: "author", ScriptOrigin: "ai", WorkspaceContext: workspacedomain.ScopeContext(w), WorkspaceSettings: &w.WorkspaceSettings}, AttemptID: core.NewID(), Author: &author.AuthorInput{SkillID: "workspace-author", SkillVersion: "1", AllowedTools: []string{}, Messages: []core.ChatMessage{{Role: "user", Content: "訪談"}}}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	peer := &recordPeer{}
	engine := newFixtureEngine(newFlowStore(), log)
	session := attachDispatchTest(t, engine, "manager-test", peer)
	if err := engine.SendDispatch(session, server.DispatchFor(a), "dispatch"); err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(peer.messages[0].Payload, &wire); err != nil {
		t.Fatal(err)
	}
	var author map[string]json.RawMessage
	if json.Unmarshal(wire["author"], &author) != nil || string(wire["scriptOrigin"]) != `"ai"` || string(wire["testId"]) != "null" || string(author["editingSessionId"]) != "null" || string(author["allowedTools"]) != "[]" || wire["workspaceContext"] == nil || wire["workspaceId"] == nil {
		t.Fatalf("wire shape: %s", peer.messages[0].Payload)
	}
	for _, forbidden := range []string{"requiredPolicyVersion", "workspaceSnapshot", "owner", "mode", "password"} {
		if bytes.Contains(peer.messages[0].Payload, []byte(`"`+forbidden+`"`)) {
			t.Fatalf("unexpected wire field %s", forbidden)
		}
	}
	if !offlineAuthorAllowed(a) {
		t.Fatal("A availability gate")
	}
	a.Author.SkillID = "test-author"
	a.Author.AllowedTools = []string{"read_draft", "read_validation_report", "update_draft"}
	if !offlineAuthorAllowed(a) {
		t.Fatal("safe editing tools rejected")
	}
	a.Author.AllowedTools = append(a.Author.AllowedTools, "request_validation")
	if offlineAuthorAllowed(a) {
		t.Fatal("network validation tool allowed")
	}
	a.Kind = "run"
	if offlineAuthorAllowed(a) {
		t.Fatal("arbitrary script execution allowed")
	}
}
