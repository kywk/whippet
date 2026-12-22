package corgi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/core"
)

// ErrNoCorgiAssignment means the workspace has no assigned Corgi source, so no
// creation intent exists or can be written.
var ErrNoCorgiAssignment = errors.New("corgi: workspace has no assigned Corgi source")

// ErrSubprojectUnavailable means the subproject cannot take new work now.
var ErrSubprojectUnavailable = errors.New("corgi: subproject unavailable")

// Subprojects owns creation intents and subproject state.
// Nothing here runs inside a request transaction; callers only write intents.
type Subprojects struct {
	db    *sql.DB
	links linkStore
	open  KeyOpener
	// HTTPClient is a test seam (private CA); nil in production.
	HTTPClient *http.Client

	wakeCh chan struct{}
}

func NewSubprojects(db *sql.DB, open KeyOpener) *Subprojects {
	return &Subprojects{db: db, links: linkStore{db}, open: open, wakeCh: make(chan struct{}, 1)}
}

// Wake asks the background loop to run now.
func (m *Subprojects) Wake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

// Settings loads the current settings of a corgi source, with the key opened.
func (m *Subprojects) Settings(ctx context.Context, sourceID string) (ParentSettings, error) {
	s, err := LoadParentSettings(ctx, m.db, m.open, sourceID)
	s.HTTPClient = m.HTTPClient
	return s, err
}

func (m *Subprojects) client(ctx context.Context, sourceID string) (*corgisdk.Client, ParentSettings, error) {
	return m.clientForVersion(ctx, sourceID, 0)
}

func (m *Subprojects) clientForVersion(ctx context.Context, sourceID string, version int) (*corgisdk.Client, ParentSettings, error) {
	s, err := m.Settings(ctx, sourceID)
	if err != nil {
		return nil, s, err
	}
	if version != 0 && s.Version != version {
		return nil, s, errPrincipal
	}
	if !s.Configured() {
		return nil, s, fmt.Errorf("%w: corgi source not configured", core.ErrConflict)
	}
	return s.client(), s, nil
}

// ---- intents ---------------------------------------------------------------

// assignedSource returns the enabled Corgi source assigned to any role of the
// workspace together with its parent reference.
func (m *Subprojects) assignedSource(ctx context.Context, workspaceID string) (sourceID, parent string, err error) {
	var extra []byte
	err = m.db.QueryRowContext(ctx, `SELECT s.id,v.config FROM role_assignments a
JOIN agent_sources s ON s.id=a.source_id AND s.kind='corgi' AND s.enabled
JOIN agent_source_versions v ON v.source_id=s.id AND v.version=s.current_version
WHERE a.workspace_id=$1 AND a.state='assigned' AND a.role=ANY(s.roles)
 AND EXISTS(SELECT 1 FROM source_grants g WHERE g.workspace_id=a.workspace_id AND g.source_id=s.id AND g.role=a.role)
 AND EXISTS(SELECT 1 FROM workspaces w WHERE w.id=a.workspace_id AND w.archive_status='active') ORDER BY a.role LIMIT 1`, workspaceID).Scan(&sourceID, &extra)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNoCorgiAssignment
	}
	if err != nil {
		return "", "", err
	}
	e, err := ParseParentExtra(extra)
	if err != nil {
		return "", "", err
	}
	if e.Project == "" {
		return "", "", fmt.Errorf("%w: corgi source has no parent project", core.ErrConflict)
	}
	return sourceID, e.Project, nil
}

// RecordIntent persists the creation intent for the workspace's first Corgi
// selection. It does not call Corgi. Repeats return the same link.
func (m *Subprojects) RecordIntent(ctx context.Context, workspaceID string) (Link, bool, error) {
	src, parent, err := m.assignedSource(ctx, workspaceID)
	if err != nil {
		return Link{}, false, err
	}
	l, created, err := m.links.EnsureIntent(ctx, workspaceID, src, parent)
	if err == nil {
		m.Wake()
	}
	return l, created, err
}

