package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ProjectOptions overrides the connection defaults for one project.
// Ref may be omitted when the manifest identifies the project.
type ProjectOptions struct {
	Ref, Source, Registration, HeartbeatProfile string
	Manifest                                    *ManifestInput
}

type WorkspaceInfo struct{ ID, Name string }
type KeyInfo struct {
	Name      string
	ExpiresAt *time.Time
}
type Permissions struct {
	Access, CreateSubproject bool
	Actions                  []string
}

type AgentStatus struct {
	Name, BindingID, Online, Reason, Registration                string
	BindingRevision, ActiveRevision, DesiredRevision             int64
	Enabled, Available, Ready, AllowQueue, PendingApproval       bool
	ObservedAt, LastOnlineAt, OnlineValidUntil, StatusValidUntil time.Time
	Capabilities                                                 []string
	Error                                                        *SDKError
}

type ProjectResult struct {
	Index                       *int
	ID, Name, AccessClient      string
	Slug, ParentProjectID       *string
	Permissions                 Permissions
	Available                   bool
	Revision, ServerMinInterval int64
	Agents                      []AgentStatus
	Missing                     []ResourceIndex
	Errors                      []SDKError
	Registration                *Registration `json:"-"`
}

type RegistrationItem struct {
	ItemID, Kind, Name, Status, ActionRequired, Suggestion, BindingID string
	Revision, BindingRevision                                         int64
	Dependencies                                                      []string
	Error                                                             *SDKError
}
type Registration struct {
	RegistrationID string
	Items          []RegistrationItem
	Errors         []SDKError
}
type PlanResult struct {
	timing                timing
	ProtocolVersion       string
	Supported, Negotiated []string
	Workspace             WorkspaceInfo
	APIKey                KeyInfo
	Projects              []ProjectResult
	Errors                []SDKError
}
type RegistrationResult struct{ PlanResult }

type declaration struct {
	ref, slug, source, mode string
	parent, external        string
	period                  time.Duration
	manifest                Manifest
	body                    []byte
}

func declarations(o Options, explicit bool) ([]declaration, error) {
	entries := slices.Clone(o.ProjectOptions)
	if o.Manifest != nil {
		if len(entries)+len(o.Projects) > 0 {
			return nil, configError("invalid_request", "select one manifest or a project list")
		}
		entries = append(entries, ProjectOptions{Manifest: o.Manifest})
	}
	for _, ref := range o.Projects {
		entries = append(entries, ProjectOptions{Ref: ref})
	}
	if len(entries) == 0 || o.MaxAttempts < 0 || o.MaxAttempts > 3 {
		return nil, configError("invalid_request", "projects required and max attempts must be 1–3")
	}
	var out []declaration
	seen := map[string]bool{}
	for _, e := range entries {
		d := declaration{ref: e.Ref, source: e.Source, mode: e.Registration}
		if e.HeartbeatProfile == "" {
			e.HeartbeatProfile = o.HeartbeatProfile
		}
		d.period = profile(e.HeartbeatProfile)
		if d.period == 0 {
			return nil, configError("invalid_request", "unknown heartbeat profile")
		}
		if d.mode == "" {
			d.mode = o.Registration
		}
		if d.mode == "" {
			d.mode = "auto"
		}
		if d.source == "" {
			d.source = o.Source
		}
		if d.mode != "auto" && d.mode != "verify-only" || explicit && d.mode == "verify-only" {
			return nil, configError("invalid_request", "invalid registration mode for operation")
		}
		if e.Manifest != nil {
			m, err := Validate(*e.Manifest)
			if err != nil {
				return nil, err
			}
			d.manifest = m
			if d.source == "" {
				d.source = "manifest"
			}
			switch v := m.wire["project"].(type) {
			case string:
				d.ref = v
			case crObject:
				d.ref = v["id"].(string)
				d.slug, _ = v["slug"].(string)
			}
			if e.Ref != "" && e.Ref != d.ref && e.Ref != d.slug {
				return nil, configError("invalid_request", "project and manifest disagree")
			}
		} else if d.source == "" {
			d.source = "discover"
		}
		if !validRef(d.ref) || seen[d.ref] {
			return nil, configError("invalid_request", "invalid or duplicate project reference")
		}
		seen[d.ref] = true
		body, err := d.handshakeBody(d.ref)
		if err != nil {
			return nil, err
		}
		d.body = body
		out = append(out, d)
	}
	return out, nil
}

