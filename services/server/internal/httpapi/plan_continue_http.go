package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
)

func (a *API) continuePlanStage(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil || !core.RequiredJSONFields(raw, "planRevision", "sourceRunId", "moduleRevision", "confirmed") {
		a.fail(w, core.ErrInvalid)
		return
	}
	var body plandomain.StageContinueRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.PlanContinue
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	result, err := store.ContinuePlanStage(r.Context(), id, r.PathValue("stageId"), body)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"plan": result})
}
