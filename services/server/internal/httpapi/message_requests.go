package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
)

func (a *API) acceptMessage(w http.ResponseWriter, r *http.Request, in author.MessageInput) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !core.ValidID(keys[0]) {
		a.fail(w, core.ErrInvalid)
		return
	}
	item, err := a.services.Messages.AcceptMessage(r.Context(), keys[0], in)
	var limit author.MessageRateLimit
	if errors.As(err, &limit) {
		w.Header().Set("Retry-After", strconv.Itoa(int(limit)))
		writeError(w, 429, "rate_limited", "此 Workspace 暫時受到流量限制，請稍後再試。")
		return
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	workspace := core.WorkspaceGrantFromContext(r.Context()).WorkspaceID
	w.Header().Set("Location", "/api/workspaces/"+workspace+"/message-requests/"+item.RequestID)
	status := 200
	if item.Pending() {
		status = 202
	}
	writeJSON(w, status, item)
}

func (a *API) messageStatus(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if !core.ValidID(key) {
		a.fail(w, core.ErrInvalid)
		return
	}
	cancel := r.Method == http.MethodPost
	item, err := a.services.Messages.MessageStatus(r.Context(), key, cancel)
	if err != nil {
		a.fail(w, err)
		return
	}
	status := 200
	if cancel && item.RunID != nil {
		run, err := a.services.Runs.Run(r.Context(), *item.RunID)
		if err != nil {
			a.fail(w, err)
			return
		}
		if !core.Terminal(run.Status) {
			run, err = a.services.Runs.Cancel(r.Context(), *item.RunID)
			if err != nil {
				a.fail(w, err)
				return
			}
			if core.Terminal(run.Status) {
				a.engine.EndLiveRun(run.ID)
			}
			a.engine.Wake()
			status = 202
		}
	}
	writeJSON(w, status, item)
}
