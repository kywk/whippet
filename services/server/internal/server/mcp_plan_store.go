package server

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/mcp"
)

// mcpPlanStore serves MCP transactions while Plan still lives in server.
type mcpPlanStore struct{}

func (mcpPlanStore) ReadPlan(ctx context.Context, tx *sql.Tx, test, session string, lock bool) (mcp.PlanState, error) {
	query := `SELECT ` + planColumns + ` FROM plans WHERE test_id=$1 AND editing_session_id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	plan, err := scanPlan(tx.QueryRowContext(ctx, query, test, session))
	if err != nil {
		return mcp.PlanState{}, err
	}
	return mcp.PlanState{
		ID: plan.ID, Status: plan.Status, Revision: plan.Revision, BaseRevision: plan.BaseRevision,
		ContextRevision: plan.ContextRevision, Stages: plan.Stages, ValidationRunID: plan.ValidationRunID,
	}, nil
}

func (mcpPlanStore) ModuleValidationPending(ctx context.Context, q core.QueryDB, test string, revision int) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM module_validation_requests q JOIN runs r ON r.id=q.source_run_id WHERE q.test_id=$1 AND q.revision=$2 AND NOT q.resolved AND NOT r.slot_released)`, test, revision).Scan(&pending)
	return pending, err
}

func (mcpPlanStore) ResolveModuleValidation(ctx context.Context, q core.Execer, test string, revision int, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE module_validation_requests SET resolved=true,validation_run_id=$3 WHERE test_id=$1 AND revision=$2 AND NOT resolved`, test, revision, run)
	return err
}
