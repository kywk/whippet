package httpapi

import (
	"context"
	"net/http"
	"net/url"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
)

type runActivityStore interface {
	WorkspaceRunActivity(context.Context, string, []string) ([]run.RunActivityItem, error)
	WorkspaceRunActivitySnapshot(context.Context, string, run.HistoryQuery) (run.RunActivitySnapshot, error)
	WorkspaceRunActivityChanges(context.Context, string, run.ActivityCursor, int) (run.RunActivityChanges, error)
	WorkspaceFormalRuns(context.Context, string, run.HistoryQuery) (run.WorkspaceFormalRunPage, error)
}

func (a *API) runActivity(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	testIDs := query["testId"]
	if err != nil || len(testIDs) > run.MaxRunActivityTestIDs {
		a.fail(w, core.ErrInvalid)
		return
	}
	for _, id := range testIDs {
		if !core.ValidID(id) {
			a.fail(w, core.ErrInvalid)
			return
		}
	}
	store := a.services.RunActivity
	if store == nil {
		a.fail(w, core.ErrConflict)
		return
	}
	ctx := r.Context()
	workspaceID := core.WorkspaceGrantFromContext(ctx).WorkspaceID
	if query.Has("view") {
		if len(query["view"]) != 1 || len(testIDs) > 0 {
			a.fail(w, core.ErrInvalid)
			return
		}
		a.boundedRunActivity(w, r, store, workspaceID, query)
		return
	}
	items, err := store.WorkspaceRunActivity(ctx, workspaceID, testIDs)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) boundedRunActivity(w http.ResponseWriter, r *http.Request, store runActivityStore, workspaceID string, query url.Values) {
	options, err := parseHistoryPageQuery(query)
	if err != nil || query.Get("view") != "changes" && query.Has("cursor") {
		a.fail(w, core.ErrInvalid)
		return
	}
	ctx := r.Context()
	var result any
	switch query.Get("view") {
	case "summary":
		result, err = store.WorkspaceRunActivitySnapshot(ctx, workspaceID, options)
	case "changes":
		cursor, parseErr := run.ParseActivityCursor(query.Get("cursor"), workspaceID)
		if parseErr != nil || len(query["cursor"]) != 1 || options.After != "" {
			a.fail(w, core.ErrInvalid)
			return
		}
		result, err = store.WorkspaceRunActivityChanges(ctx, workspaceID, cursor, options.Limit)
	case "formal":
		result, err = store.WorkspaceFormalRuns(ctx, workspaceID, options)
	default:
		err = core.ErrInvalid
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
