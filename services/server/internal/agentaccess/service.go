package agentaccess

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

type Service struct{ db *sql.DB }

var (
	_ Router            = (*Service)(nil)
	_ Admin             = (*Service)(nil)
	_ WorkspaceDefaults = (*Service)(nil)
)

func NewService(db *sql.DB) *Service { return &Service{db: db} }

func (s *Service) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func audit(ctx context.Context, tx *sql.Tx, actor Actor, workspaceID *string, action, targetType, targetID string, detail any) error {
	raw, _ := json.Marshal(detail)
	if detail == nil {
		raw = []byte("{}")
	}
	id := actor.ID
	kind := "user"
	if id == "" {
		kind, id = "system", "server"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_audit(actor_kind,actor_id,workspace_id,action,target_type,target_id,detail) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		kind, id, workspaceID, action, targetType, targetID, string(raw))
	return err
}

func roleStrings(rs []Role) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = string(r)
	}
	return out
}

func parseRoles(in []string) []Role {
	out := make([]Role, len(in))
	for i, r := range in {
		out[i] = Role(r)
	}
	return out
}

func validRoles(rs []Role) ([]Role, error) {
	seen := map[Role]bool{}
	var out []Role
	for _, r := range rs {
		if !r.Valid() {
			return nil, errInvalid("unknown role %q", r)
		}
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// lockWorkspace takes the workspace row lock used to serialise assignment,
// grant and route changes. Archiving or archived workspaces are refused.
func lockWorkspace(ctx context.Context, tx *sql.Tx, id string, exclusive bool) (revision int64, err error) {
	if !core.ValidID(id) {
		return 0, errNotFound("workspace")
	}
	mode := "FOR SHARE"
	if exclusive {
		mode = "FOR UPDATE"
	}
	var archive string
	err = tx.QueryRowContext(ctx, `SELECT agent_assignment_revision, archive_status FROM workspaces WHERE id=$1 `+mode, id).Scan(&revision, &archive)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errNotFound("workspace")
	}
	if err != nil {
		return 0, err
	}
	if archive != "active" {
		return 0, errInstance("workspace_unavailable", "workspace is %s", archive)
	}
	return revision, nil
}

// ---- sources ----

func validateConfig(ctx context.Context, q core.QueryDB, kind Kind, workspace bool, c SourceConfig) error {
	switch kind {
	case KindDirect:
		if c.Endpoint == "" || c.Model == "" {
			return errInvalid("direct source needs endpoint and model")
		}
		if c.Protocol != "responses" && c.Protocol != "chat_completions" {
			return newErr("unsupported_protocol", 422, core.ErrInvalid, "protocol must be responses or chat_completions")
		}
		u, err := url.Parse(c.Endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return errInvalid("endpoint must be an absolute http(s) URL without credentials")
		}
		if workspace {
			var origins []string
			if err := q.QueryRowContext(ctx, `SELECT allowed_origins FROM agent_policy`).Scan(pq.Array(&origins)); err != nil {
				return err
			}
			origin := strings.ToLower(u.Scheme + "://" + u.Host)
			ok := false
			for _, o := range origins {
				if strings.EqualFold(strings.TrimRight(o, "/"), origin) {
					ok = true
				}
			}
			if !ok {
				return errForbidden("endpoint origin is not approved by the site")
			}
		}
	case KindExternal:
		if c.Endpoint != "" || c.Model != "" || c.CredentialRef != "" {
			return errInvalid("%s source takes no model endpoint settings", kind)
		}
	case KindCorgi:
		// Endpoint is the Corgi Gateway URL and CredentialRef the sealed
		// Workspace API Key; the parent project goes in Extra.
		if c.Model != "" || c.Protocol != "" || c.Engine != "" {
			return errInvalid("corgi source takes no model settings")
		}
		if c.Endpoint != "" {
			u, err := url.Parse(c.Endpoint)
			loopback := u != nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
			if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && loopback)) {
				return errInvalid("corgi gateway URL must be https without credentials")
			}
		}
	default:
		return errInvalid("unknown source kind %q", kind)
	}
	if c.CredentialRef != "" && !core.ValidID(c.CredentialRef) {
		return errInvalid("credentialRef must be a server-side reference")
	}
	return nil
}

