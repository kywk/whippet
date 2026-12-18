package corgi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/core"
)

// ErrNoCorgiAssignment means the workspace has no assigned Corgi source, so no
// creation intent exists or can be written.
var ErrNoCorgiAssignment = errors.New("corgi: workspace has no assigned Corgi source")

// ErrSubprojectUnavailable means the subproject cannot take new work now.
var ErrSubprojectUnavailable = errors.New("corgi: subproject unavailable")

// Subprojects owns parent connections, creation intents and subproject state.
// Nothing here runs inside a request transaction; callers only write intents.
type Subprojects struct {
	db         *sql.DB
	links      linkStore
	open       KeyOpener
	SkillsRoot string
	// HTTPClient is a test seam (private CA); nil in production.
	HTTPClient *http.Client

	life   context.Context
	cancel context.CancelFunc
	wakeCh chan struct{}

	mu      sync.Mutex
	clients map[string]*parentClient
	opened  map[string]*openEntry
}

type parentClient struct {
	fp       string
	cancel   context.CancelFunc
	client   *corgisdk.SubprojectClient
	settings ParentSettings
}

type openEntry struct {
	sub  *corgisdk.Subproject
	refs int
}

// NewSubprojects builds the manager. Connections live as long as Close is not
// called, independent of any HTTP request.
func NewSubprojects(db *sql.DB, open KeyOpener, skillsRoot string) *Subprojects {
	ctx, cancel := context.WithCancel(context.Background())
	return &Subprojects{
		db: db, links: linkStore{db}, open: open, SkillsRoot: skillsRoot,
		life: ctx, cancel: cancel, wakeCh: make(chan struct{}, 1),
		clients: map[string]*parentClient{}, opened: map[string]*openEntry{},
	}
}

// Close releases every parent connection and opened subproject.
func (m *Subprojects) Close() {
	m.cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.opened {
		e.sub.Close()
	}
	m.opened = map[string]*openEntry{}
	for _, c := range m.clients {
		c.cancel()
	}
	m.clients = map[string]*parentClient{}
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

func (m *Subprojects) client(ctx context.Context, sourceID string) (*corgisdk.SubprojectClient, ParentSettings, error) {
	return m.clientForVersion(ctx, sourceID, 0)
}

func (m *Subprojects) clientForVersion(ctx context.Context, sourceID string, version int) (*corgisdk.SubprojectClient, ParentSettings, error) {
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.clients[sourceID]; c != nil && c.fp == s.Fingerprint() {
		return c.client, s, nil
	}
	if old := m.clients[sourceID]; old != nil {
		old.cancel()
		delete(m.clients, sourceID)
	}
	cctx, cancel := context.WithCancel(m.life)
	o := s.options()
	o.Projects = []string{s.Project}
	sc, err := corgisdk.NewSubprojectClient(cctx, o)
	if err != nil {
		cancel()
		return nil, s, err
	}
	m.clients[sourceID] = &parentClient{fp: s.Fingerprint(), cancel: cancel, client: sc, settings: s}
	return sc, s, nil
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
	var api *corgisdk.APIError
	if errors.As(err, &api) {
		u.status, u.retryAfter = api.StatusCode, api.RetryAfter
	}
	var sdk *corgisdk.SDKError
	if errors.As(err, &sdk) {
		if u.status == 0 {
			u.status = sdk.HTTPStatus
		}
		if u.retryAfter == 0 && sdk.RetryAfter > 0 {
			u.retryAfter = time.Duration(sdk.RetryAfter) * time.Second
		}
		u.trace = sdk.TraceID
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
		if found, ferr := sc.Subproject(ctx, l.ExternalProjectID); ferr == nil {
			return m.adopt(ctx, l, found, rt)
		} else if rt.LastError == "unknown_result" {
			// A lost response or expired lease does not prove the child is absent.
			u := classify(ferr)
			rt.TraceID = u.trace
			if u.status == 403 || u.status == 404 {
				return m.links.Save(ctx, l, LinkNoAccess, "", rt)
			}
			rt.Attempts++
			at := time.Now().UTC().Add(max(u.retryAfter, backoff(rt.Attempts)))
			rt.RetryAt = &at
			return m.links.Save(ctx, l, LinkCreating, "", rt)
		}
	}
	created, err := sc.CreateSubproject(ctx, corgisdk.CreateSubprojectRequest{
		ExternalProjectID: l.ExternalProjectID, Name: l.Name, IdempotencyKey: l.CreateKey,
	})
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
	case u.status == 403:
		rt.LastError = "create_forbidden"
		return m.links.Save(ctx, l, LinkNoAccess, "", rt)
	case u.status == 404:
		rt.LastError = "parent_not_visible"
		return m.links.Save(ctx, l, LinkNoAccess, "", rt)
	case u.status == 409:
		if found, ferr := sc.Subproject(ctx, l.ExternalProjectID); ferr == nil {
			return m.adopt(ctx, l, found, rt)
		}
		rt.LastError = "create_conflict"
		return m.links.Save(ctx, l, LinkUnavailable, "", rt)
	default: // unknown result: look up before any retry
		if found, ferr := sc.Subproject(ctx, l.ExternalProjectID); ferr == nil {
			return m.adopt(ctx, l, found, rt)
		}
		at := time.Now().UTC().Add(backoff(rt.Attempts))
		rt.RetryAt, rt.LastError = &at, "unknown_result"
		return m.links.Save(ctx, l, LinkCreating, "", rt)
	}
}

