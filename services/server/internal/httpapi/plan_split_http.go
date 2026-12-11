package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
	plandomain "github.com/whippet/whippet/services/server/internal/plan"
)

func (a *API) splitPlanStage(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil || !core.RequiredJSONFields(raw, "planRevision", "confirmed", "stages") {
		a.fail(w, core.ErrInvalid)
		return
	}
	var request plandomain.StageSplitRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&request) != nil || d.Decode(new(any)) != io.EOF {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.PlanSplit
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	plan, err := store.SplitPlanStage(r.Context(), id, r.PathValue("stageId"), request)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"plan": plan})
}
