package httpapi

import (
	"net/http"

	"github.com/whippet/whippet/services/server/internal/core"
)

func (a *API) editingSession(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	sessionID := r.PathValue("sessionId")
	if sessionID != "" && !core.ValidID(sessionID) {
		writeError(w, 400, "invalid_request", "valid editing session ID required")
		return
	}
	if store, ok := a.services.Plans.(workflowStore); ok {
		session, workflow, err := store.EditingWorkflow(r.Context(), id, sessionID)
		if err != nil {
			a.fail(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"session": session, "workflow": workflow})
		return
	}
	session, err := a.services.Tests.EditingSession(r.Context(), id, sessionID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"session": session})
}
func (a *API) startEditing(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct{}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	session, created, err := a.services.Tests.StartEditingSession(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"session": session})
}
func (a *API) discardEditing(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	sessionID := r.PathValue("sessionId")
	var body struct {
		Revision  int  `json:"revision"`
		Confirmed bool `json:"confirmed"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if !core.ValidID(sessionID) || body.Revision < 1 || !body.Confirmed {
		writeError(w, 400, "invalid_request", "session, positive revision and confirmed:true are required")
		return
	}
	session, err := a.services.Tests.DiscardEditingSession(r.Context(), id, sessionID, body.Revision)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	status := http.StatusOK
	if session.Status == "discarding" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, map[string]any{"session": session})
}

func (a *API) replaceDraftWithNewTest(w http.ResponseWriter, r *http.Request) {
	testID, ok := a.id(w, r)
	if !ok {
		return
	}
	sessionID := r.PathValue("sessionId")
	var body struct {
		Revision  int    `json:"revision"`
		ReplyID   string `json:"replyId"`
		Confirmed bool   `json:"confirmed"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if !core.ValidID(sessionID) || !core.ValidID(body.ReplyID) || body.Revision < 1 || !body.Confirmed {
		writeError(w, 400, "invalid_request", "session, reply, positive revision and confirmed:true are required")
		return
	}
	result, err := a.services.Tests.ReplaceDraftWithNewTest(r.Context(), testID, sessionID, body.Revision, body.ReplyID)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, 200, result)
}

func (a *API) createSummary(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		EditingSessionID string `json:"editingSessionId"`
		Revision         int    `json:"revision"`
		ValidationRunID  string `json:"validationRunId"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if !core.ValidID(body.EditingSessionID) || !core.ValidID(body.ValidationRunID) || body.Revision < 1 {
		writeError(w, 400, "invalid_request", "session, revision and validation run are required")
		return
	}
	run, err := a.services.Author.CreateSummary(r.Context(), id, body.EditingSessionID, body.Revision, body.ValidationRunID)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	status := http.StatusAccepted
	if run.Status == "succeeded" {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"run": run})
}