func nullUUID(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Service) CreateSource(ctx context.Context, actor Actor, in CreateSourceInput) (Source, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 120 {
		return Source{}, errInvalid("name required (<=120)")
	}
	roles, err := validRoles(in.Roles)
	if err != nil {
		return Source{}, err
	}
	var out Source
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		scope, owner := ScopeSite, ""
		if in.WorkspaceID == nil {
			if !actor.superadmin() {
				return errForbidden("site sources require Superadmin")
			}
		} else {
			scope, owner = ScopeWorkspace, *in.WorkspaceID
			if !actor.WorkspaceAdmin && !actor.siteAdmin() {
				return errForbidden("workspace source requires workspace management")
			}
			if in.Kind == KindCorgi {
				return errForbidden("Corgi connections are site-only")
			}
			if _, err := lockWorkspace(ctx, tx, owner, false); err != nil {
				return err
			}
			var pol Policy
			if err := tx.QueryRowContext(ctx, `SELECT allow_workspace_direct,allow_workspace_external FROM agent_policy`).Scan(&pol.AllowWorkspaceDirect, &pol.AllowWorkspaceExternal); err != nil {
				return err
			}
			if (in.Kind == KindDirect && !pol.AllowWorkspaceDirect) || (in.Kind == KindExternal && !pol.AllowWorkspaceExternal) {
				return errForbidden("workspace-created %s sources are disabled", in.Kind)
			}
		}
		if err := validateConfig(ctx, tx, in.Kind, scope == ScopeWorkspace, in.Config); err != nil {
			return err
		}
		id := core.NewID()
		var ws *string
		if owner != "" {
			ws = &owner
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_sources(id,scope,owner_workspace_id,kind,name,enabled,roles,created_by,updated_by)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8)`, id, scope, ws, in.Kind, name, in.Enabled, pq.Array(roleStrings(roles)), nullStr(actor.ID)); err != nil {
			return mapInsertErr(err)
		}
		if err := insertVersion(ctx, tx, id, 1, in.Config, actor.ID); err != nil {
			return err
		}
		if err := audit(ctx, tx, actor, ws, "agent_source.create", "agent_source", id, map[string]any{"kind": in.Kind, "scope": scope}); err != nil {
			return err
		}
		out, err = readSource(ctx, tx, id, false)
		return err
	})
	return out, err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func mapInsertErr(err error) error {
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "23505" {
		return errRevision("a source with this name or kind already exists")
	}
	return err
}

func insertVersion(ctx context.Context, tx *sql.Tx, id string, version int, c SourceConfig, actor string) error {
	policy, extra := string(c.Policy), string(c.Extra)
	if policy == "" {
		policy = "{}"
	}
	if extra == "" {
		extra = "{}"
	}
	if !json.Valid([]byte(policy)) || !json.Valid([]byte(extra)) {
		return errInvalid("policy/config must be JSON")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_source_versions(source_id,version,endpoint,protocol,model,engine,credential_ref,policy,config,created_by)
VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),NULLIF($6,''),$7,$8,$9,$10)`,
		id, version, c.Endpoint, c.Protocol, c.Model, c.Engine, nullUUID(c.CredentialRef), policy, extra, nullStr(actor))
	return err
}

func readSource(ctx context.Context, q core.QueryDB, id string, lock bool) (Source, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE OF s"
	}
	var src Source
	var owner, createdBy, updatedBy, endpoint, protocol, model, engine, cred sql.NullString
	var roles []string
	var policy, extra []byte
	err := q.QueryRowContext(ctx, `SELECT s.id,s.scope,s.owner_workspace_id,s.kind,s.name,s.enabled,s.roles,s.revision,s.current_version,s.created_by,s.updated_by,s.updated_at,
 v.endpoint,v.protocol,v.model,v.engine,v.credential_ref,v.policy,v.config
FROM agent_sources s JOIN agent_source_versions v ON v.source_id=s.id AND v.version=s.current_version WHERE s.id=$1`+suffix, id).
		Scan(&src.ID, &src.Scope, &owner, &src.Kind, &src.Name, &src.Enabled, pq.Array(&roles), &src.Revision, &src.Version, &createdBy, &updatedBy, &src.UpdatedAt,
			&endpoint, &protocol, &model, &engine, &cred, &policy, &extra)
	if errors.Is(err, sql.ErrNoRows) || (err != nil && !core.ValidID(id)) {
		return Source{}, errNotFound("source")
	}
	if err != nil {
		return Source{}, err
	}
	src.OwnerWorkspaceID, src.CreatedBy, src.UpdatedBy = owner.String, createdBy.String, updatedBy.String
	src.Roles = parseRoles(roles)
	src.Config = SourceConfig{Endpoint: endpoint.String, Protocol: protocol.String, Model: model.String, Engine: engine.String, CredentialRef: cred.String,
		Policy: json.RawMessage(policy), Extra: json.RawMessage(extra)}
	return src, nil
}

