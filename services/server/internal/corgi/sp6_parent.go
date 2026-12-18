package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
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

// Fingerprint changes when anything that selects a connection changes. The key
// itself is not included; its rotation shows up as a new source version.
func (s ParentSettings) Fingerprint() string {
	return fmt.Sprintf("%s|%d|%s|%s|%s", s.SourceID, s.Version, s.Endpoint, s.Project, s.AccessClient)
}

func (s ParentSettings) options() corgisdk.Options {
	return corgisdk.Options{
		Endpoint: s.Endpoint, APIKey: s.APIKey, HTTPClient: s.HTTPClient,
		AllowInsecureHTTP: strings.HasPrefix(s.Endpoint, "http://"),
		AppName:           "whippet", MaxAttempts: 2,
	}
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

// Check statuses.
const (
	CheckOK      = "ok"
	CheckFailed  = "failed"
	CheckPending = "pending"
	CheckSkipped = "skipped"
)

// ParentCheck is one named diagnostic line. Detail never contains secrets.
type ParentCheck struct {
	Check  string `json:"check"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// ParentReport is the result of Validate, Plan or Register against the parent.
type ParentReport struct {
	Operation    string        `json:"operation"` // validate | plan | register
	ManifestHash string        `json:"manifestHash,omitempty"`
	TraceID      string        `json:"traceId,omitempty"`
	CheckedAt    time.Time     `json:"checkedAt"`
	AccessClient string        `json:"accessClient,omitempty"`
	ProjectID    string        `json:"projectId,omitempty"`
	Checks       []ParentCheck `json:"checks"`
	// Registered items, present after register.
	RegistrationID string               `json:"registrationId,omitempty"`
	Items          []ParentRegisterItem `json:"items,omitempty"`
	// OK is true only when every check passed (none failed or pending).
	OK bool `json:"ok"`
}

type ParentRegisterItem struct {
	Kind, Name, Status, ActionRequired string
}

func (r *ParentReport) add(c ParentCheck) { r.Checks = append(r.Checks, c) }

func (r *ParentReport) finish() {
	r.OK = true
	for _, c := range r.Checks {
		if c.Status == CheckFailed || c.Status == CheckPending {
			r.OK = false
		}
	}
	sort.SliceStable(r.Checks, func(i, j int) bool { return false })
}

// ValidateParent builds and validates the manifest offline.
func ValidateParent(skillsRoot string, s ParentSettings) ParentReport {
	rep := ParentReport{Operation: "validate", CheckedAt: time.Now().UTC()}
	if _, _, err := s.manifest(skillsRoot, &rep); err != nil {
		return rep
	}
	rep.finish()
	return rep
}

func (s ParentSettings) manifest(skillsRoot string, rep *ParentReport) (*corgisdk.ManifestDocument, corgisdk.Manifest, error) {
	doc, err := SP6Manifest(skillsRoot, s.Project, s.AccessClient)
	if err != nil {
		rep.add(ParentCheck{Check: "manifest", Status: CheckFailed, Reason: "skills_unreadable", Detail: err.Error()})
		rep.finish()
		return nil, corgisdk.Manifest{}, err
	}
	m, err := corgisdk.Validate(corgisdk.ManifestInput{Document: doc})
	if err != nil {
		rep.add(ParentCheck{Check: "manifest", Status: CheckFailed, Reason: sdkReason(err), Detail: errText(err)})
		rep.finish()
		return nil, m, err
	}
	rep.ManifestHash = m.ManifestHash
	rep.add(ParentCheck{Check: "manifest", Status: CheckOK, Detail: fmt.Sprintf("%d requirements, %d skills", len(m.Agents), len(SP6SkillIDs))})
	return doc, m, nil
}

// PlanParent compares the declaration with the Gateway without writing.
func PlanParent(ctx context.Context, skillsRoot string, s ParentSettings) ParentReport {
	return s.runControl(ctx, skillsRoot, false)
}

// RegisterParent submits the missing resources and requirements. It does not
// approve them; the Corgi administrator does that.
func RegisterParent(ctx context.Context, skillsRoot string, s ParentSettings) ParentReport {
	return s.runControl(ctx, skillsRoot, true)
}

func (s ParentSettings) runControl(ctx context.Context, skillsRoot string, write bool) ParentReport {
	rep := ParentReport{Operation: "plan", CheckedAt: time.Now().UTC()}
	if write {
		rep.Operation = "register"
	}
	if !s.Configured() {
		rep.add(ParentCheck{Check: "configuration", Status: CheckFailed, Reason: "not_configured", Detail: "Gateway URL、母案與 Workspace API Key 皆需設定"})
		rep.finish()
		return rep
	}
	doc, _, err := s.manifest(skillsRoot, &rep)
	if err != nil {
		return rep
	}
	o := s.options()
	o.Manifest = &corgisdk.ManifestInput{Document: doc}
	o.Source, o.Registration = "manifest", "auto"
	var res corgisdk.PlanResult
	if write {
		var r corgisdk.RegistrationResult
		r, err = corgisdk.Register(ctx, o)
		res = r.PlanResult
	} else {
		res, err = corgisdk.Plan(ctx, o)
	}
	s.interpret(&rep, res, err, write)
	rep.finish()
	return rep
}

func (s ParentSettings) interpret(rep *ParentReport, res corgisdk.PlanResult, err error, write bool) {
	var sdk *corgisdk.SDKError
	if err != nil && errors.As(err, &sdk) {
		rep.TraceID = sdk.TraceID
		rep.add(ParentCheck{Check: "handshake", Status: CheckFailed, Reason: sdk.Code, Detail: sdk.Message})
		return
	}
	if err != nil && len(res.Projects) == 0 {
		rep.add(ParentCheck{Check: "handshake", Status: CheckFailed, Reason: "transport_error", Detail: errText(err)})
		return
	}
	rep.add(ParentCheck{Check: "handshake", Status: CheckOK, Detail: "protocol " + res.ProtocolVersion})
	if exp := res.APIKey.ExpiresAt; exp != nil {
		st := CheckOK
		if time.Until(*exp) < 7*24*time.Hour {
			st = CheckPending
		}
		rep.add(ParentCheck{Check: "key", Status: st, Detail: "expires " + exp.UTC().Format(time.RFC3339)})
	} else {
		rep.add(ParentCheck{Check: "key", Status: CheckOK, Detail: "no expiry"})
	}
	if len(res.Projects) == 0 {
		rep.add(ParentCheck{Check: "project", Status: CheckFailed, Reason: "project_missing"})
		return
	}
	p := res.Projects[0]
	rep.ProjectID, rep.AccessClient = p.ID, p.AccessClient
	if s.AccessClient != "" && s.AccessClient != p.AccessClient {
		rep.add(ParentCheck{Check: "accessClient", Status: CheckFailed, Reason: "access_client_mismatch", Detail: "握手回傳的 Access Client 與預期不同"})
	} else {
		rep.add(ParentCheck{Check: "accessClient", Status: CheckOK, Detail: p.AccessClient})
	}
	if p.Permissions.CreateSubproject {
		rep.add(ParentCheck{Check: "createSubproject", Status: CheckOK})
	} else {
		rep.add(ParentCheck{Check: "createSubproject", Status: CheckFailed, Reason: "permission_denied", Detail: "母案管理員尚未開放建立子案"})
	}
	have := map[string]bool{}
	for _, a := range p.Permissions.Actions {
		have[a] = true
	}
	for _, need := range []string{"requestAgent", "registerSkill", "discover", "invoke", "read"} {
		if have[need] {
			rep.add(ParentCheck{Check: "permission:" + need, Status: CheckOK})
		} else {
			rep.add(ParentCheck{Check: "permission:" + need, Status: CheckFailed, Reason: "permission_denied"})
		}
	}
	for _, a := range p.Agents {
		c := ParentCheck{Check: "requirement:" + a.Name, Status: CheckOK}
		switch {
		case a.PendingApproval:
			c.Status, c.Reason = CheckPending, "pending_approval"
		case !a.Available:
			c.Status, c.Reason = CheckPending, firstNonEmpty(a.Reason, "unavailable")
		}
		rep.add(c)
	}
	for _, m := range p.Missing {
		st, reason := CheckPending, "missing"
		if write {
			reason = "submitted"
		}
		rep.add(ParentCheck{Check: "resource:" + m.Kind + "/" + m.Name, Status: st, Reason: reason})
	}
	if p.Registration != nil {
		rep.RegistrationID = p.Registration.RegistrationID
		for _, it := range p.Registration.Items {
			rep.Items = append(rep.Items, ParentRegisterItem{Kind: it.Kind, Name: it.Name, Status: it.Status, ActionRequired: it.ActionRequired})
		}
	}
	for _, e := range res.Errors {
		rep.add(ParentCheck{Check: "project", Status: CheckFailed, Reason: e.Code, Detail: e.Message})
	}
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func sdkReason(err error) string {
	var sdk *corgisdk.SDKError
	if errors.As(err, &sdk) {
		return sdk.Code
	}
	return "invalid"
}

// errText keeps diagnostics short and secret-free: SDK messages do not carry
// credentials, other errors are reduced to their type.
func errText(err error) string {
	var sdk *corgisdk.SDKError
	if errors.As(err, &sdk) {
		return sdk.Message
	}
	return strings.SplitN(err.Error(), "\n", 2)[0]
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
