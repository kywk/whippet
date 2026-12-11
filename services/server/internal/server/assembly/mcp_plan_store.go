package assembly

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/mcp"
	"github.com/whippet/whippet/services/server/internal/plan"
)

type mcpPlanService interface {
	ReadForEditing(context.Context, core.QueryDB, string, string) (*plan.Plan, error)
	LockForEditing(context.Context, *sql.Tx, string, string) (*plan.Plan, error)
	HasPendingModuleValidation(context.Context, core.QueryDB, string, int) (bool, error)
	BindModuleValidation(context.Context, core.Execer, string, int, string) error
}

type mcpPlanStore struct{ plans mcpPlanService }

func (s mcpPlanStore) ReadPlan(ctx context.Context, tx *sql.Tx, test, session string, lock bool) (mcp.PlanState, error) {
	var current *plan.Plan
	var err error
	if lock {
		current, err = s.plans.LockForEditing(ctx, tx, test, session)
	} else {
		current, err = s.plans.ReadForEditing(ctx, tx, test, session)
	}
	if err != nil {
		return mcp.PlanState{}, err
	}
	return mcp.PlanState{
		ID: current.ID, Status: current.Status, Revision: current.Revision, BaseRevision: current.BaseRevision,
		ContextRevision: current.ContextRevision, Stages: current.Stages, ValidationRunID: current.ValidationRunID,
	}, nil
}

func (s mcpPlanStore) ModuleValidationPending(ctx context.Context, q core.QueryDB, test string, revision int) (bool, error) {
	return s.plans.HasPendingModuleValidation(ctx, q, test, revision)
}

func (s mcpPlanStore) ResolveModuleValidation(ctx context.Context, q core.Execer, test string, revision int, run string) error {
	return s.plans.BindModuleValidation(ctx, q, test, revision, run)
}
