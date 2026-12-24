package corgi

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	corgisdk "github.com/kywk/corgi/sdks/go"
	"github.com/kywk/rudy"
	managed "github.com/kywk/rudy/corgi"
	"github.com/whippet/whippet/services/server/internal/core"
)

// ParentExtra is the non-secret parent description kept in the corgi source's
// config JSON. The Gateway URL is the source endpoint; the Workspace API Key is
// the sealed credential.
type ParentExtra struct {
	Project      string `json:"project"`
	AccessClient string `json:"accessClient,omitempty"`
}

var parentRefPattern = regexp.MustCompile(`^(prj_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[a-z0-9][a-z0-9-]{1,61}[a-z0-9])$`)
var accessClientPattern = regexp.MustCompile(`^ac_[a-zA-Z0-9_-]{1,125}$`)

// ParentSettings is everything needed to talk to the parent project.
type ParentSettings struct {
	SourceID, Endpoint, Project, AccessClient, APIKey string
	Version                                           int
	// HTTPClient is a test seam for a Gateway with a private CA. Production
	// leaves it nil.
	HTTPClient *http.Client
}

// Configured reports whether the settings can connect.
func (s ParentSettings) Configured() bool {
	return s.Endpoint != "" && s.Project != "" && s.APIKey != ""
}

func (s ParentSettings) client() *corgisdk.Client {
	c := corgisdk.NewClient(s.Endpoint, s.APIKey)
	c.HTTPClient = s.HTTPClient
	return c
}

// ParseParentExtra validates the config JSON of a corgi source.
func ParseParentExtra(raw json.RawMessage) (ParentExtra, error) {
	var e ParentExtra
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return e, nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return e, fmt.Errorf("%w: corgi config", core.ErrInvalid)
	}
	if e.Project != "" && !parentRefPattern.MatchString(e.Project) {
		return e, fmt.Errorf("%w: corgi project reference", core.ErrInvalid)
	}
	if e.AccessClient != "" && !accessClientPattern.MatchString(e.AccessClient) {
		return e, fmt.Errorf("%w: corgi access client", core.ErrInvalid)
	}
	return e, nil
}

// ValidateGatewayURL requires https (plain http only for loopback tests), no
// userinfo, query or fragment.
func ValidateGatewayURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return fmt.Errorf("%w: gateway URL", core.ErrInvalid)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		h := u.Hostname()
		if h == "localhost" || h == "127.0.0.1" || h == "::1" {
			return nil
		}
	}
	return fmt.Errorf("%w: gateway URL must be https", core.ErrInvalid)
}

// KeyOpener returns the plaintext Workspace API Key for a sealed reference.
type KeyOpener func(ctx context.Context, sourceID, ref string) (string, error)

// LoadParentSettings reads the current version of a corgi source and opens its
// key. A missing key yields settings without APIKey (Configured()==false).
func LoadParentSettings(ctx context.Context, db *sql.DB, open KeyOpener, sourceID string) (ParentSettings, error) {
	var s ParentSettings
	var endpoint, ref sql.NullString
	var extra []byte
	var kind string
	err := db.QueryRowContext(ctx, `SELECT s.kind,s.current_version,v.endpoint,v.config,v.credential_ref::text
FROM agent_sources s JOIN agent_source_versions v ON v.source_id=s.id AND v.version=s.current_version WHERE s.id=$1`, sourceID).
		Scan(&kind, &s.Version, &endpoint, &extra, &ref)
	if errors.Is(err, sql.ErrNoRows) {
		return s, core.ErrNotFound
	}
	if err != nil {
		return s, err
	}
	if kind != "corgi" {
		return s, fmt.Errorf("%w: not a corgi source", core.ErrInvalid)
	}
	e, err := ParseParentExtra(extra)
	if err != nil {
		return s, err
	}
	s.SourceID, s.Endpoint, s.Project, s.AccessClient = sourceID, endpoint.String, e.Project, e.AccessClient
	if ref.Valid && open != nil {
		if s.APIKey, err = open(ctx, sourceID, ref.String); err != nil {
			return s, fmt.Errorf("corgi key unavailable: %w", err)
		}
	}
	return s, nil
}

// ---- diagnostics -----------------------------------------------------------

