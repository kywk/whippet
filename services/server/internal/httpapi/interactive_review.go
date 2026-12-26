package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/interactive"
)

func (a *API) interactiveReview(w http.ResponseWriter, r *http.Request) {
	id, session := r.PathValue("reviewId"), r.URL.Query().Get("editingSessionId")
	if (id == "" && !core.ValidID(session)) || (id != "" && (!core.ValidID(id) || session != "")) {
		a.fail(w, core.ErrInvalid)
		return
	}
	var body struct {
		Choice string `json:"choice"`
	}
	if r.Method == http.MethodPost {
		if decodeBody(w, r, &body) != nil || (body.Choice != "reuse" && body.Choice != "continue") {
			a.fail(w, core.ErrInvalid)
			return
		}
	}
	out, err := a.Reviews.Web(r.Context(), r.PathValue("id"), id, session, body.Choice)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
}

func (a *API) interactiveExecution(w http.ResponseWriter, r *http.Request) {
	var out map[string]any
	var err error
	id := r.PathValue("id")
	var raw []byte
	if r.Method == http.MethodPost {
		raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil || !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil {
			a.fail(w, core.ErrInvalid)
			return
		}
	}
	if rid := r.PathValue("reviewId"); rid != "" {
		var body interactive.ReviewAction
		keys := []string{"action", "planId", "revision", "contextRevision", "planRevision"}
		if json.Unmarshal(raw, &body) != nil {
			a.fail(w, core.ErrInvalid)
			return
		}
		if body.Action == "approve_validation" {
			keys = append(keys, "candidateId")
		}
		if !core.RequiredJSONFields(raw, keys...) {
			a.fail(w, core.ErrInvalid)
			return
		}
		out, err = a.Reviews.Act(r.Context(), id, rid, body)
	} else {
		var body *interactive.RunApproval
		if r.Method == "POST" {
			body = new(interactive.RunApproval)
			if !core.RequiredJSONFields(raw, "profileId", "testId", "versionId") || json.Unmarshal(raw, body) != nil {
				a.fail(w, core.ErrInvalid)
				return
			}
		}
		out, err = a.Reviews.Approvals(r.Context(), id, body)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
}
