package httpapi

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type workflowStore interface {
	EditingWorkflow(context.Context, string, string) (*testcase.EditingSession, *plan.Workflow, error)
}
