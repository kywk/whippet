package assembly

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/run"
)

type managerRuns interface {
	Acknowledge(context.Context, string, string, string) error
	AddEvent(context.Context, string, string, string, core.Event) error
	Complete(context.Context, string, string, string, run.Result) error
}

type managerPlans interface {
	ProgressWork(context.Context, []string, []string) error
}

type managerWork struct {
	*run.AssignmentService
	managerRuns
	nodes *node.Service
	plans managerPlans
}

func (w managerWork) RegisterManager(ctx context.Context, id string, capacity int) error {
	return w.nodes.RegisterManager(ctx, id, capacity)
}

func (w managerWork) Claim(ctx context.Context, id string, capacity int) (*run.Assignment, error) {
	return node.Claim(ctx, w.nodes, id, capacity, w.ClaimManagedRun)
}

func (w managerWork) ReleaseSlots(ctx context.Context, id string, active []core.ActiveAttempt) error {
	runs, err := w.nodes.ReleaseSlots(ctx, id, active)
	if err != nil {
		return err
	}
	return w.plans.ProgressWork(ctx, runs, nil)
}

func (managerWork) CanDispatch(assignment run.Assignment) bool {
	return run.CanDispatch(assignment)
}
