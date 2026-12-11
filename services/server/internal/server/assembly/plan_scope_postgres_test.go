//go:build integration

package assembly

import (
	"errors"
	"testing"

	plandomain "github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func TestM10PlanPureComputeRequiresScope(t *testing.T) {
	p, ctx, item, editing, reuse := m10PlanFixture(t)
	create := plandomain.PlanStageInput{ID: "double", Title: "Pure computation", Action: "create", Module: &plandomain.PlannedModule{Slug: "pure-double", ModuleKind: "step", Description: "Pure computation only; no browser or network"}, Args: map[string]testcase.StageArgument{}}
	plan, err := p.PlanService.SavePlan(ctx, item.ID, editing.ID, editing.Draft.Revision, 0, []plandomain.PlanStageInput{reuse, create})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	locked, _, _, err := p.PlanService.LockPlan(ctx, tx, plan.ID)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	locked.Status = "running"
	locked.Stages[0].Status = "ready"
	_, dispatchErr := p.PlanService.DispatchModule(ctx, tx, locked, item.WorkspaceID, 1)
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(dispatchErr, workspacedomain.ErrScopeConfirmation) {
		t.Fatal("expected exact scope confirmation rejection")
	}
	stopped, err := p.PlanService.ConfirmPlan(ctx, plan.ID, plan.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Status != "stopped" || stopped.Stages[0].Status != "ready" || stopped.Stages[1].Status != "failed" || stopped.Stages[1].ModuleTestID != "" || stopped.Stages[1].AuthorRunID != nil {
		t.Fatal("unexpected stopped state")
	}
	var count int
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM tests WHERE workspace_id=$1 AND slug='pure-double'`, item.WorkspaceID).Scan(&count); err != nil || count != 0 {
		t.Fatal("candidate escaped rollback")
	}
	if err = p.DB.QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE workspace_id=$1`, item.WorkspaceID).Scan(&count); err != nil || count != 0 {
		t.Fatal("run escaped rollback")
	}
	t.Log("exact dispatch error scope_confirmation_required; stopped Plan, ready reuse, failed create, no candidate or Run")
}
