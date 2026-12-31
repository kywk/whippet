package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/notice"
)

// agentAdminBodyLimit bounds every agent management body.
const agentAdminBodyLimit = 32 << 10

// AgentSecretStore seals write-only secrets. NewAgentSecretRef reserves the
// server-side reference a source version will point at; StoreAgentSecret seals
// the plaintext for that source once it exists. Plaintext is never returned.
type AgentSecretStore interface {
	AgentSecretsAvailable() bool
	NewAgentSecretRef() string
	StoreAgentSecret(ctx context.Context, sourceID, ref, plaintext string) error
	AgentSecretConfigured(ctx context.Context, ref string) (bool, error)
}

// AgentProbeItem is one fixed-shape check result; upstream bodies are never kept.
type AgentProbeItem struct {
	Check     string `json:"check"`
	Status    string `json:"status"` // ok | failed | unsupported
	Reason    string `json:"reason,omitempty"`
	LatencyMS int64  `json:"latencyMs,omitempty"`
}

type AgentProbeResult struct {
	TraceID   string           `json:"traceId"`
	CheckedAt time.Time        `json:"checkedAt"`
	Items     []AgentProbeItem `json:"items"`
}

// AgentProber is implemented by AA-02's modelchannel Probe. checks are a
// subset of model, tool and handshake.
type AgentProber interface {
	ProbeSource(ctx context.Context, source agentaccess.Source, checks []string) (AgentProbeResult, error)
}

// AgentAdmin groups what the management routes need. Nil Admin disables them.
type AgentAdmin struct {
	Admin   agentaccess.Admin
	Secrets AgentSecretStore
	Prober  AgentProber
}

type agentAdminState struct{ AgentAdmin }

// WithAgentAdmin enables agent source management. Call once before Handler.
func (a *API) WithAgentAdmin(deps AgentAdmin) *API {
	a.agentAdmin = &agentAdminState{AgentAdmin: deps}
	return a
}

func (a *API) registerAgentAdminRoutes(mux *http.ServeMux) {
	if a.agentAdmin == nil || a.agentAdmin.Admin == nil {
		return
	}
	handle := func(p string, next http.HandlerFunc) { mux.Handle(p, boundedRequest(next)) }
	siteRead := func(next http.HandlerFunc) http.HandlerFunc {
		return a.siteAPI(manageSiteWorkspaces, next) // Site Admin and Superadmin
	}
	siteWrite := func(next http.HandlerFunc) http.HandlerFunc {
		return a.siteAPI(manageExecutionNodes, next) // Superadmin only
	}
	ws := func(op core.WorkspaceAccess, next http.HandlerFunc) http.HandlerFunc {
		return a.workspaceAPI(workspaceByID, op, next)
	}
	handle("GET /api/admin/agent-sources", siteRead(a.agentListSources(true)))
	handle("POST /api/admin/agent-sources", siteWrite(a.agentCreateSource(true)))
	handle("GET /api/admin/agent-sources/{sourceId}", siteRead(a.agentGetSource(true)))
	handle("PUT /api/admin/agent-sources/{sourceId}", siteWrite(a.agentUpdateSource(true)))
	handle("POST /api/admin/agent-sources/{sourceId}/probe", siteWrite(a.agentProbe(true)))
	handle("GET /api/admin/agent-policy", siteRead(a.agentGetPolicy))
	handle("PUT /api/admin/agent-policy", siteWrite(a.agentPutPolicy))

	handle("GET /api/workspaces/{id}/agent-sources", ws(core.ManageSettings, a.agentListSources(false)))
	handle("POST /api/workspaces/{id}/agent-sources", ws(core.ManageSettings, a.agentCreateSource(false)))
	handle("GET /api/workspaces/{id}/agent-sources/{sourceId}", ws(core.ManageSettings, a.agentGetSource(false)))
	handle("PUT /api/workspaces/{id}/agent-sources/{sourceId}", ws(core.ManageSettings, a.agentUpdateSource(false)))
	handle("POST /api/workspaces/{id}/agent-sources/{sourceId}/probe", ws(core.ManageSettings, a.agentProbe(false)))
	handle("GET /api/workspaces/{id}/agent-assignments", ws(core.UseTests, a.agentGetAssignments))
	handle("PUT /api/workspaces/{id}/agent-assignments", ws(core.ManageSettings, a.agentPutAssignments))
}

