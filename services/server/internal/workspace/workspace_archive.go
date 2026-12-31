package workspace

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

type ArchiveStatus string

const (
	Active    ArchiveStatus = "active"
	Archiving ArchiveStatus = "archiving"
	Archived  ArchiveStatus = "archived"
)

var (
	ErrArchiving          = notice.Wrap(core.ErrConflict, notice.WorkspaceArchiving)
	ErrArchived           = notice.Wrap(core.ErrConflict, notice.WorkspaceArchived)
	ErrManagementRevision = notice.Wrap(core.ErrConflict, notice.ManagementRevisionStale)
)

func (s ArchiveStatus) WorkError() error {
	switch s {
	case Archiving:
		return ErrArchiving
	case Archived:
		return ErrArchived
	default:
		return nil
	}
}

func ErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrArchiving):
		return "workspace_archiving"
	case errors.Is(err, ErrArchived):
		return "workspace_archived"
	default:
		return ""
	}
}

type Management struct {
	State            ArchiveStatus `json:"state"`
	Revision         int           `json:"revision"`
	ArchiveMode      *string       `json:"archiveMode"`
	ArchiveStartedAt *time.Time    `json:"archiveStartedAt"`
	ArchivedAt       *time.Time    `json:"archivedAt"`
}

const workspaceManagementColumns = `w.archive_status,w.management_revision,w.archive_mode,w.archive_started_at,w.archived_at`

func (m *Management) scanFields() []any {
	return []any{&m.State, &m.Revision, &m.ArchiveMode, &m.ArchiveStartedAt, &m.ArchivedAt}
}

func (m *Management) setUTC() {
	if m.ArchiveStartedAt != nil {
		at := m.ArchiveStartedAt.UTC()
		m.ArchiveStartedAt = &at
	}
	if m.ArchivedAt != nil {
		at := m.ArchivedAt.UTC()
		m.ArchivedAt = &at
	}
}

type Summary struct {
	ID          string                    `json:"id"`
	Name        string                    `json:"name"`
	Lifecycle   string                    `json:"lifecycle"`
	Management  Management                `json:"management"`
	Permissions core.WorkspacePermissions `json:"permissions"`
}

type ArchiveImpact struct {
	QueuedRuns         int `json:"queuedRuns"`
	ActiveRuns         int `json:"activeRuns"`
	ExternalClaims     int `json:"externalClaims"`
	BrowserLeases      int `json:"browserLeases"`
	UnreleasedRunSlots int `json:"unreleasedRunSlots"`
}

type ManagedWorkspace struct {
	Workspace Summary       `json:"workspace"`
	Impact    ArchiveImpact `json:"impact"`
}

const workspaceSummaryColumns = `w.id,COALESCE(w.management_name,w.name),w.lifecycle,` + workspaceManagementColumns

func scanWorkspaceSummary(row core.Scanner, role core.SiteRole, extra ...any) (Summary, error) {
	var item Summary
	fields := []any{&item.ID, &item.Name, &item.Lifecycle}
	fields = append(fields, item.Management.scanFields()...)
	err := row.Scan(append(fields, extra...)...)
	item.Management.setUTC()
	item.Permissions = access.PermissionsForWorkspace(role, access.NoMemberRole)
	return item, core.DBError(err)
}

func (s *Service) ManagedWorkspaces(ctx context.Context, role core.SiteRole, state, after string, limit int) ([]Summary, *string, error) {
	var cursor *string
	if after != "" {
		cursor = &after
	}
	return listManagedWorkspaces(ctx, s.store.db, role, state, cursor, limit)
}

const workspaceBusyRun = `status IN ('dispatched','running','collecting','cancelling')`
const workspaceUnfinishedRun = `(status IN ('queued','dispatched','running','collecting','cancelling') OR NOT slot_released)`

func RequireActiveWorkspace(ctx context.Context, tx *sql.Tx, id string) error {
	status, err := LockWorkStatus(ctx, tx, id)
	if err != nil {
		return err
	}
	return status.WorkError()
}

func (s *Service) lockManagedWorkspace(ctx context.Context, tx *sql.Tx, actor core.Actor, id string, revision int) (Summary, core.SiteRole, error) {
	if revision < 1 {
		return Summary{}, core.NoSiteRole, core.ErrInvalid
	}
	role, err := s.roles.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return Summary{}, role, err
	}
	if !access.IsSiteAdmin(role) {
		return Summary{}, role, core.ErrForbidden
	}
	item, err := lockWorkspaceSummary(ctx, tx, id, role)
	if err == nil && item.Management.Revision != revision {
		err = ErrManagementRevision
	}
	return item, role, err
}

