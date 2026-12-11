package httpapi

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

const (
	defaultHistoryPageSize = 25
	maxHistoryPageSize     = 100
	maxRunSummaryIDs       = 100
)

func historySummaryParams(rawQuery string) (url.Values, error) {
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, core.ErrInvalid
	}
	if !params.Has("view") {
		return nil, nil
	}
	if len(params["view"]) != 1 || params.Get("view") != "summary" {
		return nil, core.ErrInvalid
	}
	return params, nil
}

func parseHistoryPageQuery(params url.Values) (rundomain.HistoryQuery, error) {
	options := rundomain.HistoryQuery{Limit: defaultHistoryPageSize}
	if params.Has("limit") {
		limit, err := strconv.Atoi(params.Get("limit"))
		if err != nil || len(params["limit"]) != 1 || limit < 1 || limit > maxHistoryPageSize {
			return options, core.ErrInvalid
		}
		options.Limit = limit
	}
	if params.Has("after") {
		options.After = params.Get("after")
		if len(params["after"]) != 1 || !core.ValidID(options.After) {
			return options, core.ErrInvalid
		}
	}
	return options, nil
}

func parseRunSummaryQuery(params url.Values) (rundomain.SummaryQuery, error) {
	if params.Has("ids") {
		ids := strings.SplitN(params.Get("ids"), ",", maxRunSummaryIDs+1)
		if len(params["ids"]) != 1 || len(ids) > maxRunSummaryIDs || params.Has("limit") || params.Has("after") || params.Has("active") || params.Has("scope") || params.Has("editingSessionId") {
			return rundomain.SummaryQuery{}, core.ErrInvalid
		}
		for _, id := range ids {
			if !core.ValidID(id) {
				return rundomain.SummaryQuery{}, core.ErrInvalid
			}
		}
		return rundomain.SummaryQuery{HistoryQuery: rundomain.HistoryQuery{Limit: len(ids)}, IDs: ids}, nil
	}
	active := params.Get("active")
	if params.Has("active") && (len(params["active"]) != 1 || active != "true" && active != "false") {
		return rundomain.SummaryQuery{}, core.ErrInvalid
	}
	scope := params.Get("scope")
	if params.Has("scope") && (len(params["scope"]) != 1 || scope != "formal" && scope != "editing") {
		return rundomain.SummaryQuery{}, core.ErrInvalid
	}
	sessionID := params.Get("editingSessionId")
	if params.Has("editingSessionId") && (len(params["editingSessionId"]) != 1 || scope != "editing" || !core.ValidID(sessionID)) {
		return rundomain.SummaryQuery{}, core.ErrInvalid
	}
	page, err := parseHistoryPageQuery(params)
	return rundomain.SummaryQuery{HistoryQuery: page, Active: active == "true", Scope: scope, EditingSessionID: sessionID}, err
}

func (a *API) runs(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	params, err := historySummaryParams(r.URL.RawQuery)
	if err != nil {
		a.fail(w, err)
		return
	}
	if params == nil {
		items, err := a.services.Runs.Runs(r.Context(), id)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	options, err := parseRunSummaryQuery(params)
	if err != nil {
		a.fail(w, err)
		return
	}
	page, err := a.services.Runs.RunSummaries(r.Context(), id, options)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, page)
}

func (a *API) versions(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	params, err := historySummaryParams(r.URL.RawQuery)
	if err != nil {
		a.fail(w, err)
		return
	}
	if params == nil {
		items, err := a.services.Tests.Versions(r.Context(), id)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	options, err := parseHistoryPageQuery(params)
	if err != nil {
		a.fail(w, err)
		return
	}
	page, err := a.services.Tests.VersionSummaries(r.Context(), id, testcase.HistoryQuery{Limit: options.Limit, After: options.After})
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, page)
}

func (a *API) version(w http.ResponseWriter, r *http.Request) {
	id, ok := a.id(w, r)
	if !ok {
		return
	}
	versionID := r.PathValue("versionId")
	if !core.ValidID(versionID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	item, err := a.services.Tests.Version(r.Context(), id, versionID)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, item)
}