// EnsureIntents writes intents for workspaces that got a Corgi assignment
// without going through the HTTP path (default assignments on creation).
func (m *Subprojects) EnsureIntents(ctx context.Context) error {
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT a.workspace_id FROM role_assignments a
JOIN agent_sources s ON s.id=a.source_id AND s.kind='corgi' AND s.enabled
JOIN workspaces w ON w.id=a.workspace_id AND w.archive_status='active'
WHERE a.state='assigned' AND NOT EXISTS (SELECT 1 FROM corgi_links l WHERE l.workspace_id=a.workspace_id)`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if _, _, err := m.RecordIntent(ctx, id); err != nil && !errors.Is(err, ErrNoCorgiAssignment) {
			return err
		}
	}
	return nil
}

// ReadLink returns the workspace mapping, or core.ErrNotFound.
func (m *Subprojects) ReadLink(ctx context.Context, workspaceID string) (Link, error) {
	return m.links.Read(ctx, m.db, workspaceID)
}

// Impact lists workspaces mapped through the source (for change rejection).
func (m *Subprojects) Impact(ctx context.Context, sourceID string) ([]string, error) {
	return m.links.Impact(ctx, sourceID)
}

// ---- creation --------------------------------------------------------------

type upstream struct {
	status     int
	retryAfter time.Duration
	trace      string
	unknown    bool
}

func classify(err error) upstream {
	u := upstream{}
	var api *corgisdk.ProblemDetail
	if errors.As(err, &api) {
		u.status = api.Status
		u.trace, _ = api.Body["traceId"].(string)
		if seconds, ok := api.Body["retryAfter"].(float64); ok && seconds > 0 && seconds <= 86400 {
			u.retryAfter = time.Duration(seconds) * time.Second
		}
	}
	u.unknown = u.status == 0 || u.status >= 500
	return u
}

func backoff(attempts int) time.Duration {
	d := 5 * time.Second << min(attempts, 6)
	return min(d, 5*time.Minute)
}

// createOne performs (or finishes) subproject creation for one workspace using
// the original external id and idempotency key. Outcomes unknown after a
// transport failure are looked up before anything is re-sent.
func (m *Subprojects) createOne(ctx context.Context, workspaceID string) error {
	l, ok, err := m.links.Claim(ctx, workspaceID, 2*time.Minute)
	if err != nil || !ok {
		return err
	}
	source, parent, err := m.assignedSource(ctx, workspaceID)
	if err != nil && !errors.Is(err, ErrNoCorgiAssignment) {
		return err
	}
	if source != l.SourceID || parent != l.ParentProjectID {
		rt := l.Runtime
		rt.LastError = ReasonAssignmentChanged
		return m.links.Save(ctx, l, LinkNoAccess, "", rt)
	}
	sc, _, err := m.client(ctx, l.SourceID)
	rt := l.Runtime
	rt.RetryAt = nil
	if err != nil {
		rt.Attempts++
		rt.LastError = "not_configured"
		at := time.Now().UTC().Add(backoff(rt.Attempts))
		rt.RetryAt = &at
		return m.links.Save(ctx, l, LinkCreating, "", rt)
	}
	if rt.Attempts > 0 || rt.LastError == "unknown_result" {
		if found, ferr := lookup(ctx, sc, l); ferr == nil && found != nil {
			return m.adopt(ctx, l, found, rt)
		} else if ferr != nil {
			// A lost response or expired lease does not prove the child is absent.
			u := classify(ferr)
			rt.TraceID = u.trace
			if u.status == 401 || u.status == 403 || u.status == 404 {
				return m.links.Save(ctx, l, LinkNoAccess, "", rt)
			}
			rt.Attempts++
			at := time.Now().UTC().Add(max(u.retryAfter, backoff(rt.Attempts)))
			rt.RetryAt = &at
			return m.links.Save(ctx, l, LinkCreating, "", rt)
		}
	}
	created, err := sc.CreateSubproject(ctx, l.ParentProjectID, l.ExternalProjectID, l.Name, l.CreateKey)
	if err == nil {
		return m.adopt(ctx, l, created, rt)
	}
	u := classify(err)
	rt.Attempts++
	rt.TraceID = u.trace
	switch {
	case u.status == 429:
		after := u.retryAfter
		if after <= 0 {
			after = backoff(rt.Attempts)
		}
		at := time.Now().UTC().Add(after)
		rt.RetryAt, rt.LastError = &at, "rate_limited"
		return m.links.Save(ctx, l, LinkCreating, "", rt)
	case u.status == 401 || u.status == 403:
		rt.LastError = "create_forbidden"
		return m.links.Save(ctx, l, LinkNoAccess, "", rt)
	case u.status == 404:
		rt.LastError = "parent_not_visible"
		return m.links.Save(ctx, l, LinkNoAccess, "", rt)
	case u.status == 409:
		if found, ferr := lookup(ctx, sc, l); ferr == nil && found != nil {
			return m.adopt(ctx, l, found, rt)
		}
		rt.LastError = "create_conflict"
		return m.links.Save(ctx, l, LinkUnavailable, "", rt)
	default: // unknown result: look up before any retry
		if found, ferr := lookup(ctx, sc, l); ferr == nil && found != nil {
			return m.adopt(ctx, l, found, rt)
		}
		at := time.Now().UTC().Add(backoff(rt.Attempts))
		rt.RetryAt, rt.LastError = &at, "unknown_result"
		return m.links.Save(ctx, l, LinkCreating, "", rt)
	}
}

func lookup(ctx context.Context, c *corgisdk.Client, l Link) (corgisdk.Object, error) {
	page, err := c.ListSubprojects(ctx, l.ParentProjectID, url.Values{"externalProjectId": {l.ExternalProjectID}})
	if err != nil {
		return nil, err
	}
	items, ok := page["subprojects"].([]any)
	if !ok || len(items) > 1 || str(page, "nextCursor") != "" {
		return nil, core.ErrConflict
	}
	if len(items) == 0 {
		return nil, nil
	}
	obj, ok := items[0].(map[string]any)
	if !ok || obj == nil {
		return nil, core.ErrConflict
	}
	return obj, nil
}

func str(o map[string]any, k string) string { v, _ := o[k].(string); return v }

func (m *Subprojects) adopt(ctx context.Context, l Link, s corgisdk.Object, rt LinkRuntime) error {
	if str(s, "id") == "" || s["externalProjectId"] != l.ExternalProjectID || s["name"] != l.Name {
		rt.LastError = "create_conflict"
		return m.links.Save(ctx, l, LinkUnavailable, "", rt)
	}
	rt.LastError, rt.RetryAt, rt.TraceID = "", nil, ""
	status, err := mapCorgiStatus(str(s, "status"))
	if err != nil {
		status = LinkUnavailable
		rt.LastError = "invalid_status"
	}
	if status == LinkAvailable || status == LinkPartial {
		status = LinkPendingSet
	}
	return m.links.Save(ctx, l, status, str(s, "id"), rt)
}

func (m *Subprojects) Process(ctx context.Context) error {
	ids, err := m.links.Pending(ctx, 20)
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		if err := m.createOne(ctx, id); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Reconcile re-queries one workspace's mapping. A link without a subproject
// retries creation with the original key and external id; a link with one
// refreshes status and per-alias availability. It never creates a link.
func (m *Subprojects) Reconcile(ctx context.Context, workspaceID string) (Link, error) {
	l, err := m.links.Read(ctx, m.db, workspaceID)
	if err != nil {
		return l, err
	}
	if l.Status == LinkArchived {
		return l, nil
	}
	if l.ProjectID == "" {
		// A manual retry (also after 403/404/409) reuses the original key.
		if l.Runtime.LastError == "rate_limited" && l.Runtime.RetryAt != nil && time.Now().Before(*l.Runtime.RetryAt) {
			return l, nil
		}
		if err := m.createOne(ctx, workspaceID); err != nil {
			return l, err
		}
		return m.links.Read(ctx, m.db, workspaceID)
	}
	sc, _, err := m.client(ctx, l.SourceID)
	if err != nil {
		return l, err
	}
	detail, err := sc.GetSubproject(ctx, l.ParentProjectID, l.ProjectID)
	rt := l.Runtime
	if err != nil {
		u := classify(err)
		if u.status == 401 || u.status == 403 || u.status == 404 {
			rt = LinkRuntime{LastError: "no_access", TraceID: u.trace}
			if err := m.links.Save(ctx, l, LinkNoAccess, "", rt); err != nil {
				return l, err
			}
			return m.links.Read(ctx, m.db, workspaceID)
		}
		return l, err
	}
	if detail["id"] != l.ProjectID || detail["externalProjectId"] != l.ExternalProjectID {
		return l, errPrincipal
	}
	status, err := mapCorgiStatus(str(detail, "status"))
	if err != nil {
		return l, err
	}
	rt = LinkRuntime{Total: len(aliases)}
	if status != LinkArchived && status != LinkPaused {
		found, e := listAliases(ctx, sc, l.ProjectID)
		if e != nil {
			status = LinkUnavailable
			rt.LastError = "discovery_failed"
			if u := classify(e); u.status == 401 || u.status == 403 || u.status == 404 {
				status = LinkNoAccess
				rt.LastError = "no_access"
			}
		} else {
			for _, name := range aliases {
				available, reason := found[name].availability()
				rt.Aliases = append(rt.Aliases, AliasView{Name: name, Available: available, Reason: reason})
				if available {
					rt.Available++
				}
			}

			switch rt.Available {
			case len(aliases):
				status = LinkAvailable
			case 0:
				if status != LinkPendingSet {
					status = LinkUnavailable
				}
			default:
				status = LinkPartial
			}
		}
	}
	if err := m.links.Save(ctx, l, status, "", rt); err != nil {
		return l, err
	}
	return m.links.Read(ctx, m.db, workspaceID)
}

func (m *Subprojects) Archive(ctx context.Context, ws, project, reason string) (Link, error) {
	l, err := m.ReadLink(ctx, ws)
	if err != nil {
		return l, err
	}
	if project == "" || project != l.ProjectID || l.ExternalProjectID != ExternalProjectID(ws) {
		return l, core.ErrConflict
	}
	c, _, err := m.client(ctx, l.SourceID)
	if err != nil {
		return l, err
	}
	child, err := c.GetSubproject(ctx, l.ParentProjectID, project)
	if err != nil {
		return l, err
	}
	rev, _ := child["revision"].(float64)
	if child["id"] != project || child["externalProjectId"] != l.ExternalProjectID || rev < 1 || float64(int64(rev)) != rev {
		return l, core.ErrConflict
	}
	if child["status"] != "ARCHIVED" {
		child, err = c.ArchiveSubproject(ctx, l.ParentProjectID, project, reason, int64(rev))
		if err != nil {
			if classify(err).status == 409 {
				return l, core.ErrConflict
			}
			return l, err
		}
		if child["id"] != project || child["status"] != "ARCHIVED" {
			return l, core.ErrConflict
		}
	}
	if err = m.links.Save(ctx, l, LinkArchived, "", LinkRuntime{}); err != nil {
		return l, err
	}
	return m.ReadLink(ctx, ws)
}

func (m *Subprojects) RefreshStatuses(ctx context.Context) error {
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT source_id FROM corgi_links WHERE project_id IS NOT NULL AND status<>'archived'`)
	if err != nil {
		return err
	}
	var sources []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return err
		}
		sources = append(sources, s)
	}
	rows.Close()
	var first error
	for _, src := range sources {
		if err := m.refreshSource(ctx, src); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (m *Subprojects) refreshSource(ctx context.Context, sourceID string) error {
	links, err := m.links.Known(ctx, sourceID)
	if err != nil {
		return err
	}
	var first error
	for _, l := range links {
		if _, err := m.Reconcile(ctx, l.WorkspaceID); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (m *Subprojects) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		_ = m.EnsureIntents(ctx)
		_ = m.Process(ctx)
		_ = m.RefreshStatuses(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.wakeCh:
		}
	}
}