func (s *Service) GetSource(ctx context.Context, id string) (Source, error) {
	return readSource(ctx, s.db, id, false)
}

func (s *Service) UpdateSource(ctx context.Context, actor Actor, id string, in UpdateSourceInput) (Source, error) {
	var out Source
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		cur, err := readSource(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if cur.Scope == ScopeSite && !actor.superadmin() {
			return errForbidden("site sources require Superadmin")
		}
		if cur.Scope == ScopeWorkspace && !actor.WorkspaceAdmin && !actor.siteAdmin() {
			return errForbidden("workspace source requires workspace management")
		}
		if cur.Revision != in.ExpectedRevision {
			return errRevision("source revision is %d", cur.Revision)
		}
		if in.Name != nil {
			cur.Name = strings.TrimSpace(*in.Name)
			if cur.Name == "" {
				return errInvalid("name required")
			}
		}
		if in.Enabled != nil {
			cur.Enabled = *in.Enabled
		}
		if in.Roles != nil {
			if cur.Roles, err = validRoles(in.Roles); err != nil {
				return err
			}
		}
		version := cur.Version
		if in.Config != nil {
			if err := validateConfig(ctx, tx, cur.Kind, cur.Scope == ScopeWorkspace, *in.Config); err != nil {
				return err
			}
			version++
			if err := insertVersion(ctx, tx, id, version, *in.Config, actor.ID); err != nil {
				return err
			}
		}
		// current_version only moves after the version row exists (FK-free but ordered).
		if _, err := tx.ExecContext(ctx, `UPDATE agent_sources SET name=$2,enabled=$3,roles=$4,current_version=$5,revision=revision+1,updated_by=$6,updated_at=now() WHERE id=$1`,
			id, cur.Name, cur.Enabled, pq.Array(roleStrings(cur.Roles)), version, nullStr(actor.ID)); err != nil {
			return mapInsertErr(err)
		}
		var ws *string
		if cur.OwnerWorkspaceID != "" {
			ws = &cur.OwnerWorkspaceID
		}
		if err := audit(ctx, tx, actor, ws, "agent_source.update", "agent_source", id, map[string]any{"version": version, "enabled": cur.Enabled}); err != nil {
			return err
		}
		out, err = readSource(ctx, tx, id, false)
		return err
	})
	return out, err
}

func (s *Service) ListSources(ctx context.Context, workspaceID *string) ([]Source, error) {
	var rows *sql.Rows
	var err error
	if workspaceID == nil {
		rows, err = s.db.QueryContext(ctx, `SELECT id FROM agent_sources WHERE scope='site' ORDER BY created_at,id`)
	} else {
		if !core.ValidID(*workspaceID) {
			return nil, errNotFound("workspace")
		}
		rows, err = s.db.QueryContext(ctx, `SELECT id FROM agent_sources s WHERE owner_workspace_id=$1
 OR (scope='site' AND EXISTS (SELECT 1 FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=$1)) ORDER BY created_at,id`, *workspaceID)
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Source{}
	for _, id := range ids {
		src, err := readSource(ctx, s.db, id, false)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, nil
}

// ---- policy ----

func readPolicy(ctx context.Context, q core.QueryDB) (Policy, error) {
	var p Policy
	var origins []string
	err := q.QueryRowContext(ctx, `SELECT allowed_origins,allow_workspace_direct,allow_workspace_external,revision FROM agent_policy`).
		Scan(pq.Array(&origins), &p.AllowWorkspaceDirect, &p.AllowWorkspaceExternal, &p.Revision)
	p.AllowedOrigins = append([]string{}, origins...)
	return p, err
}

func (s *Service) GetPolicy(ctx context.Context) (Policy, error) { return readPolicy(ctx, s.db) }

func (s *Service) UpdatePolicy(ctx context.Context, actor Actor, expected int64, in Policy) (Policy, error) {
	if !actor.superadmin() {
		return Policy{}, errForbidden("site policy requires Superadmin")
	}
	for _, o := range in.AllowedOrigins {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || (u.Path != "" && u.Path != "/") {
			return Policy{}, errInvalid("allowed origin %q must be scheme://host[:port]", o)
		}
	}
	var out Policy
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.updatePolicyTx(ctx, tx, actor, expected, in); err != nil {
			return err
		}
		var err error
		out, err = readPolicy(ctx, tx)
		return err
	})
	return out, err
}