// ---- helpers ---------------------------------------------------------

func (a *API) failAgent(w http.ResponseWriter, err error) {
	var ae *agentaccess.Error
	if errors.As(err, &ae) {
		body := map[string]any{"code": ae.Code, "message": ae.Reason, "retryable": ae.Retryable}
		addReason(body, ae.Notice)
		writeJSON(w, ae.Status, map[string]any{"error": body})
		return
	}
	a.fail(w, err)
}

func readAgentBody(w http.ResponseWriter, r *http.Request, dst any) ([]byte, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentAdminBodyLimit))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil {
		return nil, core.ErrInvalid
	}
	if err := core.DecodeManagementJSON(raw, dst); err != nil {
		return nil, core.ErrInvalid
	}
	return raw, nil
}

func validRequestID(s string) bool { return core.ValidID(s) || (len(s) >= 4 && len(s) <= 96) }

// agentActor builds the service actor from the already authenticated request.
func agentActor(r *http.Request, workspace bool) agentaccess.Actor {
	actor := core.ActorFromContext(r.Context())
	out := agentaccess.Actor{ID: actor.User.ID, Site: actor.User.Role}
	if workspace {
		out.WorkspaceAdmin = core.WorkspaceGrantFromContext(r.Context()).Permissions.ManageSettings
	}
	return out
}

func (a *API) agentRefresh(ctx context.Context) {
	if a.engine != nil {
		a.engine.RefreshLive(ctx)
		a.engine.Wake()
	}
}