func (s *Service) RenameManagedWorkspace(ctx context.Context, actor core.Actor, id string, revision int, name string) (ManagedWorkspace, error) {
	name = strings.TrimSpace(name)
	if !configName(name) {
		return ManagedWorkspace{}, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return ManagedWorkspace{}, err
	}
	defer tx.Rollback()
	current, role, err := s.lockManagedWorkspace(ctx, tx, actor, id, revision)
	if err != nil {
		return ManagedWorkspace{}, err
	}
	if current.Name != name {
		if err := renameWorkspaceRecord(ctx, tx, id, name); err != nil {
			return ManagedWorkspace{}, err
		}
		if err := s.audit.Append(ctx, tx, audit.ForActor(actor, "rename_workspace", "workspace", id, &id), "succeeded", nil); err != nil {
			return ManagedWorkspace{}, err
		}
	}
	return commitManagedWorkspace(ctx, tx, id, role)
}

func (s *Service) ArchiveWorkspace(ctx context.Context, actor core.Actor, id string, revision int, mode string) (ManagedWorkspace, error) {
	if mode != "drain" && mode != "cancel" {
		return ManagedWorkspace{}, core.ErrInvalid
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return ManagedWorkspace{}, err
	}
	defer tx.Rollback()
	current, role, err := s.lockManagedWorkspace(ctx, tx, actor, id, revision)
	if err != nil {
		return ManagedWorkspace{}, err
	}
	management := current.Management
	if core.StringValue(management.ArchiveMode) == mode {
		return commitManagedWorkspace(ctx, tx, id, role)
	}
	if management.State == Archived || (management.State == Archiving && mode == "drain") {
		return ManagedWorkspace{}, core.ErrConflict
	}

	if err := s.work.CancelWorkspaceWork(ctx, tx, id, mode == "cancel"); err != nil {
		return ManagedWorkspace{}, err
	}
	item, err := readManagedWorkspace(ctx, tx, id, role)
	if err != nil {
		return ManagedWorkspace{}, err
	}
	next := Archiving
	if item.Impact == (ArchiveImpact{}) {
		next = Archived
		if err := s.work.StopWorkspaceFollowups(ctx, tx, id); err != nil {
			return ManagedWorkspace{}, err
		}
	}
	if err := startWorkspaceArchive(ctx, tx, id, next, mode); err != nil {
		return ManagedWorkspace{}, err
	}
	outcome := "accepted"
	if next == Archived {
		outcome = "succeeded"
	}
	if err := s.audit.Append(ctx, tx, audit.ForActor(actor, "archive_workspace", "workspace", id, &id), outcome, nil); err != nil {
		return ManagedWorkspace{}, err
	}
	return commitManagedWorkspace(ctx, tx, id, role)
}

func (s *Service) RestoreWorkspace(ctx context.Context, actor core.Actor, id string, revision int) (ManagedWorkspace, error) {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return ManagedWorkspace{}, err
	}
	defer tx.Rollback()
	current, role, err := s.lockManagedWorkspace(ctx, tx, actor, id, revision)
	if err != nil {
		return ManagedWorkspace{}, err
	}
	switch current.Management.State {
	case Archiving:
		return ManagedWorkspace{}, ErrArchiving
	case Archived:
		if err := restoreWorkspaceRecord(ctx, tx, id); err != nil {
			return ManagedWorkspace{}, err
		}
		if err := s.audit.Append(ctx, tx, audit.ForActor(actor, "restore_workspace", "workspace", id, &id), "succeeded", nil); err != nil {
			return ManagedWorkspace{}, err
		}
	}
	return commitManagedWorkspace(ctx, tx, id, role)
}

func commitManagedWorkspace(ctx context.Context, tx *sql.Tx, id string, role core.SiteRole) (ManagedWorkspace, error) {
	item, err := readManagedWorkspace(ctx, tx, id, role)
	if err != nil {
		return item, err
	}
	return item, tx.Commit()
}

func (s *Service) FinalizeArchives(ctx context.Context) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ids, err := lockArchivingWorkspaces(ctx, tx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		// Read pending work after acquiring the lock, including a reservation
		// that committed before the archive transaction.
		item, err := readManagedWorkspace(ctx, tx, id, core.NoSiteRole)
		if err != nil {
			return err
		}
		if item.Impact != (ArchiveImpact{}) {
			continue
		}
		if err := s.work.StopWorkspaceFollowups(ctx, tx, id); err != nil {
			return err
		}
		if err := finishWorkspaceArchive(ctx, tx, id); err != nil {
			return err
		}
		if err := s.audit.Append(ctx, tx, audit.ForActor(core.Actor{}, "archive_workspace", "workspace", id, &id), "succeeded", nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Deferred validation and Plan progression must never resume simply because a
// Workspace was restored before the next scheduler tick.

func (s *Service) ManagedWorkspace(ctx context.Context, id string, role core.SiteRole) (ManagedWorkspace, error) {
	return readManagedWorkspace(ctx, s.store.db, id, role)
}