func (d declaration) handshakeBody(ref string) ([]byte, error) {
	var project []byte
	if d.manifest.wire != nil {
		raw, err := d.manifest.HandshakeProject(d.source)
		if err != nil {
			return nil, err
		}
		project = raw
	} else {
		if d.source != "discover" {
			return nil, configError("invalid_request", "manifest required for source")
		}
		selector := crObject{"source": "discover", "manifestVersion": "1.0"}
		if d.external != "" {
			selector["subproject"] = crObject{"parent": d.parent, "externalProjectId": d.external}
		} else {
			selector["ref"] = ref
		}
		project, _ = json.Marshal(selector)
	}
	// Preserve the manifest encoder's exact UTF-8 and numeric representation.
	body := append([]byte(`{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],"optional":["incremental_sync"]},"projects":[`), project...)
	body = append(body, ']', '}')
	if len(body) > 4<<20 {
		return nil, tooLarge()
	}
	return body, nil
}

// Plan compares declarations without submitting them or starting workers.
func Plan(ctx context.Context, o Options) (PlanResult, error) { return control(ctx, o, false) }

// Register compares first, then submits the unchanged index with missing bodies.
func Register(ctx context.Context, o Options) (RegistrationResult, error) {
	r, err := control(ctx, o, true)
	return RegistrationResult{r}, err
}

func control(ctx context.Context, o Options, write bool) (PlanResult, error) {
	c, ds, err := prepare(ctx, o, write)
	if err != nil {
		return PlanResult{}, err
	}
	defer c.cancel()
	var out PlanResult
	var first error
	for i, d := range ds {
		h, err := c.compare(ctx, d, c.opts.MaxAttempts)
		if out.Workspace.ID == "" && h.Workspace.ID != "" {
			out.ProtocolVersion, out.Supported, out.Negotiated = h.ProtocolVersion, h.Supported, h.Negotiated
			out.Workspace, out.APIKey = h.Workspace, h.APIKey
		}
		if err == nil {
			p := h.Projects[0]
			p.Index = &i
			if write {
				err = c.submit(ctx, d, &p, true)
			}
			out.Projects = append(out.Projects, p)
		}
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			var problem *SDKError
			if !errors.As(err, &problem) {
				return out, err
			}
			problem.Index = &i
			out.Errors = append(out.Errors, *problem)
			if first == nil {
				first = err
			}
			if problem.Category == "AuthenticationError" {
				return PlanResult{}, err
			}
		}
	}
	return out, first
}

func (c *Connection) compare(ctx context.Context, d declaration, attempts int) (PlanResult, error) {
	var h PlanResult
	if err := c.post(ctx, "/v1/handshake", d.body, &h, "HandshakeError", attempts); err != nil {
		return PlanResult{}, err
	}
	if h.ProtocolVersion != "1.0" || !slices.Contains(h.Supported, "agent_bindings") ||
		!slices.Contains(h.Negotiated, "agent_bindings") || h.Workspace.ID == "" ||
		h.Workspace.Name == "" || h.APIKey.Name == "" || h.Errors == nil ||
		h.Projects == nil || len(h.Projects)+len(h.Errors) != 1 {
		return PlanResult{}, invalidHandshake()
	}
	if err := c.acceptIdentity(ctx, h); err != nil {
		return PlanResult{}, err
	}
	if len(h.Errors) == 1 {
		e := &h.Errors[0]
		if e.Index == nil || *e.Index != 0 || e.Code == "" {
			return PlanResult{}, invalidHandshake()
		}
		e.classify("HandshakeError")
		e.HTTPStatus = 200 // Per-project denial in a successful handshake envelope.
		return h, e
	}
	p := &h.Projects[0]
	if p.Name == "" || p.Index == nil || *p.Index != 0 ||
		!strings.HasPrefix(p.ID, "prj_") || !validRef(p.ID) || !clientIDPattern.MatchString(p.AccessClient) ||
		p.Revision < 1 || p.Agents == nil || p.Missing == nil || !p.Permissions.Access ||
		p.Permissions.Actions == nil || p.Permissions.CreateSubproject && !slices.Contains(p.Permissions.Actions, "discover") {
		return PlanResult{}, invalidHandshake()
	}
	slug := ""
	if p.Slug != nil {
		slug = *p.Slug
		if !validRef(slug) || strings.HasPrefix(slug, "prj_") {
			return PlanResult{}, invalidHandshake()
		}
	}
	if parent := p.ParentProjectID; parent != nil {
		if !isProjectID(*parent) || *parent == p.ID || p.Slug != nil || p.Permissions.CreateSubproject ||
			d.source != "discover" || len(p.Missing) != 0 ||
			d.external == "" && d.ref != p.ID || isProjectID(d.parent) && d.parent != *parent {
			return PlanResult{}, invalidHandshake()
		}
	} else if d.external != "" || d.ref != p.ID && d.ref != slug || d.slug != "" && d.slug != slug {
		return PlanResult{}, invalidHandshake()
	}
	if id, ok := d.manifest.wire["accessClient"]; ok && id != p.AccessClient {
		return PlanResult{}, denied("access_client_mismatch")
	}
	actions := p.Permissions.Actions
	if !slices.Contains(actions, "discover") && (d.source != "manifest" ||
		!slices.Contains(actions, "invoke") && !slices.Contains(actions, "requestAgent") &&
			!slices.Contains(actions, "registerSkill") && !slices.Contains(actions, "registerHarness")) {
		return PlanResult{}, denied("permission_denied")
	}
	if len(p.Missing) > 0 {
		if _, err := d.manifest.Registration(p.Missing); err != nil {
			return PlanResult{}, err
		}
	}
	if err := d.normalize(p); err != nil {
		return PlanResult{}, err
	}
	return h, nil
}