type ParentCheck struct {
	Check  string `json:"check"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}
type ParentReport struct {
	ProjectID string        `json:"projectId"`
	CheckedAt time.Time     `json:"checkedAt"`
	Checks    []ParentCheck `json:"checks"`
	OK        bool          `json:"ok"`
}

var aliases = [...]string{"workspace-setup", "qa-author"}

type discoveredAgent corgisdk.Agent

func (a discoveredAgent) availability() (bool, string) {
	switch {
	case a.Alias == "":
		return false, "alias_not_published"
	case a.Status == "available":
		return true, ""
	case a.Status == "paused":
		return false, "alias_paused"
	default:
		return false, "alias_status_unknown"
	}
}

// The site administrator approves the exact Gateway, including its prefix.
// Only loopback may use HTTP. Whippet owns the retry schedule.
func (s ParentSettings) managedClient(config rudy.CorgiConfig) (*managed.Client, error) {
	if err := ValidateGatewayURL(s.Endpoint); err != nil {
		return nil, err
	}
	u, _ := url.Parse(s.Endpoint)
	network := rudy.NetworkPolicy{MaxResponseBytes: 8 << 20}
	if u.Scheme == "http" {
		network.PrivateHTTPEndpoints = []string{s.Endpoint}
	} else {
		network.Allowlist = []string{u.Hostname()}
	}
	runtime := rudy.Runtime{Credentials: rudy.MemoryResolver{"workspace": s.APIKey}}
	if s.HTTPClient != nil {
		if tr, ok := s.HTTPClient.Transport.(*http.Transport); ok && tr.TLSClientConfig != nil {
			runtime.RootCAs = tr.TLSClientConfig.RootCAs
		}
	}
	retries := 0
	return managed.New(rudy.Source{
		ID: firstNonEmpty(s.SourceID, "parent-diagnostic"), Version: strconv.Itoa(s.Version),
		Kind: rudy.SourceCorgi, Endpoint: s.Endpoint, CredentialRef: "workspace", Corgi: &config,
		Network: network, Runtime: runtime, MaxReadRetries: &retries,
	})
}

func listAliases(ctx context.Context, s ParentSettings, project string) (map[string]discoveredAgent, error) {
	client, err := s.managedClient(rudy.CorgiConfig{ProjectID: project, Alias: aliases[0]})
	if err != nil {
		return nil, err
	}
	directory, err := client.Discover(ctx)
	if err != nil {
		return nil, err
	}
	found := make(map[string]discoveredAgent, len(directory.Agents))
	for _, a := range directory.Agents {
		found[a.Alias] = discoveredAgent{Alias: a.Alias, Status: a.Status}
	}
	return found, nil
}

func DiagnoseParent(ctx context.Context, s ParentSettings) ParentReport {
	r := ParentReport{ProjectID: s.Project, CheckedAt: time.Now().UTC(), OK: true}
	check := func(name string, ok bool, reason string) {
		line := ParentCheck{Check: name, Status: "ok"}
		if !ok {
			line.Status = "failed"
			line.Reason = reason
			r.OK = false
		}
		r.Checks = append(r.Checks, line)
	}
	if !s.Configured() {
		check("Gateway", false, "not_configured")
		return r
	}
	c := s.client()
	found, err := listAliases(ctx, s, s.Project)
	check("ListAgents", err == nil, "discovery_failed")
	if err == nil {
		for _, name := range aliases {
			ok, reason := found[name].availability()
			check(name, ok, reason)
		}
	}
	keys, err := c.FetchJWKS(ctx)
	valid := false
	for _, k := range keys.Keys {
		pub, e := base64.RawURLEncoding.Strict().DecodeString(k.X)
		if e == nil && len(pub) == 32 && k.Kid != "" && k.Kty == "OKP" && k.Crv == "Ed25519" && (k.Alg == "" || k.Alg == "EdDSA") && (k.Use == "" || k.Use == "sig") {
			valid = true
		}
	}
	check("JWKS", err == nil && valid, "verification_key_unavailable")
	return r
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// ModelKeyVault opens sealed keys (workspace.SecretVault satisfies it).
type ModelKeyVault interface {
	OpenModelKey(aad, nonce, ciphertext []byte) (string, error)
}

// VaultKeyOpener reads the sealed Workspace API Key from agent_source_secrets
// and opens it with the deployment vault. aad must match the sealing side.
func VaultKeyOpener(db *sql.DB, vault func() ModelKeyVault, aad func(sourceID, ref string) []byte) KeyOpener {
	return func(ctx context.Context, sourceID, ref string) (string, error) {
		v := vault()
		if v == nil {
			return "", errors.New("secret vault not configured")
		}
		var nonce, sealed []byte
		if err := db.QueryRowContext(ctx, `SELECT nonce,ciphertext FROM agent_source_secrets WHERE secret_ref=$1 AND source_id=$2 AND revoked_at IS NULL`,
			ref, sourceID).Scan(&nonce, &sealed); err != nil {
			return "", err
		}
		return v.OpenModelKey(aad(sourceID, ref), nonce, sealed)
	}
}