func (s *Service) updatePolicyTx(ctx context.Context, tx *sql.Tx, actor Actor, expected int64, in Policy) error {
	for _, o := range in.AllowedOrigins {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || (u.Path != "" && u.Path != "/") {
			return errInvalid("allowed origin %q must be scheme://host[:port]", o)
		}
	}
	if in.AllowedOrigins == nil {
		in.AllowedOrigins = []string{}
	}
	res, err := tx.ExecContext(ctx, `UPDATE agent_policy SET allowed_origins=$2,allow_workspace_direct=$3,allow_workspace_external=$4,revision=revision+1,updated_by=$5,updated_at=now() WHERE revision=$1`,
		expected, pq.Array(in.AllowedOrigins), in.AllowWorkspaceDirect, in.AllowWorkspaceExternal, nullStr(actor.ID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errRevision("policy revision changed")
	}
	return audit(ctx, tx, actor, nil, "agent_policy.update", "agent_policy", "site", nil)
}

// ---- grants, defaults ----

func (s *Service) SetGrants(ctx context.Context, actor Actor, sourceID, workspaceID string, roles []Role) error {
	if !actor.superadmin() {
		return errForbidden("grants require Superadmin")
	}
	return s.inTx(ctx, func(tx *sql.Tx) error { return s.setGrantsTx(ctx, tx, actor, sourceID, workspaceID, roles) })
}

func (s *Service) setGrantsTx(ctx context.Context, tx *sql.Tx, actor Actor, sourceID, workspaceID string, roles []Role) error {
	roles, err := validRoles(roles)
	if err != nil {
		return err
	}
	src, err := readSource(ctx, tx, sourceID, false)
	if err != nil {
		return err
	}
	if src.Scope != ScopeSite {
		return errInvalid("only site sources are granted")
	}
	// Exclusive workspace lock: in-flight route resolutions finish first.
	if _, err := lockWorkspace(ctx, tx, workspaceID, true); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM source_grants WHERE source_id=$1 AND workspace_id=$2`, sourceID, workspaceID); err != nil {
		return err
	}
	for _, r := range roles {
		if _, err := tx.ExecContext(ctx, `INSERT INTO source_grants(source_id,workspace_id,role,granted_by) VALUES($1,$2,$3,$4)`, sourceID, workspaceID, r, nullStr(actor.ID)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE workspaces SET agent_assignment_revision=agent_assignment_revision+1 WHERE id=$1`, workspaceID); err != nil {
		return err
	}
	return audit(ctx, tx, actor, &workspaceID, "source_grant.set", "agent_source", sourceID, map[string]any{"roles": roles})
}