var agentName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var clientIDPattern = regexp.MustCompile(`^ac_[a-zA-Z0-9_-]{1,125}$`)

func (c *Connection) acceptIdentity(ctx context.Context, h PlanResult) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.workspace != "" && (c.workspace != h.Workspace.ID || c.keyName != h.APIKey.Name) {
		return invalidHandshake()
	}
	c.workspace = h.Workspace.ID
	c.keyName = h.APIKey.Name
	if exp := h.APIKey.ExpiresAt; exp != nil && (c.expires.IsZero() || h.timing.deadline(*exp).Before(c.expires)) {
		c.expires = h.timing.deadline(*exp)
	}
	c.expireKey()
	if c.invalid {
		return &SDKError{Category: "AuthenticationError", Code: "key_expired", Message: "credential expired"}
	}
	return nil
}

func invalidHandshake() error {
	return &SDKError{Category: "HandshakeError", Code: "invalid_response", Message: "invalid handshake response"}
}
func denied(code string) error {
	return &SDKError{Category: "AuthorizationError", Code: code, Message: "operation not authorized", ActionRequired: "admin"}
}

// Keep the local order and retain declarations even if they are not stored.
func (d declaration) normalize(p *ProjectResult) error {
	for i := range p.Errors {
		p.Errors[i].classify("HandshakeError")
	}
	byName := make(map[string]AgentStatus)
	for _, a := range p.Agents {
		if !agentName.MatchString(a.Name) || a.BindingID != "" && (!bindingIDPattern.MatchString(a.BindingID) || a.BindingRevision < 1 || a.BindingRevision > 9007199254740991) ||
			a.BindingID == "" && (a.BindingRevision != 0 || a.Enabled) || a.Available && !a.Enabled {
			return invalidHandshake()
		}
		if a.Error != nil {
			a.Error.classify("HandshakeError")
			a.Error.ExternalProjectID, a.Error.AgentName = d.external, a.Name
			if a.Reason == "" {
				a.Reason = a.Error.Code
			}
		}
		if previous, ok := byName[a.Name]; ok {
			if d.source == "hybrid" {
				if previous.BindingID != a.BindingID || previous.BindingRevision != a.BindingRevision {
					return versionConflict()
				}
				if previous.Enabled == a.Enabled && previous.Available == a.Available && previous.Registration == a.Registration {
					continue
				}
			}
			return invalidHandshake()
		}
		byName[a.Name] = a
	}
	ordered := make([]AgentStatus, 0, len(p.Agents))
	for _, raw := range array(d.manifest.wire, "agents") {
		demand := raw.(crObject)
		name := demand["name"].(string)
		a, ok := byName[name]
		if !ok {
			a = AgentStatus{Name: name, Online: "unknown", Reason: "unassigned"}
		}
		if id, ok := demand["bindingId"]; ok && a.BindingID != "" && (a.BindingID != id || demand["bindingRevision"] != json.Number(strconv.FormatInt(a.BindingRevision, 10))) {
			return versionConflict()
		}
		ordered = append(ordered, a)
		delete(byName, name)
	}
	if d.source == "manifest" && len(byName) > 0 {
		return invalidHandshake()
	}
	for _, a := range p.Agents {
		if _, ok := byName[a.Name]; ok {
			ordered = append(ordered, a)
			delete(byName, a.Name)
		}
	}
	p.Agents = ordered
	return nil
}

