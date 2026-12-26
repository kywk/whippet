package assembly

import (
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/whippet/whippet/services/server/internal/httpapi"
)

const xaPath = "/mcp/interactive/v1"
const xaInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"xa","version":"1"}}}`
const xaCall = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workspace_list","arguments":{}}}`

func xaRequest(h http.Handler, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://whippet.example"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestXA01A0A1HTTP(t *testing.T) {
	issuer := newXAIssuer(t)
	for _, enabled := range []bool{false, true, false} {
		api := newFixtureAPI(nil, nil, nil, "manager", slog.Default())
		if enabled {
			issuer.enable(t, api, nil)
		}
		h := api.Handler(nil)
		if enabled {
			for claim, value := range map[string]any{"tid": "foreign", "aud": "other", "exp": 1, "azp": "unknown", "idtyp": "app", "scp": "", "oid": ""} {
				w := xaRequest(h, xaPath, issuer.token(t, map[string]any{claim: value}), xaCall)
				want := 401
				if claim == "scp" {
					want = 403
				}
				if w.Code != want {
					t.Errorf("%s: %d", claim, w.Code)
				}
			}
		}
		for _, token := range []string{"", "agent-token", "malformed.jwt.token"} {
			w := xaRequest(h, xaPath, token, xaInit)
			if !enabled && w.Code != 404 {
				t.Errorf("disabled: %d", w.Code)
			}
			if enabled && (w.Code != 401 || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Bearer")) {
				t.Errorf("enabled: want 401 Bearer challenge, got %d", w.Code)
			}
		}
	}
}

type xaIssuer struct {
	key    *rsa.PrivateKey
	server *httptest.Server
	oidc   bool
}

func newXAIssuer(t *testing.T) xaIssuer {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &k.PublicKey, KeyID: "test", Use: "sig", Algorithm: "RS256"}}})
	}))
	t.Cleanup(s.Close)
	return xaIssuer{key: k, server: s}
}
func (i xaIssuer) enable(t *testing.T, api *httpapi.API, db *sql.DB) {
	i.enableTools(t, api, db, []string{"workspace_list"})
}
func (i xaIssuer) enableTools(t *testing.T, api *httpapi.API, db *sql.DB, tools []string) {
	names, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/profiles.json"
	kind := "entra"
	if i.oidc {
		kind = "oidc"
	}
	if err := os.WriteFile(path, []byte(`[{"id":"enterprise","kind":"`+kind+`","issuer":"https://issuer.example","tenant":"tenant","audience":"api","clientId":"client","jwksUrl":"`+i.server.URL+`","tools":`+string(names)+`}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := configureInteractive(api, db, path, i.server.Client().Transport); err != nil {
		t.Fatal(err)
	}
}
func (i xaIssuer) token(t *testing.T, overrides map[string]any) string {
	c := map[string]any{"iss": "https://issuer.example", "aud": "api", "tid": "tenant", "oid": "user", "azp": "client", "scp": "whippet.read", "exp": time.Now().Unix() + 600, "iat": time.Now().Unix()}
	typ := jose.ContentType("JWT")
	if i.oidc {
		typ = "at+jwt"
		delete(c, "scp")
		delete(c, "oid")
		delete(c, "azp")
		c["sub"] = "user"
		c["client_id"] = "client"
		c["scope"] = "whippet.read"
	}
	for k, v := range overrides {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	data, _ := json.Marshal(c)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: i.key}, new(jose.SignerOptions).WithType(typ).WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := signer.Sign(data)
	if err != nil {
		t.Fatal(err)
	}
	token, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestXA01OIDCRequiresDelegatedUser(t *testing.T) {
	issuer := newXAIssuer(t)
	issuer.oidc = true
	api := newFixtureAPI(nil, nil, nil, "manager", slog.Default())
	issuer.enable(t, api, nil)
	h := api.Handler(nil)
	for _, tc := range []struct {
		claims map[string]any
		want   int
	}{
		{nil, 401},
		{map[string]any{"idtyp": "app"}, 401},
		{map[string]any{"idtyp": "user", "scope": "other"}, 403},
		{map[string]any{"idtyp": "user", "sub": ""}, 401},
	} {
		w := xaRequest(h, xaPath, issuer.token(t, tc.claims), xaCall)
		if w.Code != tc.want {
			t.Errorf("want %d got %d", tc.want, w.Code)
		}
	}
}

func TestXA01RejectsWrongSignatureAndIDToken(t *testing.T) {
	issuer := newXAIssuer(t)
	api := newFixtureAPI(nil, nil, nil, "manager", slog.Default())
	issuer.enable(t, api, nil)
	h := api.Handler(nil)
	for _, token := range []string{newXAIssuer(t).token(t, nil), issuer.token(t, map[string]any{"scp": nil}), issuer.token(t, map[string]any{"nbf": time.Now().Unix() + 600})} {
		if w := xaRequest(h, xaPath, token, xaInit); w.Code != 401 {
			t.Errorf("want 401 got %d", w.Code)
		}
	}
}
