// Package interactive serves only explicitly registered delegated-user tools.
package interactive

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/identity"
)

type resource struct {
	DraftRevision int    `json:"draftRevision,omitempty"`
	PlanID        string `json:"planId,omitempty"`
	PlanRevision  int    `json:"planRevision,omitempty"`
	ObjectID      string `json:"resourceId,omitempty"`
	VersionID     string `json:"versionId,omitempty"`

	ID       string `json:"workspaceId"`
	Revision int64  `json:"revision"`
	Policy   int64  `json:"policyRevision"`
}
type workspace struct {
	resource
	Name          string
	tools, fields []string
}
type request struct {
	ctx                     context.Context
	tx                      *sql.Tx
	subject, issuer, tenant string
	propose, execute        bool
	profileTools            []string
	id, user, profile, tool string
	started                 time.Time
	identityRevision        int64
	visible                 []workspace
}

// Reads share one snapshot. Writes lock and recheck grants before reserving a receipt.
// Site-wide administrative rights never replace membership on this endpoint.
func (s *service) authorize(ctx context.Context, p identity.Principal, r *request) int {
	if s.db == nil {
		return 503
	}
	r.issuer, r.tenant, r.propose = p.Profile.Issuer, p.Profile.Tenant, p.Propose
	r.execute = p.Execute
	r.subject, r.profileTools = p.Subject, p.Profile.Tools
	var err error
	opts := &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	if slices.Contains(identity.WriteTools, r.tool) {
		opts = nil
	}
	r.tx, err = s.db.BeginTx(ctx, opts)
	if err != nil {
		return 503
	}
	rows, err := r.tx.QueryContext(ctx, `SELECT i.user_id,i.revision,i.enabled,
 COALESCE(m.role,''),COALESCE(w.id::text,''),COALESCE(w.management_name,w.name,''),
 COALESCE(w.management_revision,0),COALESCE(pol.revision,0),pol.tools,pol.allowed_fields
 FROM external_identity i
 LEFT JOIN workspace_memberships m ON m.user_id=i.user_id AND i.enabled
 LEFT JOIN interactive_policy pol ON pol.workspace_id=m.workspace_id AND pol.profile_id=$4
 AND pol.enabled AND 'workspace_list'=ANY(pol.tools)
 AND pol.allowed_fields @> ARRAY['workspaceId','name']
 LEFT JOIN workspaces w ON w.id=pol.workspace_id AND w.archive_status='active'
 WHERE i.issuer=$1 AND i.tenant=$2 AND i.subject=$3 ORDER BY w.id`, p.Profile.Issuer, p.Profile.Tenant, p.Subject, p.Profile.ID)
	if err != nil {
		return 503
	}
	defer rows.Close()
	for rows.Next() {
		var role access.MemberRole
		var item workspace
		var enabled bool
		if rows.Scan(&r.user, &r.identityRevision, &enabled, &role, &item.ID, &item.Name, &item.Revision, &item.Policy, pq.Array(&item.tools), pq.Array(&item.fields)) != nil {
			return 503
		}
		if enabled && item.ID != "" && access.AllowsWorkspace(access.PermissionsForWorkspace(core.NoSiteRole, role), core.UseTests) {
			r.visible = append(r.visible, item)
		}
	}
	if rows.Err() != nil {
		return 503
	}
	if len(r.visible) == 0 {
		return 403
	}
	return 200
}

func (s *service) event(ctx context.Context, q core.Execer, r *request, code string, resources []resource) error {
	if s.db == nil {
		return core.ErrInvalid
	}
	outcome := "allowed"
	if code != "" {
		outcome = "denied"
	}
	if code == "temporarily_unavailable" {
		outcome = "failed"
	}
	if resources == nil {
		resources = []resource{}
	}
	_, err := q.ExecContext(ctx, `INSERT INTO interactive_event
 (correlation_id,user_id,profile_id,tool,tool_version,resources,elapsed_ms,outcome,denial_code)
 VALUES ($1,NULLIF($2,''),NULLIF($3,''),$4,$5,$6,$7,$8,NULLIF($9,''))`,
		r.id, r.user, r.profile, r.tool, s.version, core.JSONText(resources), time.Since(r.started).Milliseconds(), outcome, code)
	return err
}

func (r *request) permits(tool string) bool {
	return allowsScope(tool, r.propose, r.execute) && slices.Contains(r.profileTools, tool) && slices.ContainsFunc(r.visible, func(w workspace) bool { return slices.Contains(w.tools, tool) })
}

type fields map[string]any

func (w workspace) project(data fields) fields {
	out := fields{"workspaceId": w.ID}
	for _, key := range w.fields {
		if value, ok := data[key]; ok {
			out[key] = value
		}
	}
	return out
}