// replay runs apply at most once per (actor, workspace, action, requestId) using
// delivery_receipts. The same body replays the stored response; a different
// body is idempotency_conflict. A failed apply stores nothing. The stored body
// never contains one-time secrets.
func (a *API) replay(w http.ResponseWriter, r *http.Request, workspace, action, target, requestID string, raw []byte, apply func() (int, any, error)) error {
	// The workspace goes into the action key, not ReceiptScope.WorkspaceID: that
	// column is a foreign key, and its row lock would block SetAssignments'
	// FOR UPDATE on the same workspace from inside the receipt transaction.
	if workspace != "" {
		action += "@" + workspace
	}
	if target != "" {
		action += ":" + target
	}
	scope := agentaccess.ReceiptScope{PrincipalKind: "user", PrincipalID: core.ActorFromContext(r.Context()).User.ID, WorkspaceID: nil, Action: action, RequestID: requestID}
	rc, err := a.agentAdmin.Admin.WithReceipt(r.Context(), scope, raw, func(*sql.Tx) (json.RawMessage, error) {
		status, body, err := apply()
		if err != nil {
			return nil, err
		}
		enc, err := json.Marshal(map[string]any{"status": status, "body": body})
		return enc, err
	})
	if err != nil {
		return err
	}
	var stored struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(rc.Result, &stored); err != nil || stored.Status == 0 {
		return agentaccess.Noticed(http.StatusConflict, "unknown_result", notice.ReceiptNotReplayable.Text())
	}
	if rc.Replayed {
		w.Header().Set("Idempotent-Replay", "true")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(stored.Status)
	_, _ = w.Write(append(stored.Body, '\n'))
	return nil
}

// ---- source views ----------------------------------------------------

type agentConfigIn struct {
	BaseURL      string          `json:"baseURL"`
	Protocol     string          `json:"protocol"`
	Model        string          `json:"model"`
	Engine       string          `json:"engine"`
	Budget       json.RawMessage `json:"budget"`
	Config       json.RawMessage `json:"config"`
	Secret       string          `json:"secret"`       // create only
	RotateSecret string          `json:"rotateSecret"` // update only
}

type agentSourceView struct {
	ID               string          `json:"id"`
	Scope            string          `json:"scope"`
	OwnerWorkspaceID string          `json:"ownerWorkspaceId,omitempty"`
	Kind             string          `json:"kind"`
	Name             string          `json:"name"`
	Enabled          bool            `json:"enabled"`
	Roles            []string        `json:"roles"`
	Revision         int64           `json:"revision"`
	Version          int             `json:"version"`
	UpdatedAt        time.Time       `json:"updatedAt"`
	Config           agentConfigView `json:"config"`
	Configured       bool            `json:"configured"`
	Health           string          `json:"health"`
	Reason           string          `json:"reason,omitempty"`
	CheckedAt        *time.Time      `json:"checkedAt,omitempty"`
}

type agentConfigView struct {
	BaseURL              string          `json:"baseURL,omitempty"`
	Protocol             string          `json:"protocol,omitempty"`
	Model                string          `json:"model,omitempty"`
	Engine               string          `json:"engine,omitempty"`
	Budget               json.RawMessage `json:"budget,omitempty"`
	Config               json.RawMessage `json:"config,omitempty"`
	CredentialConfigured bool            `json:"credentialConfigured"`
}

func (s *agentAdminState) view(ctx context.Context, src agentaccess.Source) agentSourceView {
	roles := make([]string, 0, len(src.Roles))
	for _, r := range src.Roles {
		roles = append(roles, string(r))
	}
	secretSet := false
	if src.Config.CredentialRef != "" {
		secretSet = true
		if s.Secrets != nil {
			if ok, err := s.Secrets.AgentSecretConfigured(ctx, src.Config.CredentialRef); err == nil {
				secretSet = ok
			}
		}
	}
	v := agentSourceView{
		ID: src.ID, Scope: string(src.Scope), OwnerWorkspaceID: src.OwnerWorkspaceID, Kind: string(src.Kind),
		Name: src.Name, Enabled: src.Enabled, Roles: roles, Revision: src.Revision, Version: src.Version, UpdatedAt: src.UpdatedAt,
		Config: agentConfigView{
			BaseURL: src.Config.Endpoint, Protocol: src.Config.Protocol, Model: src.Config.Model, Engine: src.Config.Engine,
			Budget: src.Config.Policy, Config: src.Config.Extra, CredentialConfigured: secretSet,
		},
		Health: "unchecked",
	}
	switch src.Kind {
	case agentaccess.KindDirect:
		v.Configured = src.Config.Endpoint != "" && src.Config.Model != "" && secretSet
		if !v.Configured {
			v.Reason = "not_configured"
		}
	case agentaccess.KindCorgi:
		extra, _ := corgi.ParseParentExtra(src.Config.Extra)
		v.Configured = src.Config.Endpoint != "" && extra.Project != "" && secretSet
		if !v.Configured {
			v.Reason = "not_configured"
		}
	default:
		v.Configured = true
	}
	if h, err := s.Admin.ReadHealth(ctx, src.ID); err == nil && h.Status != "unknown" && h.SourceVersion == src.Version {
		t := h.CheckedAt
		v.Health, v.CheckedAt = h.Status, &t
		if h.Reason != "" {
			v.Reason = h.Reason
		}
	}
	return v
}

func parseRoles(in []string) ([]agentaccess.Role, error) {
	if in == nil {
		return nil, nil
	}
	seen := map[agentaccess.Role]bool{}
	out := make([]agentaccess.Role, 0, len(in))
	for _, s := range in {
		r := agentaccess.Role(s)
		if !r.Valid() || seen[r] {
			return nil, core.ErrInvalid
		}
		seen[r] = true
		out = append(out, r)
	}
	return out, nil
}

// buildConfig maps the write shape to the service shape. previousRef carries
// the existing credential reference on updates. When a secret is supplied it
// reserves a fresh reference and returns the plaintext to seal after the
// source version exists (agent_source_secrets references the source).
func (s *agentAdminState) buildConfig(in agentConfigIn, previousRef string, creating bool) (cfg agentaccess.SourceConfig, ref, plaintext string, err error) {
	cfg = agentaccess.SourceConfig{
		Endpoint: in.BaseURL, Protocol: in.Protocol, Model: in.Model, Engine: in.Engine,
		Policy: in.Budget, Extra: in.Config, CredentialRef: previousRef,
	}
	plaintext = in.RotateSecret
	if creating {
		plaintext = in.Secret
		if in.RotateSecret != "" {
			return cfg, "", "", core.ErrInvalid
		}
	} else if in.Secret != "" {
		return cfg, "", "", core.ErrInvalid
	}
	if plaintext != "" {
		if s.Secrets == nil || !s.Secrets.AgentSecretsAvailable() {
			return cfg, "", "", agentaccess.Noticed(http.StatusServiceUnavailable, "not_configured", notice.SecretStorageDisabled.Text())
		}
		ref = s.Secrets.NewAgentSecretRef()
		cfg.CredentialRef = ref
	}
	return cfg, ref, plaintext, nil
}

// ---- sources ---------------------------------------------------------

func (a *API) agentScope(r *http.Request, site bool) (workspace *string, wsID string) {
	if site {
		return nil, ""
	}
	id := core.WorkspaceGrantFromContext(r.Context()).WorkspaceID
	return &id, id
}

// inScope hides sources that belong to another scope or workspace.
func inScope(src agentaccess.Source, site bool, wsID string) bool {
	if site {
		return src.Scope == agentaccess.ScopeSite
	}
	return src.Scope == agentaccess.ScopeWorkspace && src.OwnerWorkspaceID == wsID
}

func (a *API) agentListSources(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, _ := a.agentScope(r, site)
		items, err := a.agentAdmin.Admin.ListSources(r.Context(), ws)
		if err != nil {
			a.failAgent(w, err)
			return
		}
		out := make([]agentSourceView, 0, len(items))
		for _, it := range items {
			out = append(out, a.agentAdmin.view(r.Context(), it))
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out})
	}
}

