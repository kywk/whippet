package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type authorContinuationStore interface {
	ContinueAuthor(context.Context, string, string, int) (AuthorSubmission, error)
}

func (a *API) continueAuthor(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		EditingSessionID string `json:"editingSessionId"`
		Revision         int    `json:"revision"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	if !ValidID(body.EditingSessionID) || body.Revision < 1 {
		a.fail(w, ErrInvalid)
		return
	}
	store, ok := a.store.(authorContinuationStore)
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	submission, err := store.ContinueAuthor(r.Context(), id, body.EditingSessionID, body.Revision)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.engine.Wake()
	writeJSON(w, http.StatusAccepted, submission)
}

func (a *API) agentRuntime(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	p, ok := a.store.(interface {
		AgentRuntime(context.Context, string) (any, error)
		SetAgentRuntime(context.Context, string, int, RuntimeSelection) (any, error)
	})
	if !ok {
		a.fail(w, ErrConflict)
		return
	}
	if r.Method == http.MethodGet {
		item, err := p.AgentRuntime(r.Context(), id)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, 200, item)
		return
	}
	var body struct {
		Revision int `json:"revision"`
		RuntimeSelection
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || strictJSONNoDuplicates(raw) != nil || !requiredJSONFields(raw, "revision", "profileId", "skillProfiles") {
		a.fail(w, ErrInvalid)
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF {
		a.fail(w, ErrInvalid)
		return
	}
	item, err := p.SetAgentRuntime(r.Context(), id, body.Revision, body.RuntimeSelection)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, item)
}

func (a *API) decideSimilarTest(w http.ResponseWriter, r *http.Request) {
	testID, ok := a.id(w, r)
	if !ok {
		return
	}
	var body struct {
		ID       string `json:"id"`
		Revision int    `json:"revision"`
		Choice   string `json:"choice"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		a.fail(w, err)
		return
	}
	result, err := a.store.DecideSimilarTest(r.Context(), testID, r.PathValue("sessionId"), body.ID, body.Revision, body.Choice)
	if err != nil {
		a.fail(w, err)
		return
	}
	if result.Run != nil {
		a.engine.Wake()
		writeJSON(w, http.StatusAccepted, result)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type harnessStore interface {
	HarnessHistory(context.Context, string, string, string, HarnessToolRequest, *ToolRegistry) (HistoryPage, error)
}

func (a *API) harnessTool(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		writeError(w, 400, "protected_transport_required", "Manager tools require TLS")
		return
	}
	run, attempt := r.PathValue("id"), r.PathValue("attemptId")
	if !ValidID(run) || !ValidID(attempt) {
		a.fail(w, ErrInvalid)
		return
	}
	registry, err := loadToolRegistry()
	if err != nil {
		a.fail(w, ErrHistoryUnavailable)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHarnessFrameBytes))
	if err != nil {
		a.fail(w, ErrInvalid)
		return
	}
	request, tool, err := decodeHarnessRequest(data, registry)
	if err != nil {
		a.fail(w, err)
		return
	}
	node := nodeFromContext(r.Context())
	manager, epoch, ready := a.engine.credentialManager(node.ID)
	if !ready {
		a.fail(w, ErrHistoryUnavailable)
		return
	}
	store, ok := a.store.(harnessStore)
	if !ok {
		a.fail(w, ErrHistoryUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(tool.Limits.TimeoutMS)*time.Millisecond)
	defer cancel()
	var page any
	if request.Name == "read_conversation_history" {
		page, err = store.HarnessHistory(ctx, manager, run, attempt, request, registry)
	} else {
		platform, ok := a.store.(interface {
			HarnessPlatform(context.Context, string, string, string, HarnessToolRequest, *ToolRegistry, func() bool) (any, error)
		})
		if !ok {
			a.fail(w, ErrHistoryUnavailable)
			return
		}
		page, err = platform.HarnessPlatform(ctx, manager, run, attempt, request, registry, func() bool {
			m, e, ready := a.engine.credentialManager(node.ID)
			return ready && m == manager && e == epoch
		})
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	current, currentEpoch, ready := a.engine.credentialManager(node.ID)
	if !ready || current != manager || currentEpoch != epoch {
		a.fail(w, ErrHistoryUnavailable)
		return
	}
	result, err := json.Marshal(page)
	if err != nil || len(result) > tool.Limits.MaxOutputBytes {
		a.fail(w, ErrHistoryUnavailable)
		return
	}
	if request.Name == "request_custom_report_preview" {
		a.engine.Wake()
	}
	writeJSON(w, 200, struct {
		RunID     string `json:"runId"`
		AttemptID string `json:"attemptId"`
		CallID    string `json:"callId"`
		Result    any    `json:"result"`
	}{run, attempt, request.CallID, page})
}

type conversationPageStore interface {
	ConversationPage(context.Context, string, string, conversationPageQuery) (ConversationPage, error)
	ConversationScript(context.Context, string, string, string) (ConversationScript, error)
}