func versionConflict() error {
	return &SDKError{Category: "VersionConflictError", Code: "version_conflict", Message: "conflicting bindings", ActionRequired: "consumer"}
}

func (r ResourceIndex) action() string {
	if r.Kind == "harness" {
		return "registerHarness"
	}
	return "registerSkill"
}

func (c *Connection) submit(ctx context.Context, d declaration, p *ProjectResult, explicit bool) error {
	if d.mode == "verify-only" || d.source == "discover" {
		return nil
	}
	actions := p.Permissions.Actions
	needed := false
	for _, r := range p.Missing {
		if !slices.Contains(actions, r.action()) {
			return denied("permission_denied")
		}
		needed = true
	}
	for _, a := range p.Agents[:len(d.manifest.Agents)] {
		if a.Reason == "unassigned" && (a.Error == nil || a.Error.Code == "unassigned") &&
			a.Registration == "" && a.BindingID == "" && slices.Contains(actions, "requestAgent") {
			needed = true
		}
	}
	if !needed {
		if !explicit {
			return nil
		}
		permitted := len(d.manifest.Agents) > 0 && slices.Contains(actions, "requestAgent")
		for _, r := range d.manifest.Resources {
			permitted = permitted || slices.Contains(actions, r.action())
		}
		if !permitted {
			return denied("permission_denied")
		}
	}
	body, err := d.manifest.Registration(p.Missing)
	if err != nil {
		return err
	}
	var reg Registration
	if err = c.post(ctx, "/v1/projects/"+p.ID+"/registrations", body, &reg, "RegistrationError", c.opts.MaxAttempts); err != nil {
		return err
	}
	if !strings.HasPrefix(reg.RegistrationID, "reg_") || len(reg.Items) == 0 {
		return &SDKError{Category: "RegistrationError", Code: "invalid_response", Message: "invalid registration response"}
	}
	for i := range reg.Errors {
		reg.Errors[i].classify("RegistrationError")
	}
	for _, item := range reg.Items {
		if item.Error != nil {
			item.Error.classify("RegistrationError")
		}
		if item.Kind != "agent" {
			continue
		}
		for i := range p.Agents {
			a := &p.Agents[i]
			if a.Name != item.Name {
				continue
			}
			a.Registration = item.Status
			if item.Error != nil {
				a.Error = item.Error
				a.Reason = item.Error.Code
			} else if a.Reason == "unassigned" && item.Status != "enabled" {
				a.Reason = item.Status
				a.Error = nil
			}
		}
	}
	p.Registration = &reg
	return nil
}

func (e *SDKError) clone() *SDKError {
	if e == nil {
		return nil
	}
	v := *e
	v.Reasons = slices.Clone(e.Reasons)
	if e.Index != nil {
		i := *e.Index
		v.Index = &i
	}
	return &v
}

// Result returns a detached copy of the comparison and any submission.
// The live execution gate is AgentClient.Status, never the raw handshake.
func (p *Project) Result() (ProjectResult, error) {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	var result ProjectResult
	if p.result != nil {
		data, _ := json.Marshal(p.result)
		_ = json.Unmarshal(data, &result)
		if p.result.Registration != nil {
			data, _ = json.Marshal(p.result.Registration)
			_ = json.Unmarshal(data, &result.Registration)
		}
	}
	if p.problem != nil {
		return result, p.problem.clone()
	}
	if p.result == nil {
		return result, &ProjectUnavailableError{Status: p.state}
	}
	return result, nil
}

func (c *Connection) Agent(name string) *AgentClient {
	if p := c.Project(""); p != nil {
		return p.Agent(name)
	}
	return nil
}