func (a *API) agentLoadSource(w http.ResponseWriter, r *http.Request, site bool) (agentaccess.Source, string, bool) {
	id := r.PathValue("sourceId")
	_, wsID := a.agentScope(r, site)
	if !core.ValidID(id) {
		a.fail(w, core.ErrInvalid)
		return agentaccess.Source{}, "", false
	}
	src, err := a.agentAdmin.Admin.GetSource(r.Context(), id)
	if err != nil {
		a.failAgent(w, err)
		return agentaccess.Source{}, "", false
	}
	if !site && src.Scope == agentaccess.ScopeSite {
		// Site sources are readable by a workspace only when shared with it.
		visible, err := a.agentAdmin.Admin.ListSources(r.Context(), &wsID)
		if err != nil {
			a.failAgent(w, err)
			return agentaccess.Source{}, "", false
		}
		for _, v := range visible {
			if v.ID == src.ID {
				return src, wsID, true
			}
		}
		a.fail(w, core.ErrNotFound)
		return agentaccess.Source{}, "", false
	}
	if !inScope(src, site, wsID) {
		a.fail(w, core.ErrNotFound)
		return agentaccess.Source{}, "", false
	}
	return src, wsID, true
}

func (a *API) agentGetSource(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		src, _, ok := a.agentLoadSource(w, r, site)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, a.agentAdmin.view(r.Context(), src))
	}
}

func (a *API) agentCreateSource(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequestID string        `json:"requestId"`
			Name      string        `json:"name"`
			Kind      string        `json:"kind"`
			Enabled   bool          `json:"enabled"`
			Roles     []string      `json:"roles"`
			Config    agentConfigIn `json:"config"`
		}
		raw, err := readAgentBody(w, r, &body)
		if err != nil || !validRequestID(body.RequestID) || body.Name == "" {
			a.fail(w, core.ErrInvalid)
			return
		}
		kind := agentaccess.Kind(body.Kind)
		switch kind {
		case agentaccess.KindDirect, agentaccess.KindExternal:
		case agentaccess.KindCorgi:
			if !site {
				a.failAgent(w, agentaccess.Noticed(http.StatusForbidden, "forbidden", notice.CorgiSourceForbidden.Text()))
				return
			}
		default:
			a.fail(w, core.ErrInvalid)
			return
		}
		roles, err := parseRoles(body.Roles)
		if err != nil {
			a.fail(w, err)
			return
		}
		if roles == nil {
			roles = append([]agentaccess.Role(nil), agentaccess.Roles...)
		}
		if !protectedWhenSecret(r, body.Config.Secret) {
			a.fail(w, errManagementTransport)
			return
		}
		ws, wsID := a.agentScope(r, site)
		err = a.replay(w, r, wsID, "create-source", "", body.RequestID, raw, func() (int, any, error) {
			cfg, ref, plaintext, err := a.agentAdmin.buildConfig(body.Config, "", true)
			if err != nil {
				return 0, nil, err
			}
			src, err := a.agentAdmin.Admin.CreateSource(r.Context(), agentActor(r, !site), agentaccess.CreateSourceInput{
				WorkspaceID: ws, Kind: kind, Name: body.Name, Enabled: body.Enabled, Roles: roles, Config: cfg,
			})
			if err != nil {
				return 0, nil, err
			}
			if plaintext != "" {
				if err := a.agentAdmin.Secrets.StoreAgentSecret(r.Context(), src.ID, ref, plaintext); err != nil {
					return 0, nil, err
				}
			}
			return http.StatusCreated, a.agentAdmin.view(r.Context(), src), nil
		})
		if err != nil {
			a.failAgent(w, err)
		}
	}
}