func (s *Service) ListGrants(ctx context.Context, sourceID string) ([]Grant, error) {
	if !core.ValidID(sourceID) {
		return nil, errNotFound("source")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT source_id,workspace_id,role FROM source_grants WHERE source_id=$1 ORDER BY workspace_id,role`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.SourceID, &g.WorkspaceID, &g.Role); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Service) ListRoleDefaults(ctx context.Context) ([]RoleDefault, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT role,source_id,revision FROM role_defaults ORDER BY role`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleDefault{}
	for rows.Next() {
		var d RoleDefault
		if err := rows.Scan(&d.Role, &d.SourceID, &d.Revision); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Service) SetRoleDefault(ctx context.Context, actor Actor, role Role, sourceID *string) error {
	if !actor.superadmin() {
		return errForbidden("defaults require Superadmin")
	}
	return s.inTx(ctx, func(tx *sql.Tx) error { return s.setDefaultTx(ctx, tx, actor, role, sourceID) })
}

func (s *Service) setDefaultTx(ctx context.Context, tx *sql.Tx, actor Actor, role Role, sourceID *string) error {
	if !role.Valid() {
		return errInvalid("unknown role %q", role)
	}
	if sourceID == nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM role_defaults WHERE role=$1`, role); err != nil {
			return err
		}
		return audit(ctx, tx, actor, nil, "role_default.clear", "role", string(role), nil)
	}
	src, err := readSource(ctx, tx, *sourceID, false)
	if err != nil {
		return err
	}
	if src.Scope != ScopeSite || !contains(src.Roles, role) {
		return errInvalid("default must be a site source allowed for %s", role)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO role_defaults(role,source_id,updated_by) VALUES($1,$2,$3)
ON CONFLICT(role) DO UPDATE SET source_id=EXCLUDED.source_id,revision=role_defaults.revision+1,updated_by=EXCLUDED.updated_by,updated_at=now()`, role, *sourceID, nullStr(actor.ID)); err != nil {
		return err
	}
	return audit(ctx, tx, actor, nil, "role_default.set", "role", string(role), map[string]any{"sourceId": *sourceID})
}

func contains(rs []Role, r Role) bool {
	for _, v := range rs {
		if v == r {
			return true
		}
	}
	return false
}

// ---- eligibility ----

// eligible is the two-level authorisation: the source's site cap (enabled and
// role list) intersected with the workspace grant (or ownership) for the role.
// It returns a nil error when routing is allowed.
func eligible(ctx context.Context, q core.QueryDB, sourceID, workspaceID string, role Role, lock bool) (kind Kind, err error) {
	suffix := ""
	if lock {
		suffix = " FOR SHARE OF s"
	}
	var scope Scope
	var owner sql.NullString
	var enabled bool
	var roles []string
	err = q.QueryRowContext(ctx, `SELECT s.scope,s.owner_workspace_id,s.kind,s.enabled,s.roles FROM agent_sources s WHERE s.id=$1`+suffix, sourceID).
		Scan(&scope, &owner, &kind, &enabled, pq.Array(&roles))
	if errors.Is(err, sql.ErrNoRows) {
		return "", errGrantRevoked("source no longer exists")
	}
	if err != nil {
		return "", err
	}
	if !enabled {
		return "", errGrantRevoked("source is disabled")
	}
	if !contains(parseRoles(roles), role) {
		return "", errGrantRevoked("source is not allowed for role %s", role)
	}
	if scope == ScopeWorkspace {
		if owner.String != workspaceID {
			return "", errGrantRevoked("source belongs to another workspace")
		}
		var allowed bool
		if err := q.QueryRowContext(ctx, `SELECT CASE $1 WHEN 'direct' THEN allow_workspace_direct WHEN 'external' THEN allow_workspace_external ELSE false END FROM agent_policy`, kind).Scan(&allowed); err != nil {
			return "", err
		}
		if !allowed {
			return "", errGrantRevoked("workspace sources of this kind are disabled")
		}
		return kind, nil
	}
	var granted bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM source_grants WHERE source_id=$1 AND workspace_id=$2 AND role=$3)`, sourceID, workspaceID, role).Scan(&granted); err != nil {
		return "", err
	}
	if !granted {
		return "", errGrantRevoked("workspace is not granted this source for %s", role)
	}
	return kind, nil
}

// CopyDefaults runs in workspace creation. It copies every default the new
// workspace is granted and marks the rest pending_setup. Account grants and
// execution policies are never copied.
func (s *Service) CopyDefaults(ctx context.Context, tx *sql.Tx, workspaceID, actorID string) error {
	for _, role := range Roles {
		var sourceID string
		err := tx.QueryRowContext(ctx, `SELECT source_id FROM role_defaults WHERE role=$1`, role).Scan(&sourceID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		state, src := StateAssigned, any(sourceID)
		// A new workspace has no grants, so only a workspace-agnostic check
		// (enabled, role cap) is possible; grants decide usability.
		if _, err := eligible(ctx, tx, sourceID, workspaceID, role, true); err != nil {
			if CodeOf(err) != "grant_revoked" {
				return err
			}
			state, src = StatePendingSetup, nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO role_assignments(workspace_id,role,source_id,state,updated_by) VALUES($1,$2,$3,$4,$5)`,
			workspaceID, role, src, state, nullStr(actorID)); err != nil {
			return err
		}
	}
	return nil
}

