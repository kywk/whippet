package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Link statuses stored in corgi_links.status.
const (
	LinkCreating    = "creating"
	LinkPendingSet  = "pending_setup"
	LinkPartial     = "partial"
	LinkAvailable   = "available"
	LinkUnavailable = "unavailable"
	LinkPaused      = "paused"
	LinkArchived    = "archived"
	LinkNoAccess    = "no_access"
)

// LinkRuntime is the mutable operating state kept under create_payload.runtime.
// The original creation data (externalProjectId, name) is never rewritten.
type LinkRuntime struct {
	Attempts     int               `json:"attempts,omitempty"`
	LastError    string            `json:"lastError,omitempty"` // fixed reason code
	TraceID      string            `json:"traceId,omitempty"`
	RetryAt      *time.Time        `json:"retryAt,omitempty"`
	ClaimUntil   *time.Time        `json:"claimUntil,omitempty"`
	Requirements []RequirementView `json:"requirements,omitempty"`
	Configured   int               `json:"configured"`
	Available    int               `json:"available"`
	Total        int               `json:"total"`
}

// RequirementView is one requirement's state on the subproject.
type RequirementView struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Pending   bool   `json:"pendingApproval,omitempty"`
}

// Link is the workspace-to-subproject mapping.
type Link struct {
	WorkspaceID       string      `json:"workspaceId"`
	LinkID            string      `json:"linkId"`
	SourceID          string      `json:"sourceId"`
	ParentProjectID   string      `json:"parentProjectId"`
	ExternalProjectID string      `json:"externalProjectId"`
	Name              string      `json:"name"`
	ProjectID         string      `json:"projectId,omitempty"`
	Status            string      `json:"status"`
	Revision          int64       `json:"revision"`
	LastCheckedAt     *time.Time  `json:"lastCheckedAt,omitempty"`
	CreateKey         string      `json:"-"`
	Runtime           LinkRuntime `json:"runtime"`
}

// ExternalProjectID is the stable Corgi external id of a workspace.
func ExternalProjectID(workspaceID string) string { return "whippet-" + workspaceID }

// LinkID is the public handle of a link; one link per workspace, so it is the
// workspace-scoped create key, which is already random and unique.
func (l Link) publicID() string { return l.CreateKey }

type linkStore struct{ db *sql.DB }

const linkCols = `workspace_id,source_id,parent_project_id,external_project_id,create_key,create_payload,COALESCE(project_id,''),status,revision,last_checked_at`

