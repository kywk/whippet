package node

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
)

const (
	managementManager = "manager"
)

type managementCapabilities struct {
	Modes   []string `json:"modes"`
	Engines []string `json:"engines"`
	Skills  []string `json:"skills"`
}

type managementCapacity struct {
	Total     *int `json:"total"`
	Occupied  int  `json:"occupied"`
	Available *int `json:"available"`
}

type managementAttempt struct {
	RunID       string  `json:"runId"`
	AttemptID   string  `json:"attemptId"`
	WorkspaceID string  `json:"workspaceId"`
	Status      string  `json:"status"`
	LeaseID     *string `json:"leaseId"`
}

type managementBrowserLease struct {
	SessionID   string    `json:"sessionId"`
	LeaseID     string    `json:"leaseId"`
	WorkspaceID string    `json:"workspaceId"`
	RunID       *string   `json:"runId"`
	State       string    `json:"state"`
	DeadlineAt  time.Time `json:"deadlineAt"`
}

type Resource struct {
	ID             string                   `json:"id"`
	Source         string                   `json:"source"`
	Name           string                   `json:"name"`
	Revision       int                      `json:"revision"`
	WorkspaceIDs   []string                 `json:"workspaceIds"`
	Control        string                   `json:"control"`
	Connection     string                   `json:"connection"`
	LastActivityAt *time.Time               `json:"lastActivityAt"`
	Capabilities   managementCapabilities   `json:"capabilities"`
	Capacity       managementCapacity       `json:"capacity"`
	Attempts       []managementAttempt      `json:"attempts"`
	BrowserLeases  []managementBrowserLease `json:"browserLeases"`
	AllowedActions []string                 `json:"allowedActions"`
}

func ResourceID(value string) (source, id string, ok bool) {
	source, id, ok = strings.Cut(value, ":")
	if !ok {
		return source, id, false
	}
	if source == managementManager {
		return source, id, len(id) > 0 && len(id) <= 128
	}
	return source, id, false
}

func (s *Service) Resources(ctx context.Context, after string, limit int) (ResourcePage, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ResourcePage{}, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT ('manager:'||id) COLLATE "C" AS resource_id FROM managers
 WHERE ('manager:'||id) COLLATE "C">$1 ORDER BY resource_id LIMIT $2`, after, limit+1)
	if err != nil {
		return ResourcePage{}, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return ResourcePage{}, err
		}
		ids = append(ids, id)
	}
	if err = rows.Close(); err != nil {
		return ResourcePage{}, err
	}
	if err = rows.Err(); err != nil {
		return ResourcePage{}, err
	}
	items := make([]Resource, 0, len(ids))
	for _, id := range ids {
		_, node, _ := ResourceID(id)
		item, err := readManagementResource(ctx, tx, id, s.Connection(node))
		if err != nil {
			return ResourcePage{}, err
		}
		items = append(items, item)
	}
	page := ResourcePage{Items: items}
	if len(items) > limit {
		page.Items, page.NextAfter = items[:limit], core.StringPointer(items[limit-1].ID)
	}
	return page, tx.Commit()
}

func readManagementResource(ctx context.Context, q core.QueryDB, resourceID string, connection Connection) (Resource, error) {
	source, id, valid := ResourceID(resourceID)
	if !valid {
		return Resource{}, core.ErrInvalid
	}
	item := Resource{ID: source + ":" + id, Source: source, Connection: "waiting_connection",
		Capabilities: managementCapabilities{Modes: []string{}}, Attempts: []managementAttempt{}, BrowserLeases: []managementBrowserLease{}, AllowedActions: []string{}}
	if source == managementManager {
		if err := loadManagementManagerResource(ctx, q, &item, id, connection); err != nil {
			return item, err
		}
	} else {
		return item, core.ErrNotFound
	}
	if item.LastActivityAt != nil {
		utc := item.LastActivityAt.UTC()
		item.LastActivityAt = &utc
	}
	return item, nil
}

func loadManagementManagerResource(ctx context.Context, q core.QueryDB, item *Resource, id string, connection Connection) error {
	m, err := readNodeDispatchState(ctx, q, id, false)
	if err != nil {
		return err
	}
	item.Name, item.Revision, item.Control, item.WorkspaceIDs, item.LastActivityAt = m.ID, m.Revision, m.Control, m.WorkspaceIDs, m.LastHeartbeat
	item.Capabilities.Modes = []string{"managed"}
	item.Capacity.Occupied, err = nodeOccupancy(ctx, q, id)
	if err != nil {
		return err
	}
	if m.LastHeartbeat != nil {
		item.Connection = "offline"
	}
	if connection.ManagerID == id && connection.Online(time.Now()) {
		item.Connection = "online"
		if connection.Capabilities != nil {
			item.Capabilities.Engines, item.Capabilities.Skills = connection.Capabilities.Engines, connection.Capabilities.Skills
		}
		item.Capacity.Total = &m.Capacity
		available := connection.Available(m.Capacity, item.Capacity.Occupied)
		var anyActive bool
		if err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE archive_status='active'
 AND ($1::uuid[] IS NULL OR id=ANY($1)))`, m.WorkspaceIDs).Scan(&anyActive); err != nil {
			return err
		}
		if m.Control != "enabled" || !anyActive {
			available = 0
		}
		item.Capacity.Available = &available
	}
	switch m.Control {
	case "enabled":
		item.AllowedActions = []string{"assign", "pause_dispatch", "drain_remove"}
	case "paused":
		item.AllowedActions = []string{"assign", "resume_dispatch", "drain_remove"}
	case "draining":
		item.AllowedActions = []string{"drain_remove"}
	case "removed":
		item.AllowedActions = []string{"assign"}
	}
	item.Attempts, err = managementAttempts(ctx, q, id)
	if err == nil {
		item.BrowserLeases, err = managementLeases(ctx, q, id)
	}
	return err
}