func (m *Subprojects) adopt(ctx context.Context, l Link, s *corgisdk.SubprojectSummary, rt LinkRuntime) error {
	if s.ExternalProjectID != l.ExternalProjectID || s.Name != l.Name {
		rt.LastError = "create_conflict"
		return m.links.Save(ctx, l, LinkUnavailable, "", rt)
	}
	status, err := mapCorgiStatus(s.Status)
	if err != nil {
		rt.LastError = "invalid_status"
		return m.links.Save(ctx, l, LinkCreating, "", rt)
	}
	rt.LastError, rt.RetryAt, rt.TraceID = "", nil, ""
	rt.Configured, rt.Available, rt.Total = s.Configured, s.Available, s.Total
	return m.links.Save(ctx, l, status, s.ID, rt)
}

// Process runs pending creations once.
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
// refreshes status and per-requirement detail. It never creates a link.
func (m *Subprojects) Reconcile(ctx context.Context, workspaceID string) (Link, error) {
	l, err := m.links.Read(ctx, m.db, workspaceID)
	if err != nil {
		return l, err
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
	detail, err := sc.GetSubproject(ctx, l.ProjectID)
	rt := l.Runtime
	if err != nil {
		u := classify(err)
		rt.TraceID = u.trace
		if u.status == 403 || u.status == 404 {
			rt.LastError = "no_access"
			if err := m.links.Save(ctx, l, LinkNoAccess, "", rt); err != nil {
				return l, err
			}
			return m.links.Read(ctx, m.db, workspaceID)
		}
		return l, err
	}
	status, err := mapCorgiStatus(detail.Status)
	if err != nil {
		return l, err
	}
	rt.LastError, rt.TraceID = "", ""
	rt.Configured, rt.Available, rt.Total = detail.Configured, detail.Available, detail.Total
	rt.Requirements = rt.Requirements[:0]
	for _, a := range detail.Agents {
		rt.Requirements = append(rt.Requirements, RequirementView{Name: a.Name, Available: a.Available, Reason: a.Reason, Pending: a.PendingApproval})
	}
	if err := m.links.Save(ctx, l, status, "", rt); err != nil {
		return l, err
	}
	return m.links.Read(ctx, m.db, workspaceID)
}

// RefreshStatuses updates every known subproject with SubprojectStatuses in
// batches of at most 100 external ids.
func (m *Subprojects) RefreshStatuses(ctx context.Context) error {
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT source_id FROM corgi_links WHERE project_id IS NOT NULL`)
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

const statusBatch = 100

func (m *Subprojects) refreshSource(ctx context.Context, sourceID string) error {
	sc, _, err := m.client(ctx, sourceID)
	if err != nil {
		return err
	}
	links, err := m.links.Known(ctx, sourceID)
	if err != nil {
		return err
	}
	for start := 0; start < len(links); start += statusBatch {
		batch := links[start:min(start+statusBatch, len(links))]
		ids := make([]string, len(batch))
		for i, l := range batch {
			ids[i] = l.ExternalProjectID
		}
		res, err := sc.SubprojectStatuses(ctx, ids)
		if err != nil {
			return err
		}
		for i, r := range res {
			l, rt := batch[i], batch[i].Runtime
			if r.Error != nil || r.Subproject == nil {
				rt.LastError = "no_access"
				if err := m.links.Save(ctx, l, LinkNoAccess, "", rt); err != nil {
					return err
				}
				continue
			}
			status, err := mapCorgiStatus(r.Subproject.Status)
			if err != nil {
				continue
			}
			rt.LastError = ""
			rt.Configured, rt.Available, rt.Total = r.Subproject.Configured, r.Subproject.Available, r.Subproject.Total
			if err := m.links.Save(ctx, l, status, "", rt); err != nil {
				return err
			}
		}
	}
	return nil
}

// Run is the background loop: intents, creations, then status refresh.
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

// ---- execution references (heartbeat) --------------------------------------

// SubprojectLease is one reference to an opened subproject. The heartbeat for
// a subproject runs while at least one lease is held.
type SubprojectLease struct {
	m       *Subprojects
	ws      string
	sub     *corgisdk.Subproject
	release sync.Once
}

// Acquire opens the workspace's subproject (Open) and counts a reference.
// Subprojects that cannot take work (pending, unavailable, paused, archived,
// no access) are refused here.
func (m *Subprojects) Acquire(ctx context.Context, workspaceID string) (*SubprojectLease, error) {
	l, err := m.links.Read(ctx, m.db, workspaceID)
	if err != nil {
		return nil, err
	}
	if l.ProjectID == "" || (l.Status != LinkPartial && l.Status != LinkAvailable) {
		return nil, fmt.Errorf("%w: status %s", ErrSubprojectUnavailable, l.Status)
	}
	sc, _, err := m.client(ctx, l.SourceID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.opened[workspaceID]
	if e == nil {
		sub, err := sc.Open(ctx, l.ExternalProjectID)
		if err != nil {
			return nil, err
		}
		e = &openEntry{sub: sub}
		m.opened[workspaceID] = e
	}
	e.refs++
	return &SubprojectLease{m: m, ws: workspaceID, sub: e.sub}, nil
}

// Requirement checks one requirement on the live subproject. AVAILABLE still
// re-verifies; PARTIALLY_AVAILABLE passes only for available requirements.
func (l *SubprojectLease) Requirement(ctx context.Context, name string) (RequirementView, error) {
	d, err := l.sub.Status(ctx)
	if err != nil {
		return RequirementView{}, err
	}
	switch d.Status {
	case "UNAVAILABLE", "SUSPENDED", "ARCHIVED", "PENDING_CONFIGURATION":
		return RequirementView{Name: name, Reason: d.Status}, ErrSubprojectUnavailable
	}
	for _, a := range d.Agents {
		if a.Name == name {
			v := RequirementView{Name: a.Name, Available: a.Available, Reason: a.Reason, Pending: a.PendingApproval}
			if !a.Available {
				return v, ErrSubprojectUnavailable
			}
			return v, nil
		}
	}
	return RequirementView{Name: name, Reason: "agent_not_configured"}, ErrSubprojectUnavailable
}

// Subproject exposes the SDK handle for Invoke (AA-13).
func (l *SubprojectLease) Subproject() *corgisdk.Subproject { return l.sub }

// Release drops the reference; the last one Closes the subproject so the
// heartbeat stops. Safe to call more than once.
func (l *SubprojectLease) Release() {
	l.release.Do(func() {
		l.m.mu.Lock()
		defer l.m.mu.Unlock()
		e := l.m.opened[l.ws]
		if e == nil {
			return
		}
		if e.refs--; e.refs <= 0 {
			e.sub.Close()
			delete(l.m.opened, l.ws)
		}
	})
}