func scanLink(row interface{ Scan(...any) error }) (Link, error) {
	var l Link
	var payload []byte
	if err := row.Scan(&l.WorkspaceID, &l.SourceID, &l.ParentProjectID, &l.ExternalProjectID, &l.CreateKey, &payload, &l.ProjectID, &l.Status, &l.Revision, &l.LastCheckedAt); err != nil {
		return l, err
	}
	var p struct {
		Name    string      `json:"name"`
		Runtime LinkRuntime `json:"runtime"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return l, err
	}
	l.Name, l.Runtime, l.LinkID = p.Name, p.Runtime, l.CreateKey
	return l, nil
}

// Read returns the link of a workspace, or core.ErrNotFound.
func (s linkStore) Read(ctx context.Context, q core.QueryDB, workspaceID string) (Link, error) {
	l, err := scanLink(q.QueryRowContext(ctx, `SELECT `+linkCols+` FROM corgi_links WHERE workspace_id=$1`, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return l, core.ErrNotFound
	}
	return l, err
}

// EnsureIntent writes the creation intent for a workspace unless one exists.
// It never calls the upstream. The same row (and key) is returned on repeats.
func (s linkStore) EnsureIntent(ctx context.Context, workspaceID, sourceID, parentRef string) (Link, bool, error) {
	var name string
	if err := s.db.QueryRowContext(ctx, `SELECT name FROM workspaces WHERE id=$1`, workspaceID).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Link{}, false, core.ErrNotFound
		}
		return Link{}, false, err
	}
	payload, _ := json.Marshal(map[string]any{"externalProjectId": ExternalProjectID(workspaceID), "name": name, "runtime": LinkRuntime{}})
	res, err := s.db.ExecContext(ctx, `INSERT INTO corgi_links(workspace_id,source_id,parent_project_id,external_project_id,create_key,create_payload)
VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (workspace_id) DO NOTHING`, workspaceID, sourceID, parentRef, ExternalProjectID(workspaceID), core.NewID(), payload)
	if err != nil {
		return Link{}, false, err
	}
	n, _ := res.RowsAffected()
	l, err := s.Read(ctx, s.db, workspaceID)
	return l, n == 1, err
}

// Claim takes a short lease so only one instance works a link at a time.
func (s linkStore) Claim(ctx context.Context, workspaceID string, lease time.Duration) (Link, bool, error) {
	until := time.Now().UTC().Add(lease).Format(time.RFC3339Nano)
	row := s.db.QueryRowContext(ctx, `UPDATE corgi_links SET create_payload=jsonb_set(
 CASE WHEN create_payload#>>'{runtime,claimUntil}' IS NULL THEN create_payload
 ELSE jsonb_set(create_payload,'{runtime,lastError}','"unknown_result"'::jsonb) END,
 '{runtime,claimUntil}',to_jsonb($2::text),true)
WHERE workspace_id=$1 AND project_id IS NULL AND (create_payload#>>'{runtime,claimUntil}' IS NULL OR (create_payload#>>'{runtime,claimUntil}')::timestamptz < now())
RETURNING `+linkCols, workspaceID, until)
	l, err := scanLink(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Link{}, false, nil
	}
	return l, err == nil, err
}

// Save writes status, project id and runtime, releasing the lease. A nil
// projectID keeps the stored one. The stored project id never changes once set.
func (s linkStore) Save(ctx context.Context, l Link, status string, projectID string, rt LinkRuntime) error {
	rt.ClaimUntil = nil
	rtJSON, _ := json.Marshal(rt)
	res, err := s.db.ExecContext(ctx, `UPDATE corgi_links SET status=$2,
 project_id=COALESCE(project_id,NULLIF($3,'')),
 create_payload=jsonb_set(create_payload,'{runtime}',$4::jsonb,true),
 revision=revision+CASE WHEN status<>$2 OR (project_id IS NULL AND $3<>'') THEN 1 ELSE 0 END,
 last_checked_at=now(),updated_at=now()
WHERE workspace_id=$1 AND (create_payload#>>'{runtime,claimUntil}')::timestamptz IS NOT DISTINCT FROM $5::timestamptz`, l.WorkspaceID, status, projectID, string(rtJSON), l.Runtime.ClaimUntil)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.ErrNotFound
	}
	return nil
}

// Pending lists links that need creation work now.
func (s linkStore) Pending(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace_id FROM corgi_links
WHERE status='creating' AND project_id IS NULL
 AND COALESCE((create_payload#>>'{runtime,retryAt}')::timestamptz,'-infinity') <= now()
 AND COALESCE((create_payload#>>'{runtime,claimUntil}')::timestamptz,'-infinity') < now()
ORDER BY updated_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Known lists links with a subproject id for the batched status query.
func (s linkStore) Known(ctx context.Context, sourceID string) ([]Link, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+linkCols+` FROM corgi_links WHERE source_id=$1 AND project_id IS NOT NULL AND status<>'archived' ORDER BY workspace_id`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// Impact lists the workspaces whose mapping a change of the source would touch.
func (s linkStore) Impact(ctx context.Context, sourceID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace_id FROM corgi_links WHERE source_id=$1 ORDER BY workspace_id`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// mapCorgiStatus converts the six Corgi subproject states.
func mapCorgiStatus(s string) (string, error) {
	switch s {
	case "PENDING_CONFIGURATION":
		return LinkPendingSet, nil
	case "PARTIALLY_AVAILABLE":
		return LinkPartial, nil
	case "AVAILABLE":
		return LinkAvailable, nil
	case "UNAVAILABLE":
		return LinkUnavailable, nil
	case "SUSPENDED":
		return LinkPaused, nil
	case "ARCHIVED":
		return LinkArchived, nil
	}
	return "", fmt.Errorf("unknown subproject status %q", s)
}
