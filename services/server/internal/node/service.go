package node

import (
	"context"
	"database/sql"
	"sync"

	"github.com/lib/pq"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/core"
)

type store struct {
	db *sql.DB
}

type managementRoles interface {
	RequireSuperAdmin(context.Context, *sql.Tx, core.Actor) error
}

type managementAudits interface {
	Append(context.Context, core.Execer, audit.Entry, string, *string) error
}

type Service struct {
	store               store
	connections         sync.Map
	roles               managementRoles
	audits              managementAudits
	lockActiveWorkspace func(context.Context, *sql.Tx, string) error
}

func NewService(db *sql.DB, roles managementRoles, audits managementAudits, lockActiveWorkspace func(context.Context, *sql.Tx, string) error) *Service {
	return &Service{store: store{db: db}, roles: roles, audits: audits, lockActiveWorkspace: lockActiveWorkspace}
}

// Claim serializes local and Corgi seat reservations on the Manager row.
// The Run owner binds the attempt before the transaction releases that lock.
// ClaimCaps are the Manager abilities that gate which queued Runs it may claim.
type ClaimCaps struct{ CustomReport, ManagedAuthor bool }

func Claim[T any](ctx context.Context, s *Service, managerID string, capacity int, bind func(context.Context, *sql.Tx, string, pq.StringArray, ClaimCaps) (*T, bool, error)) (*T, error) {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Lock candidate workspaces before the Manager and Run. A workspace
	// already being archived can be skipped without blocking other work.
	workspaces, err := s.store.queuedWorkspaces(ctx, tx)
	if err != nil {
		return nil, err
	}
	manager, err := readNodeDispatchState(ctx, tx, managerID, true)
	if err != nil {
		return nil, err
	}
	if manager.Control != "enabled" {
		return nil, nil
	}
	assigned := make(pq.StringArray, 0, len(workspaces))
	for _, workspace := range workspaces {
		if manager.Allows(workspace) {
			assigned = append(assigned, workspace)
		}
	}
	conn := s.Connection(managerID)
	occupied, err := nodeOccupancy(ctx, tx, managerID)
	if err != nil {
		return nil, err
	}
	if conn.Available(min(manager.Capacity, capacity), occupied) == 0 || len(assigned) == 0 {
		return nil, nil
	}
	for {
		assignment, retry, err := bind(ctx, tx, managerID, assigned, ClaimCaps{CustomReport: conn.SupportsCustomReport(), ManagedAuthor: conn.ManagedAuthor})
		if err != nil {
			return nil, err
		}
		if !retry {
			return assignment, tx.Commit()
		}
	}
}
