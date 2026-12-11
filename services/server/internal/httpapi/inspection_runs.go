package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
)

type inspectionService interface {
	ScheduleInspection(context.Context, *run.InspectionSource, run.InspectionRequest) (run.Run, error)
	InspectionRun(context.Context, *run.InspectionSource, string) (run.InspectionResult, error)
	InspectionPage(context.Context, *run.InspectionSource, int64, int) (run.InspectionPage, error)
	AddInspectionLink(context.Context, *run.InspectionSource, run.InspectionLink) (run.InspectionLink, error)
}

func (a *API) inspectionHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 || !strings.HasPrefix(headers[0], "Bearer ") ||
		len(r.Header.Values("X-Whippet-Admin-Token")) != 0 {
		writeError(w, http.StatusUnauthorized, "unauthorized", "inspection bearer token required")
		return
	}
	workspace, runID := r.PathValue("workspaceId"), r.PathValue("runId")
	create := r.Method == http.MethodPost && runID == ""
	source := a.inspections.AuthorizeSource(workspace, strings.TrimPrefix(headers[0], "Bearer "), create)
	if source == nil {
		writeError(w, http.StatusForbidden, "forbidden", "inspection scope denied")
		return
	}
	if runID != "" && !run.ValidInspectionID(runID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	p := a.services.Inspection
	if p == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "inspection store unavailable")
		return
	}
	var result any
	var err error
	status := http.StatusOK
	switch {
	case create:
		var body run.InspectionRequest
		if err = decodeAccessBody(w, r, &body, false); err != nil {
			err = core.ErrInvalid
		} else {
			item, e := p.ScheduleInspection(r.Context(), source, body)
			err = e
			if err == nil {
				if a.engine != nil {
					a.engine.Wake()
				}
				result = map[string]string{"runId": item.ID}
				status = http.StatusAccepted
			}
		}
	case r.Method == http.MethodPost:
		var body struct {
			AttemptID      string `json:"attemptId"`
			ProjectSlug    string `json:"projectSlug"`
			ReportPublicID string `json:"reportPublicId"`
		}
		err = decodeAccessBody(w, r, &body, false)
		if err != nil || !run.ValidInspectionID(body.AttemptID) || !run.ValidInspectionID(body.ReportPublicID) {
			err = core.ErrInvalid
		} else {
			result, err = p.AddInspectionLink(r.Context(), source, run.InspectionLink{WorkspaceID: workspace, RunID: runID, AttemptID: body.AttemptID, ProjectSlug: body.ProjectSlug, ReportPublicID: body.ReportPublicID})
		}
	case runID != "":
		result, err = p.InspectionRun(r.Context(), source, runID)
	default:
		var after int64
		limit := 50
		query := r.URL.Query()
		if raw := query.Get("after"); raw != "" {
			after, err = strconv.ParseInt(raw, 10, 64)
		}
		if err == nil && query.Get("limit") != "" {
			limit, err = strconv.Atoi(query.Get("limit"))
		}
		if err != nil || after < 0 || limit < 1 || limit > 100 {
			err = core.ErrInvalid
		} else {
			result, err = p.InspectionPage(r.Context(), source, after, limit)
		}
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, status, result)
}
