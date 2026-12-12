package httpapi

import (
	"context"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/plan"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"net/http"
)

type workflowStore interface {
	EditingWorkflow(context.Context, string, string) (*testcase.EditingSession, *plan.Workflow, error)
	Revalidate(context.Context, string, string, string, plan.Revalidation) (run.Run, error)
}

func (a *API) revalidate(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	store, ok := a.services.Plans.(workflowStore)
	if !ok {
		a.fail(w, core.ErrConflict)
		return
	}
	var body plan.Revalidation
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if len(r.Header.Values("Idempotency-Key")) != 1 {
		a.fail(w, core.ErrInvalid)
		return
	}
	result, err := store.Revalidate(r.Context(), id, r.PathValue("stageId"), r.Header.Get("Idempotency-Key"), body)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, http.StatusAccepted, map[string]any{"run": result})
}
