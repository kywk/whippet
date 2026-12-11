package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	nodedomain "github.com/whippet/whippet/services/server/internal/node"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type authorContinuationStore interface {
	ContinueAuthor(context.Context, string, string, int) (author.AuthorSubmission[rundomain.Run], error)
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
	if !core.ValidID(body.EditingSessionID) || body.Revision < 1 {
		a.fail(w, core.ErrInvalid)
		return
	}
	store := a.services.AuthorContinuation
	if store == nil {
		a.fail(w, core.ErrConflict)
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
	p := a.services.AuthorRuntime
	if p == nil {
		a.fail(w, core.ErrConflict)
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
		author.RuntimeSelection
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || core.StrictJSONNoDuplicates(raw) != nil || !core.RequiredJSONFields(raw, "revision", "profileId", "skillProfiles") {
		a.fail(w, core.ErrInvalid)
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF {
		a.fail(w, core.ErrInvalid)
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
	result, err := a.services.Author.DecideSimilarTest(r.Context(), testID, r.PathValue("sessionId"), body.ID, body.Revision, body.Choice)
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
	HarnessHistory(context.Context, string, string, string, author.HarnessToolRequest, *toolregistry.ToolRegistry) (author.HistoryPage, error)
}

func (a *API) harnessTool(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		writeError(w, 400, "protected_transport_required", "Manager tools require TLS")
		return
	}
	run, attempt := r.PathValue("id"), r.PathValue("attemptId")
	if !core.ValidID(run) || !core.ValidID(attempt) {
		a.fail(w, core.ErrInvalid)
		return
	}
	registry, err := toolregistry.Load()
	if err != nil {
		a.fail(w, author.ErrHistoryUnavailable)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, author.MaxHarnessFrameBytes))
	if err != nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	request, tool, err := author.DecodeHarnessRequest(data, registry)
	if err != nil {
		a.fail(w, err)
		return
	}
	node := nodedomain.PrincipalFromContext(r.Context())
	manager, epoch, ready := a.engine.ReadyManager(node.ID)
	if !ready {
		a.fail(w, author.ErrHistoryUnavailable)
		return
	}
	store := a.services.Harness
	if store == nil {
		a.fail(w, author.ErrHistoryUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(tool.Limits.TimeoutMS)*time.Millisecond)
	defer cancel()
	var page any
	if request.Name == "read_conversation_history" {
		page, err = store.HarnessHistory(ctx, manager, run, attempt, request, registry)
	} else {
		platform := a.services.HarnessPlatform
		if platform == nil {
			a.fail(w, author.ErrHistoryUnavailable)
			return
		}
		page, err = platform.HarnessPlatform(ctx, manager, run, attempt, request, registry, func() bool {
			m, e, ready := a.engine.ReadyManager(node.ID)
			return ready && m == manager && e == epoch
		})
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	current, currentEpoch, ready := a.engine.ReadyManager(node.ID)
	if !ready || current != manager || currentEpoch != epoch {
		a.fail(w, author.ErrHistoryUnavailable)
		return
	}
	result, err := json.Marshal(page)
	if err != nil || len(result) > tool.Limits.MaxOutputBytes {
		a.fail(w, author.ErrHistoryUnavailable)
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
	ConversationPage(context.Context, string, string, author.ConversationPageQuery) (author.ConversationPage, error)
	ConversationScript(context.Context, string, string, string) (author.ConversationScript, error)
}