func protectedWhenSecret(r *http.Request, secret string) bool {
	return secret == "" || protectedCredentialTransport(r)
}

func (a *API) agentUpdateSource(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequestID        string         `json:"requestId"`
			ExpectedRevision *int64         `json:"expectedRevision"`
			Name             *string        `json:"name"`
			Enabled          *bool          `json:"enabled"`
			Roles            []string       `json:"roles"`
			Config           *agentConfigIn `json:"config"`
		}
		raw, err := readAgentBody(w, r, &body)
		if err != nil || !validRequestID(body.RequestID) || body.ExpectedRevision == nil {
			a.fail(w, core.ErrInvalid)
			return
		}
		src, wsID, ok := a.agentLoadSource(w, r, site)
		if !ok {
			return
		}
		if !inScope(src, site, wsID) { // shared site sources are read-only here
			a.fail(w, core.ErrForbidden)
			return
		}
		roles, err := parseRoles(body.Roles)
		if err != nil {
			a.fail(w, err)
			return
		}
		if body.Config != nil && !protectedWhenSecret(r, body.Config.RotateSecret) {
			a.fail(w, errManagementTransport)
			return
		}
		err = a.replay(w, r, wsID, "update-source", src.ID, body.RequestID, raw, func() (int, any, error) {
			in := agentaccess.UpdateSourceInput{ExpectedRevision: *body.ExpectedRevision, Name: body.Name, Enabled: body.Enabled, Roles: roles}
			var ref, plaintext string
			if body.Config != nil {
				cfg, newRef, plain, err := a.agentAdmin.buildConfig(*body.Config, src.Config.CredentialRef, false)
				if err != nil {
					return 0, nil, err
				}
				in.Config, ref, plaintext = &cfg, newRef, plain
			}
			if in.Config != nil {
				if err := a.corgiSourceChangeGuard(r.Context(), src, *in.Config); err != nil {
					return 0, nil, err
				}
			}
			updated, err := a.agentAdmin.Admin.UpdateSource(r.Context(), agentActor(r, !site), src.ID, in)
			if err != nil {
				return 0, nil, err
			}
			if plaintext != "" {
				if err := a.agentAdmin.Secrets.StoreAgentSecret(r.Context(), src.ID, ref, plaintext); err != nil {
					return 0, nil, err
				}
			}
			if body.Enabled != nil && !*body.Enabled || roles != nil {
				a.agentRefresh(r.Context())
			}
			return http.StatusOK, a.agentAdmin.view(r.Context(), updated), nil
		})
		if err != nil {
			a.failAgent(w, err)
		}
	}
}

func (a *API) agentProbe(site bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequestID string   `json:"requestId"`
			Checks    []string `json:"checks"`
		}
		if _, err := readAgentBody(w, r, &body); err != nil || !validRequestID(body.RequestID) {
			a.fail(w, core.ErrInvalid)
			return
		}
		src, wsID, ok := a.agentLoadSource(w, r, site)
		if !ok {
			return
		}
		if !inScope(src, site, wsID) {
			a.fail(w, core.ErrForbidden)
			return
		}
		if a.agentAdmin.Prober == nil {
			disabled := agentaccess.Noticed(http.StatusServiceUnavailable, "provider_unavailable", notice.ProbeDisabled.Text())
			disabled.Retryable = true
			a.failAgent(w, disabled)
			return
		}
		checks := body.Checks
		if len(checks) == 0 {
			checks = []string{"model", "tool"}
			if src.Kind != agentaccess.KindDirect {
				checks = []string{"handshake"}
			}
		}
		seen := map[string]bool{}
		for _, c := range checks {
			if (c != "model" && c != "tool" && c != "handshake") || seen[c] {
				a.fail(w, core.ErrInvalid)
				return
			}
			seen[c] = true
		}
		result, err := a.agentAdmin.Prober.ProbeSource(r.Context(), src, checks)
		if err != nil {
			a.failAgent(w, err)
			return
		}
		status, reason := "ok", ""
		for _, it := range result.Items {
			if it.Status != "ok" {
				status, reason = "failed", it.Reason
				break
			}
		}
		checkRows := make([]agentaccess.ProbeCheck, 0, len(result.Items))
		for _, it := range result.Items {
			checkRows = append(checkRows, agentaccess.ProbeCheck{Name: it.Check, Status: it.Status, Detail: it.Reason})
		}
		if _, err := a.agentAdmin.Admin.RecordHealth(r.Context(), agentActor(r, !site), src.ID, status, checkRows, reason, result.TraceID); err != nil {
			a.failAgent(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}
}

