package httpapi

import (
	"context"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
)

type stageRetryStore interface {
	StageRetry(context.Context, string, string) (plandomain.StageRetry, error)
	RetryPlanStage(context.Context, string, string, plandomain.StageRetryRequest) (*plandomain.Plan, error)
}

func (a *API) stageRetry(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	store := a.services.PlanRetry
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	stage := r.PathValue("stageId")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		result, err := store.StageRetry(r.Context(), id, stage)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"retry": result})
		return
	}
	var body struct {
		PlanRevision          *int    `json:"planRevision"`
		ModuleRevision        *int    `json:"moduleRevision"`
		ModuleContextRevision *int64  `json:"moduleContextRevision"`
		Confirmed             *bool   `json:"confirmed"`
		Content               *string `json:"content"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if body.PlanRevision == nil || body.ModuleRevision == nil || body.ModuleContextRevision == nil || body.Confirmed == nil || body.Content == nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	result, err := store.RetryPlanStage(r.Context(), id, stage, plandomain.StageRetryRequest{PlanRevision: *body.PlanRevision, ModuleRevision: *body.ModuleRevision, ModuleContextRevision: *body.ModuleContextRevision, Confirmed: *body.Confirmed, Content: *body.Content})
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"plan": result})
}