// ---- assignments ----

func (s *Service) GetAssignments(ctx context.Context, workspaceID string) (Assignments, error) {
	if !core.ValidID(workspaceID) {
		return Assignments{}, errNotFound("workspace")
	}
	var out Assignments
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT agent_assignment_revision FROM workspaces WHERE id=$1`, workspaceID).Scan(&out.Revision); err != nil {
			return core.DBError(err)
		}
		return s.fillAssignments(ctx, tx, workspaceID, &out)
	})
	return out, err
}

func (s *Service) fillAssignments(ctx context.Context, q core.QueryDB, workspaceID string, out *Assignments) error {
	rows, err := q.QueryContext(ctx, `SELECT role,state,source_id FROM role_assignments WHERE workspace_id=$1`, workspaceID)
	if err != nil {
		return err
	}
	type row struct {
		state  AssignmentState
		source sql.NullString
	}
	have := map[Role]row{}
	for rows.Next() {
		var r Role
		var x row
		if err := rows.Scan(&r, &x.state, &x.source); err != nil {
			rows.Close()
			return err
		}
		have[r] = x
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	out.Assignments = nil
	for _, role := range Roles {
		v := AssignmentView{Role: role, State: StateUnassigned}
		if x, ok := have[role]; ok {
			v.State = x.state
			if x.source.Valid {
				src, err := readSource(ctx, q, x.source.String, false)
				if err != nil {
					return err
				}
				v.SourceID, v.SourceVersion, v.SourceKind, v.SourceName = src.ID, src.Version, src.Kind, src.Name
				if _, err := eligible(ctx, q, src.ID, workspaceID, role, false); err != nil {
					v.Reason = CodeOf(err)
				} else {
					v.Usable = true
				}
			}
		}
		out.Assignments = append(out.Assignments, v)
	}
	return nil
}

func (s *Service) SetAssignments(ctx context.Context, actor Actor, workspaceID string, expected int64, in []AssignmentInput) (Assignments, error) {
	if !actor.WorkspaceAdmin && !actor.siteAdmin() {
		return Assignments{}, errForbidden("assignments require workspace management")
	}
	seen := map[Role]bool{}
	for _, a := range in {
		if !a.Role.Valid() || seen[a.Role] {
			return Assignments{}, errInvalid("invalid or repeated role %q", a.Role)
		}
		seen[a.Role] = true
	}
	var out Assignments
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		cur, err := lockWorkspace(ctx, tx, workspaceID, true)
		if err != nil {
			return err
		}
		if cur != expected {
			return errRevision("assignment revision is %d", cur)
		}
		for _, a := range in {
			if a.SourceID == nil {
				if _, err := tx.ExecContext(ctx, `INSERT INTO role_assignments(workspace_id,role,source_id,state,updated_by) VALUES($1,$2,NULL,'unassigned',$3)
ON CONFLICT(workspace_id,role) DO UPDATE SET source_id=NULL,state='unassigned',updated_by=EXCLUDED.updated_by,updated_at=now()`, workspaceID, a.Role, nullStr(actor.ID)); err != nil {
					return err
				}
				continue
			}
			if !core.ValidID(*a.SourceID) {
				return errNotFound("source")
			}
			if err := checkCorgiHold(ctx, tx, workspaceID, a.Role, *a.SourceID); err != nil {
				return err
			}
			if _, err := eligible(ctx, tx, *a.SourceID, workspaceID, a.Role, true); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO role_assignments(workspace_id,role,source_id,state,updated_by) VALUES($1,$2,$3,'assigned',$4)
ON CONFLICT(workspace_id,role) DO UPDATE SET source_id=EXCLUDED.source_id,state='assigned',updated_by=EXCLUDED.updated_by,updated_at=now()`, workspaceID, a.Role, *a.SourceID, nullStr(actor.ID)); err != nil {
				return err
			}
		}
		if err := tx.QueryRowContext(ctx, `UPDATE workspaces SET agent_assignment_revision=agent_assignment_revision+1 WHERE id=$1 RETURNING agent_assignment_revision`, workspaceID).Scan(&out.Revision); err != nil {
			return err
		}
		if err := audit(ctx, tx, actor, &workspaceID, "role_assignment.set", "workspace", workspaceID, map[string]any{"revision": out.Revision}); err != nil {
			return err
		}
		return s.fillAssignments(ctx, tx, workspaceID, &out)
	})
	return out, err
}