// ---- policy ----------------------------------------------------------

type agentGrantWorkspace struct {
	WorkspaceID string   `json:"workspaceId"`
	Roles       []string `json:"roles"`
}

type agentGrantSource struct {
	SourceID   string                `json:"sourceId"`
	Workspaces []agentGrantWorkspace `json:"workspaces"`
}

func (a *API) agentPolicyView(ctx context.Context) (map[string]any, error) {
	admin := a.agentAdmin.Admin
	policy, err := admin.GetPolicy(ctx)
	if err != nil {
		return nil, err
	}
	defs, err := admin.ListRoleDefaults(ctx)
	if err != nil {
		return nil, err
	}
	defaults := map[string]*string{}
	for _, role := range agentaccess.Roles {
		defaults[string(role)] = nil
	}
	for _, d := range defs {
		id := d.SourceID
		defaults[string(d.Role)] = &id
	}
	sources, err := admin.ListSources(ctx, nil)
	if err != nil {
		return nil, err
	}
	grants := []agentGrantSource{}
	for _, src := range sources {
		list, err := admin.ListGrants(ctx, src.ID)
		if err != nil {
			return nil, err
		}
		byWS := map[string][]string{}
		for _, g := range list {
			byWS[g.WorkspaceID] = append(byWS[g.WorkspaceID], string(g.Role))
		}
		entry := agentGrantSource{SourceID: src.ID, Workspaces: []agentGrantWorkspace{}}
		ids := make([]string, 0, len(byWS))
		for id := range byWS {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			sort.Strings(byWS[id])
			entry.Workspaces = append(entry.Workspaces, agentGrantWorkspace{WorkspaceID: id, Roles: byWS[id]})
		}
		grants = append(grants, entry)
	}
	return map[string]any{"policy": policy, "defaults": defaults, "grants": grants}, nil
}

func (a *API) agentGetPolicy(w http.ResponseWriter, r *http.Request) {
	view, err := a.agentPolicyView(r.Context())
	if err != nil {
		a.failAgent(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) agentPutPolicy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID              string             `json:"requestId"`
		ExpectedRevision       *int64             `json:"expectedRevision"`
		AllowedOrigins         []string           `json:"allowedOrigins"`
		AllowWorkspaceDirect   bool               `json:"allowWorkspaceDirect"`
		AllowWorkspaceExternal bool               `json:"allowWorkspaceExternal"`
		Defaults               map[string]*string `json:"defaults"`
		Grants                 []agentGrantSource `json:"grants"`
	}
	raw, err := readAgentBody(w, r, &body)
	if err != nil || !validRequestID(body.RequestID) || body.ExpectedRevision == nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	for role, id := range body.Defaults {
		if !agentaccess.Role(role).Valid() || id != nil && !core.ValidID(*id) {
			a.fail(w, core.ErrInvalid)
			return
		}
	}
	type grantTarget struct {
		sourceID, workspaceID string
		roles                 []agentaccess.Role
	}
	var targets []grantTarget
	sourceSeen := map[string]bool{}
	for _, g := range body.Grants {
		if !core.ValidID(g.SourceID) || sourceSeen[g.SourceID] {
			a.fail(w, core.ErrInvalid)
			return
		}
		sourceSeen[g.SourceID] = true
		wsSeen := map[string]bool{}
		for _, w2 := range g.Workspaces {
			roles, err := parseRoles(w2.Roles)
			if err != nil || !core.ValidID(w2.WorkspaceID) || wsSeen[w2.WorkspaceID] {
				a.fail(w, core.ErrInvalid)
				return
			}
			wsSeen[w2.WorkspaceID] = true
			targets = append(targets, grantTarget{g.SourceID, w2.WorkspaceID, roles})
		}
	}
	admin := a.agentAdmin.Admin
	actor := agentActor(r, false)
	err = a.replay(w, r, "", "put-policy", "", body.RequestID, raw, func() (int, any, error) {
		origins := body.AllowedOrigins
		if origins == nil {
			origins = []string{}
		}
		bundle := agentaccess.PolicyBundle{
			Policy:   agentaccess.Policy{AllowedOrigins: origins, AllowWorkspaceDirect: body.AllowWorkspaceDirect, AllowWorkspaceExternal: body.AllowWorkspaceExternal},
			Defaults: map[agentaccess.Role]*string{},
		}
		for role, id := range body.Defaults {
			bundle.Defaults[agentaccess.Role(role)] = id
		}
		revoked := false
		for _, g := range body.Grants {
			existing, err := admin.ListGrants(r.Context(), g.SourceID)
			if err != nil {
				return 0, nil, err
			}
			want := map[string][]agentaccess.Role{}
			for _, t := range targets {
				if t.sourceID == g.SourceID {
					want[t.workspaceID] = t.roles
				}
			}
			touched := map[string]bool{}
			for _, e := range existing {
				touched[e.WorkspaceID] = true
				if !containsRole(want[e.WorkspaceID], e.Role) {
					revoked = true
				}
			}
			for id := range want {
				touched[id] = true
			}
			for id := range touched {
				bundle.Grants = append(bundle.Grants, agentaccess.GrantSet{SourceID: g.SourceID, WorkspaceID: id, Roles: want[id]})
			}
		}
		if _, err := admin.ApplyPolicy(r.Context(), actor, *body.ExpectedRevision, bundle); err != nil {
			return 0, nil, err
		}
		if revoked {
			a.agentRefresh(r.Context()) // active work re-checks its grant now
		}
		view, err := a.agentPolicyView(r.Context())
		return http.StatusOK, view, err
	})
	if err != nil {
		a.failAgent(w, err)
	}
}

