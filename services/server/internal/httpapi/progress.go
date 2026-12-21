package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Notifications only wake readers. Never send a listener payload to a browser:
// even the same request UUID can belong to different actors.
type progressHub struct {
	mu       sync.Mutex
	watchers map[string]map[chan struct{}]struct{}
}

func (h *progressHub) watch(topic string) (<-chan struct{}, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.watchers == nil {
		h.watchers = make(map[string]map[chan struct{}]struct{})
	}
	if h.watchers[topic] == nil {
		h.watchers[topic] = make(map[chan struct{}]struct{})
	}
	ch := make(chan struct{}, 1)
	h.watchers[topic][ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.watchers[topic], ch)
		if len(h.watchers[topic]) == 0 {
			delete(h.watchers, topic)
		}
	}
}

func (a *API) NotifyProgress(topic string) {
	h := &a.progress
	h.mu.Lock()
	defer h.mu.Unlock()
	signal := func(key string) {
		for ch := range h.watchers[key] {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	if topic != "" {
		signal(topic)
		return
	}
	for key := range h.watchers {
		signal(key)
	}
}

func (a *API) progressEvent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	kind, id, resource := "receipt", r.PathValue("key"), workspaceByID
	if id == "" {
		kind, id, resource = "workflow", r.PathValue("sessionId"), workspaceByTest
	}
	if err != nil || after < 0 || !core.ValidID(id) {
		a.fail(w, core.ErrInvalid)
		return
	}
	id = strings.ToLower(id)
	// Subscribe before the snapshot to close the read/subscribe race.
	changed, stop := a.progress.watch(kind + "/" + id)
	defer stop()
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	expired := false
	for {
		var sequence int64
		if kind == "receipt" {
			item, e := a.services.Messages.MessageStatus(r.Context(), id, false)
			if e != nil {
				a.fail(w, e)
				return
			}
			sequence = item.Sequence
		} else {
			store, ok := a.services.Plans.(interface {
				WorkflowSequence(context.Context, string, string) (int64, error)
			})
			if !ok {
				a.fail(w, core.ErrNotFound)
				return
			}
			version, e := store.WorkflowSequence(r.Context(), r.PathValue("id"), id)
			if e != nil {
				a.fail(w, e)
				return
			}
			sequence = version
		}
		if sequence > after {
			writeJSON(w, http.StatusOK, map[string]any{"type": kind, "id": id, "sequence": sequence})
			return
		}
		if expired {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-timeout.C:
			expired = true
		}
		// A session or membership may have been revoked while waiting.
		actor, _, ok := a.authenticatePlatform(w, r, false)
		if !ok {
			return
		}
		grant, e := a.scopeWorkspace(r, actor, resource, core.UseTests)
		if e != nil {
			a.failManagement(w, r, actor, e)
			return
		}
		r = r.WithContext(core.WithWorkspaceGrant(core.WithActor(r.Context(), actor), grant))
	}
}