// Never let a change of provider bypass the original project's capacity lock.
// Removing a grant or unassigning a role remains possible.
func checkCorgiHold(ctx context.Context, tx *sql.Tx, ws string, role Role, source string) error {
	var held bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM agent_dispatches d
 JOIN dispatch_attempts a ON a.run_id=d.run_id JOIN runs r ON r.id=d.run_id
 WHERE d.workspace_id=$1 AND d.role=$2 AND a.corgi_operation_key IS NOT NULL AND a.state<>'closed'
 AND (d.source_id<>$3 OR a.state IN ('cancelling','reconciling') OR r.cancel_requested OR r.status='cancelling'))`, ws, role, source).Scan(&held)
	if err != nil {
		return err
	}
	if held {
		return &Error{Code: "corgi_reconciliation_required", Status: http.StatusConflict, base: core.ErrConflict,
			Reason: notice.CorgiReconciliationRequired.Text().Message, Notice: notice.CorgiReconciliationRequired.Text()}
	}
	return nil
}

// ---- routing ----

func (s *Service) ResolveRoute(ctx context.Context, tx *sql.Tx, req RouteRequest) (RouteSnapshot, error) {
	if !req.Role.Valid() {
		return RouteSnapshot{}, errInvalid("unknown role %q", req.Role)
	}
	if req.Stage != "" && !req.Stage.Valid() {
		return RouteSnapshot{}, errInvalid("unknown stage %q", req.Stage)
	}
	revision, err := lockWorkspace(ctx, tx, req.WorkspaceID, false)
	if err != nil {
		return RouteSnapshot{}, err
	}
	var state AssignmentState
	var source sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT state,source_id FROM role_assignments WHERE workspace_id=$1 AND role=$2 FOR SHARE`, req.WorkspaceID, req.Role).Scan(&state, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return RouteSnapshot{}, errNotConfigured("role %s has no agent assigned", req.Role)
	}
	if err != nil {
		return RouteSnapshot{}, err
	}
	if state != StateAssigned || !source.Valid {
		return RouteSnapshot{}, errNotConfigured("role %s is %s", req.Role, state)
	}
	if err := checkCorgiHold(ctx, tx, req.WorkspaceID, req.Role, source.String); err != nil {
		return RouteSnapshot{}, err
	}
	kind, err := eligible(ctx, tx, source.String, req.WorkspaceID, req.Role, true)
	if err != nil {
		return RouteSnapshot{}, err
	}
	snap := RouteSnapshot{WorkspaceID: req.WorkspaceID, Role: req.Role, Stage: req.Stage, SourceID: source.String, SourceKind: kind,
		AssignmentRevision: revision, Execution: ExecutionManaged}
	if err := tx.QueryRowContext(ctx, `SELECT current_version FROM agent_sources WHERE id=$1`, source.String).Scan(&snap.SourceVersion); err != nil {
		return RouteSnapshot{}, err
	}
	if req.InstanceID == "" {
		return snap, nil
	}
	if req.Stage == "" {
		return RouteSnapshot{}, errInvalid("delegated execution needs a stage")
	}
	if !core.ValidID(req.InstanceID) {
		return RouteSnapshot{}, errNotFound("instance")
	}
	var instSource string
	var revoked sql.NullTime
	var workspaces []string
	var roles []string
	err = tx.QueryRowContext(ctx, `SELECT source_id,revoked_at,workspace_ids::text[],roles FROM agent_instances WHERE id=$1 FOR SHARE`, req.InstanceID).
		Scan(&instSource, &revoked, pq.Array(&workspaces), pq.Array(&roles))
	if errors.Is(err, sql.ErrNoRows) {
		return RouteSnapshot{}, errNotFound("instance")
	}
	if err != nil {
		return RouteSnapshot{}, err
	}
	if instSource != snap.SourceID || revoked.Valid || !containsStr(workspaces, req.WorkspaceID) || !contains(parseRoles(roles), req.Role) {
		return RouteSnapshot{}, errGrantRevoked("instance is not authorised for this workspace and role")
	}
	var pid string
	var prev int64
	var stages []string
	err = tx.QueryRowContext(ctx, `SELECT id,revision,stages FROM execution_policies WHERE workspace_id=$1 AND instance_id=$2 FOR SHARE`, req.WorkspaceID, req.InstanceID).
		Scan(&pid, &prev, pq.Array(&stages))
	if errors.Is(err, sql.ErrNoRows) {
		return RouteSnapshot{}, errNotConfigured("no execution policy for this instance")
	}
	if err != nil {
		return RouteSnapshot{}, err
	}
	if !containsStr(stages, string(req.Stage)) {
		return RouteSnapshot{}, errGrantRevoked("stage %s is not delegated to this instance", req.Stage)
	}
	// R5: delegation needs a still valid probe on top of assignment, stage and capability.
	if el, err := EligibilityFor(ctx, tx, req.WorkspaceID, req.InstanceID, req.Stage); err != nil {
		return RouteSnapshot{}, err
	} else if !el.Eligible {
		return RouteSnapshot{}, eligibilityError(el)
	}
	snap.Execution, snap.InstanceID, snap.PolicyID, snap.PolicyRevision = ExecutionDelegated, req.InstanceID, pid, prev
	return snap, nil
}

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Service) RecordDispatch(ctx context.Context, tx *sql.Tx, runID string, route RouteSnapshot, digest string) (Dispatch, error) {
	if !core.ValidID(runID) {
		return Dispatch{}, errNotFound("run")
	}
	var runWorkspace string
	if err := tx.QueryRowContext(ctx, `SELECT workspace_id FROM runs WHERE id=$1 FOR SHARE`, runID).Scan(&runWorkspace); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Dispatch{}, errNotFound("run")
		}
		return Dispatch{}, err
	}
	if runWorkspace != route.WorkspaceID {
		return Dispatch{}, errNotFound("run")
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO agent_dispatches(run_id,workspace_id,role,source_id,source_version,source_kind,assignment_revision,execution,stage,instance_id,policy_id,policy_revision,request_digest)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),$10,$11,$12,$13) ON CONFLICT(run_id) DO NOTHING`,
		runID, route.WorkspaceID, route.Role, route.SourceID, route.SourceVersion, route.SourceKind, route.AssignmentRevision, route.Execution, route.Stage,
		nullUUID(route.InstanceID), nullUUID(route.PolicyID), nullInt(route.PolicyRevision), digest)
	if err != nil {
		var pe *pq.Error
		if errors.As(err, &pe) && pe.Code == "23514" {
			return Dispatch{}, errInvalid("invalid request digest or route")
		}
		return Dispatch{}, err
	}
	d, err := s.ReadDispatch(ctx, tx, runID)
	if err != nil {
		return Dispatch{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 && d.RequestDigest != digest {
		return Dispatch{}, errIdempotency("run already has a different dispatch")
	}
	return d, nil
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func (s *Service) ReadDispatch(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, runID string) (Dispatch, error) {
	var d Dispatch
	var stage, inst, pol sql.NullString
	var prev sql.NullInt64
	var created time.Time
	err := q.QueryRowContext(ctx, `SELECT run_id,workspace_id,role,source_id,source_version,source_kind,assignment_revision,execution,stage,instance_id,policy_id,policy_revision,request_digest,transport_state,created_at
FROM agent_dispatches WHERE run_id=$1`, runID).Scan(&d.RunID, &d.Route.WorkspaceID, &d.Route.Role, &d.Route.SourceID, &d.Route.SourceVersion, &d.Route.SourceKind,
		&d.Route.AssignmentRevision, &d.Route.Execution, &stage, &inst, &pol, &prev, &d.RequestDigest, &d.TransportState, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Dispatch{}, errNotFound("dispatch")
	}
	if err != nil {
		return Dispatch{}, err
	}
	d.Route.Stage, d.Route.InstanceID, d.Route.PolicyID, d.Route.PolicyRevision = Stage(stage.String), inst.String, pol.String, prev.Int64
	d.CreatedAt = created
	return d, nil
}