func containsRole(list []agentaccess.Role, r agentaccess.Role) bool {
	for _, v := range list {
		if v == r {
			return true
		}
	}
	return false
}

// ---- assignments -----------------------------------------------------

func (a *API) agentGetAssignments(w http.ResponseWriter, r *http.Request) {
	_, wsID := a.agentScope(r, false)
	view, err := a.agentAdmin.Admin.GetAssignments(r.Context(), wsID)
	if err != nil {
		a.failAgent(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) agentPutAssignments(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID        string `json:"requestId"`
		ExpectedRevision *int64 `json:"expectedRevision"`
		Assignments      []struct {
			Role     string  `json:"role"`
			SourceID *string `json:"sourceId"`
		} `json:"assignments"`
	}
	raw, err := readAgentBody(w, r, &body)
	if err != nil || !validRequestID(body.RequestID) || body.ExpectedRevision == nil || len(body.Assignments) == 0 {
		a.fail(w, core.ErrInvalid)
		return
	}
	var inputs []agentaccess.AssignmentInput
	seen := map[string]bool{}
	for _, it := range body.Assignments {
		role := agentaccess.Role(it.Role)
		if !role.Valid() || seen[it.Role] || it.SourceID != nil && !core.ValidID(*it.SourceID) {
			a.fail(w, core.ErrInvalid)
			return
		}
		seen[it.Role] = true
		inputs = append(inputs, agentaccess.AssignmentInput{Role: role, SourceID: it.SourceID})
	}
	_, wsID := a.agentScope(r, false)
	err = a.replay(w, r, wsID, "put-assignments", "", body.RequestID, raw, func() (int, any, error) {
		view, err := a.agentAdmin.Admin.SetAssignments(r.Context(), agentActor(r, true), wsID, *body.ExpectedRevision, inputs)
		if err != nil {
			return 0, nil, err
		}
		a.agentRefresh(r.Context())
		if a.corgiAdmin != nil {
			// Only the intent is written here; Corgi is called in the background.
			link, created, err := a.corgiAdmin.RecordIntent(r.Context(), wsID)
			switch {
			case err == nil && created:
				return http.StatusAccepted, map[string]any{"revision": view.Revision, "assignments": view.Assignments, "linkId": link.LinkID}, nil
			case err != nil && !errors.Is(err, corgi.ErrNoCorgiAssignment):
				return 0, nil, err
			}
		}
		return http.StatusOK, view, nil
	})
	if err != nil {
		a.failAgent(w, err)
	}
}
