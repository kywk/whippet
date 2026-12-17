package httpapi

import (
	"context"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
)

// DelegatedEvidence reads the formal-evidence state of a validation Run (AA-11). Read only: adopting a result
// and publishing are decided by the Bridge submit path and the human publish transaction, never by this route.
type DelegatedEvidence interface {
	EvidenceView(ctx context.Context, runID string) (run.EvidenceView, error)
}

func (a *API) WithDelegatedEvidence(e DelegatedEvidence) *API {
	a.delegatedEvidence = e
	return a
}

func (a *API) registerDelegatedEvidenceRoutes(mux *http.ServeMux) {
	if a.delegatedEvidence == nil {
		return
	}
	mux.Handle("GET /api/runs/{id}/evidence", boundedRequest(a.workspaceAPI(workspaceByRun, core.UseTests, a.evidenceGet)))
}

func (a *API) evidenceGet(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	view, err := a.delegatedEvidence.EvidenceView(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}
