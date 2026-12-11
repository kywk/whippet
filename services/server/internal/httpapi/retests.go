package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
)

type retestService interface {
	ScheduleRetest(context.Context, *run.InspectionSource, run.RetestRequest) (run.Run, error)
	DeploymentRetest(context.Context, *run.InspectionSource, string) (run.RetestResult, error)
}

func (a *API) retestHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	values := r.Header.Values("Authorization")
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") || len(r.Header.Values("X-Whippet-Admin-Token")) != 0 {
		writeError(w, http.StatusUnauthorized, "unauthorized", "retest bearer token required")
		return
	}
	schedule := r.Method == http.MethodPost
	source := a.inspections.AuthorizeSource(r.PathValue("workspaceId"), strings.TrimPrefix(values[0], "Bearer "), schedule)
	if source == nil || source.DeploymentProofPath == "" {
		writeError(w, http.StatusForbidden, "forbidden", "retest scope denied")
		return
	}
	p := a.services.Retests
	if p == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "retest store unavailable")
		return
	}
	if !schedule {
		runID := r.PathValue("runId")
		if !run.ValidInspectionID(runID) {
			a.fail(w, core.ErrInvalid)
			return
		}
		result, err := p.DeploymentRetest(r.Context(), source, runID)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	var body run.RetestRequest
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if decodeBody(w, r, &body) != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	item, err := p.ScheduleRetest(r.Context(), source, body)
	if err != nil {
		a.fail(w, err)
		return
	}
	if a.engine != nil {
		a.engine.Wake()
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"runId": item.ID})
}
