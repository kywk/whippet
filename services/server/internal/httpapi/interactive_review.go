package httpapi

import (
	"github.com/whippet/whippet/services/server/internal/core"
	"net/http"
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
