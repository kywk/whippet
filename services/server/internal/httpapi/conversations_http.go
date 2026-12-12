package httpapi

import (
	"net/http"
	"net/url"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
)

func (a *API) conversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	sessionID := query.Get("editingSessionId")
	if sessionID != "" && !core.ValidID(sessionID) {
		writeError(w, 400, "invalid_request", "valid editing session ID required")
		return
	}
	view := query.Get("view")
	var store conversationPageStore
	if view != "" {
		store = a.services.ConversationPages
		if store == nil {
			a.fail(w, core.ErrConflict)
			return
		}
	}
	var result any
	var err error
	switch view {
	case "":
		result, err = a.services.Author.Conversation(r.Context(), id, sessionID)
	case "page":
		var page author.ConversationPageQuery
		page, err = parseConversationPageQuery(query)
		if err == nil {
			result, err = store.ConversationPage(r.Context(), id, sessionID, page)
		}
	case "script":
		messageID := query.Get("messageId")
		if !core.ValidID(messageID) {
			a.fail(w, core.ErrInvalid)
			return
		}
		result, err = store.ConversationScript(r.Context(), id, sessionID, messageID)
	default:
		err = core.ErrInvalid
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	if a.services.Messages != nil && view != "script" {
		switch v := result.(type) {
		case author.Conversation:
			sessionID = v.EditingSessionID
		case author.ConversationPage:
			sessionID = v.EditingSessionID
		}
		latest, e := a.services.Messages.LatestMessage(r.Context(), id, sessionID)
		if e != nil {
			a.fail(w, e)
			return
		}
		switch v := result.(type) {
		case author.Conversation:
			v.MessageRequest = latest
			result = v
		case author.ConversationPage:
			v.MessageRequest = latest
			result = v
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func parseConversationPageQuery(query url.Values) (author.ConversationPageQuery, error) {
	if query.Has("before") && query.Has("after") {
		return author.ConversationPageQuery{}, core.ErrInvalid
	}
	for _, direction := range []string{"before", "after"} {
		if !query.Has(direction) {
			continue
		}
		cursor, err := author.HistorySequence(query.Get(direction))
		if err != nil || (direction == "before" && cursor == 0) {
			return author.ConversationPageQuery{}, core.ErrInvalid
		}
		return author.ConversationPageQuery{Direction: direction, Cursor: cursor}, nil
	}
	return author.ConversationPageQuery{}, nil
}

func (a *API) versionConversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	versionID := r.PathValue("versionId")
	if !core.ValidID(versionID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	var after int64
	if cursor := r.URL.Query().Get("after"); cursor != "" {
		var err error
		after, err = author.HistorySequence(cursor)
		if err != nil {
			a.fail(w, err)
			return
		}
	}
	page, err := a.services.Author.VersionConversation(r.Context(), id, versionID, after)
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
	if err := author.ValidateUserMessage(body.Content); err != nil {
		a.fail(w, err)
		return
	}
	if body.Revision < 1 || !core.ValidID(body.EditingSessionID) {
		writeError(w, http.StatusBadRequest, "invalid_request", "positive revision is required")
		return
	}
	a.acceptMessage(w, r, author.MessageInput{TargetID: id, SessionID: body.EditingSessionID, Content: body.Content, Revision: body.Revision})
}