func managementAttempts(ctx context.Context, q core.QueryDB, id string) ([]managementAttempt, error) {
	query := `SELECT r.id,r.attempt_id,r.workspace_id,r.status,NULL::uuid
 FROM runs r WHERE r.manager_id=$1 AND NOT r.slot_released ORDER BY r.queue_seq`
	rows, err := q.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []managementAttempt{}
	for rows.Next() {
		var a managementAttempt
		if err = rows.Scan(&a.RunID, &a.AttemptID, &a.WorkspaceID, &a.Status, &a.LeaseID); err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	return items, rows.Err()
}

func managementLeases(ctx context.Context, q core.QueryDB, id string) ([]managementBrowserLease, error) {
	rows, err := q.QueryContext(ctx, `SELECT session_id,lease_id,workspace_id,author_run_id,state,deadline_at
 FROM agent_browser_leases WHERE manager_id=$1 AND NOT reclaimed ORDER BY session_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []managementBrowserLease{}
	for rows.Next() {
		var b managementBrowserLease
		if err = rows.Scan(&b.SessionID, &b.LeaseID, &b.WorkspaceID, &b.RunID, &b.State, &b.DeadlineAt); err != nil {
			return nil, err
		}
		b.DeadlineAt = b.DeadlineAt.UTC()
		items = append(items, b)
	}
	return items, rows.Err()
}

func (s *Service) ChangeManager(ctx context.Context, id, action string, revision int, workspaces []string) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.roles.RequireSuperAdmin(ctx, tx, core.ActorFromContext(ctx)); err != nil {
		return err
	}
	if action == "assign" {
		for _, workspace := range workspaces {
			if err = s.lockActiveWorkspace(ctx, tx, workspace); err != nil {
				return err
			}
		}
	}
	manager, err := readNodeDispatchState(ctx, tx, id, true)
	if err != nil {
		return err
	}
	if manager.Revision != revision {
		return ErrManagementStale
	}
	state, assigned := manager.Control, []string(manager.WorkspaceIDs)
	switch action {
	case "assign":
		if state == "draining" {
			return ErrManagementBusy
		}
		if state == "removed" {
			state = "paused"
		}
		assigned = workspaces
	case "resume_dispatch", "pause_dispatch":
		if state == "draining" || state == "removed" {
			return core.ErrConflict
		}
		state = "enabled"
		if action == "pause_dispatch" {
			state = "paused"
		}
	case "drain_remove":
		occupied, err := nodeOccupancy(ctx, tx, id)
		if err != nil {
			return err
		}
		state = "draining"
		if occupied == 0 {
			state, assigned = "removed", []string{}
		}
	default:
		return ErrManagementAction
	}
	if state != manager.Control || (assigned == nil) != (manager.WorkspaceIDs == nil) || !slices.Equal(assigned, manager.WorkspaceIDs) {
		if _, err = tx.ExecContext(ctx, `UPDATE managers SET dispatch_state=$2,dispatch_workspace_ids=$3,dispatch_revision=dispatch_revision+1
 WHERE id=$1`, id, state, pq.Array(assigned)); err != nil {
			return err
		}
		if err = s.auditManagement(ctx, tx, core.ActorFromContext(ctx), action, id, "succeeded", nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) FinalizeManagers(ctx context.Context) error {
	rows, err := s.store.db.QueryContext(ctx, `SELECT id FROM managers WHERE dispatch_state='draining' ORDER BY id`)
	if err != nil {
		return err
	}
	ids, err := scanNodeIDs(rows)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = s.finalizeDrainingNode(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) finalizeDrainingNode(ctx context.Context, id string) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	m, err := readNodeDispatchState(ctx, tx, id, true)
	if err != nil || m.Control != "draining" {
		return err
	}
	occupied, err := nodeOccupancy(ctx, tx, id)
	if err != nil || occupied != 0 {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE managers SET dispatch_state='removed',dispatch_workspace_ids='{}',dispatch_revision=dispatch_revision+1
 WHERE id=$1`, id); err != nil {
		return err
	}
	if err = s.auditManagement(ctx, tx, core.Actor{}, "drain_remove", id, "succeeded", nil); err != nil {
		return err
	}
	return tx.Commit()
}

func scanNodeIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type ResourcePage struct {
	Items     []Resource `json:"items"`
	NextAfter *string    `json:"nextAfter"`
}

const (
	ErrManagementStale  core.ManagementError = "stale_revision"
	ErrManagementBusy   core.ManagementError = "resource_busy"
	ErrManagementAction core.ManagementError = "action_unavailable"
)

func (s *Service) Resource(ctx context.Context, resourceID string) (Resource, error) {
	_, id, _ := ResourceID(resourceID)
	return readManagementResource(ctx, s.store.db, resourceID, s.Connection(id))
}

func (s *Service) AuditDenied(ctx context.Context, resourceID, outcome, code string) error {
	return s.auditManagement(ctx, s.store.db, core.ActorFromContext(ctx), "resource_action", resourceID, outcome, &code)
}

func (s *Service) auditManagement(ctx context.Context, exec core.Execer, actor core.Actor, action, id, outcome string, code *string) error {
	return s.audits.Append(ctx, exec, audit.ForActor(actor, action, managementManager, id, nil), outcome, code)
}
