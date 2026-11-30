package server

import (
	"net/http"
	"net/url"
)

func (a *API) conversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	sessionID := query.Get("editingSessionId")
	if sessionID != "" && !ValidID(sessionID) {
		writeError(w, 400, "invalid_request", "valid editing session ID required")
		return
	}
	view := query.Get("view")
	var store conversationPageStore
	if view != "" {
		store, ok = a.store.(conversationPageStore)
		if !ok {
			a.fail(w, ErrConflict)
			return
		}
	}
	var result any
	var err error
	switch view {
	case "":
		result, err = a.store.Conversation(r.Context(), id, sessionID)
	case "page":
		var page conversationPageQuery
		page, err = parseConversationPageQuery(query)
		if err == nil {
			result, err = store.conversationPage(r.Context(), id, sessionID, page)
		}
	case "script":
		messageID := query.Get("messageId")
		if !ValidID(messageID) {
			a.fail(w, ErrInvalid)
			return
		}
		result, err = store.conversationScript(r.Context(), id, sessionID, messageID)
	default:
		err = ErrInvalid
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func parseConversationPageQuery(query url.Values) (conversationPageQuery, error) {
	if query.Has("before") && query.Has("after") {
		return conversationPageQuery{}, ErrInvalid
	}
	for _, direction := range []string{"before", "after"} {
		if !query.Has(direction) {
			continue
		}
		cursor, err := historySequence(query.Get(direction))
		if err != nil || (direction == "before" && cursor == 0) {
			return conversationPageQuery{}, ErrInvalid
		}
		return conversationPageQuery{direction: direction, cursor: cursor}, nil
	}
	return conversationPageQuery{}, nil
}

func (a *API) versionConversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	versionID := r.PathValue("versionId")
	if !ValidID(versionID) {
		a.fail(w, ErrInvalid)
		return
	}
	var after int64
	if cursor := r.URL.Query().Get("after"); cursor != "" {
		var err error
		after, err = historySequence(cursor)
		if err != nil {
			a.fail(w, err)
			return
		}
	}
	page, err := a.store.VersionConversation(r.Context(), id, versionID, after)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) createAuthor(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		EditingSessionID string `json:"editingSessionId"`
		Content          string `json:"content"`
		Revision         int    `json:"revision"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if err := validateUserMessage(body.Content); err != nil {
		a.fail(w, err)
		return
	}
	if body.Revision < 1 || !ValidID(body.EditingSessionID) {
		writeError(w, http.StatusBadRequest, "invalid_request", "positive revision is required")
		return
	}
	submission, err := a.store.CreateAuthor(r.Context(), id, body.EditingSessionID, body.Content, body.Revision)
	if err != nil {
		a.fail(w, err)
		return
	}
	if submission.SimilarTest != nil {
		writeJSON(w, http.StatusOK, map[string]any{"conversationId": submission.ConversationID, "similarTest": submission.SimilarTest})
		return
	}
	a.engine.Wake()
	writeJSON(w, http.StatusAccepted, submission)
}
