package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

// CorgiAdmin is what the SP6 management routes need from the subproject
// manager. Nil disables corgi-link, register and the 202 on first selection.
type CorgiAdmin interface {
	RecordIntent(ctx context.Context, workspaceID string) (corgi.Link, bool, error)
	ReadLink(ctx context.Context, workspaceID string) (corgi.Link, error)
	Reconcile(ctx context.Context, workspaceID string) (corgi.Link, error)
	Impact(ctx context.Context, sourceID string) ([]string, error)
	Settings(ctx context.Context, sourceID string) (corgi.ParentSettings, error)
	Wake()
}

// CorgiParent runs Validate, Plan and Register against a parent project.
type CorgiParent struct {
	SkillsRoot string
}

// WithCorgi enables the SP6 routes. Call once before Handler.
func (a *API) WithCorgi(admin CorgiAdmin, skillsRoot string) *API {
	a.corgiAdmin, a.corgiSkills = admin, skillsRoot
	return a
}

func (a *API) registerCorgiRoutes(mux *http.ServeMux) {
	if a.corgiAdmin == nil || a.agentAdmin == nil || a.agentAdmin.Admin == nil {
		return
	}
	handle := func(p string, next http.HandlerFunc) { mux.Handle(p, boundedRequest(next)) }
	handle("POST /api/admin/agent-sources/{sourceId}/register", a.siteAPI(manageExecutionNodes, a.corgiRegister))
	handle("GET /api/workspaces/{id}/corgi-link", a.workspaceAPI(workspaceByID, core.UseTests, a.corgiGetLink))
	handle("POST /api/workspaces/{id}/corgi-link/reconcile", a.workspaceAPI(workspaceByID, core.ManageSettings, a.corgiReconcile))
}

type corgiLinkView struct {
	LinkID            string                  `json:"linkId"`
	WorkspaceID       string                  `json:"workspaceId"`
	SourceID          string                  `json:"sourceId"`
	ExternalProjectID string                  `json:"externalProjectId"`
	ProjectID         string                  `json:"projectId,omitempty"`
	Status            string                  `json:"status"`
	Revision          int64                   `json:"revision"`
	LastCheckedAt     *time.Time              `json:"lastCheckedAt,omitempty"`
	Reason            string                  `json:"reason,omitempty"`
	TraceID           string                  `json:"traceId,omitempty"`
	RetryAt           *time.Time              `json:"retryAt,omitempty"`
	Configured        int                     `json:"configured"`
	Available         int                     `json:"available"`
	Total             int                     `json:"total"`
	Requirements      []corgi.RequirementView `json:"requirements"`
}

func toLinkView(l corgi.Link) corgiLinkView {
	reqs := l.Runtime.Requirements
	if reqs == nil {
		reqs = []corgi.RequirementView{}
	}
	return corgiLinkView{
		LinkID: l.LinkID, WorkspaceID: l.WorkspaceID, SourceID: l.SourceID, ExternalProjectID: l.ExternalProjectID,
		ProjectID: l.ProjectID, Status: l.Status, Revision: l.Revision, LastCheckedAt: l.LastCheckedAt,
		Reason: l.Runtime.LastError, TraceID: l.Runtime.TraceID, RetryAt: l.Runtime.RetryAt,
		Configured: l.Runtime.Configured, Available: l.Runtime.Available, Total: l.Runtime.Total, Requirements: reqs,
	}
}

func (a *API) corgiGetLink(w http.ResponseWriter, r *http.Request) {
	_, wsID := a.agentScope(r, false)
	l, err := a.corgiAdmin.ReadLink(r.Context(), wsID)
	if errors.Is(err, core.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"link": nil})
		return
	}
	if err != nil {
		a.failAgent(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"link": toLinkView(l)})
}

func (a *API) corgiReconcile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"requestId"`
	}
	raw, err := readAgentBody(w, r, &body)
	if err != nil || !validRequestID(body.RequestID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	_, wsID := a.agentScope(r, false)
	err = a.replay(w, r, wsID, "corgi-reconcile", "", body.RequestID, raw, func() (int, any, error) {
		l, err := a.corgiAdmin.Reconcile(r.Context(), wsID)
		if errors.Is(err, core.ErrNotFound) {
			return 0, nil, &agentaccess.Error{Code: "not_found", Status: http.StatusNotFound, Reason: "此工作區沒有 Corgi 建立意圖"}
		}
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"link": toLinkView(l)}, nil
	})
	if err != nil {
		a.failAgent(w, err)
	}
}

func (a *API) corgiRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"requestId"`
		Action    string `json:"action"` // validate | plan | register
	}
	raw, err := readAgentBody(w, r, &body)
	if err != nil || !validRequestID(body.RequestID) || (body.Action != "validate" && body.Action != "plan" && body.Action != "register") {
		a.fail(w, core.ErrInvalid)
		return
	}
	src, _, ok := a.agentLoadSource(w, r, true)
	if !ok {
		return
	}
	if src.Kind != agentaccess.KindCorgi {
		a.failAgent(w, &agentaccess.Error{Code: "invalid_request", Status: http.StatusBadRequest, Reason: "僅 Corgi 母案可註冊"})
		return
	}
	err = a.replay(w, r, "", "corgi-register-"+body.Action, src.ID, body.RequestID, raw, func() (int, any, error) {
		s, err := a.corgiAdmin.Settings(r.Context(), src.ID)
		if err != nil {
			return 0, nil, err
		}
		var rep corgi.ParentReport
		switch body.Action {
		case "validate":
			rep = corgi.ValidateParent(a.corgiSkills, s)
		case "plan":
			rep = corgi.PlanParent(r.Context(), a.corgiSkills, s)
		default:
			rep = corgi.RegisterParent(r.Context(), a.corgiSkills, s)
		}
		return http.StatusOK, rep, nil
	})
	if err != nil {
		a.failAgent(w, err)
	}
}

// corgiSourceChangeGuard rejects a change of Gateway, parent or Access Client
// while workspaces are mapped through the source, and lists them.
func (a *API) corgiSourceChangeGuard(ctx context.Context, old agentaccess.Source, next agentaccess.SourceConfig) error {
	if a.corgiAdmin == nil || old.Kind != agentaccess.KindCorgi {
		return nil
	}
	oldExtra, e1 := corgi.ParseParentExtra(old.Config.Extra)
	newExtra, e2 := corgi.ParseParentExtra(next.Extra)
	if e1 != nil || e2 != nil {
		return core.ErrInvalid
	}
	if old.Config.Endpoint == next.Endpoint && oldExtra == newExtra {
		return nil
	}
	ids, err := a.corgiAdmin.Impact(ctx, old.ID)
	if err != nil || len(ids) == 0 {
		return err
	}
	return &agentaccess.Error{Code: "corgi_mapping_impact", Status: http.StatusConflict, Reason: "此變更會影響既有工作區映射，請先處理：" + joinIDs(ids)}
}

func joinIDs(ids []string) string {
	out := ""
	for i, id := range ids {
		if i > 0 {
			out += ", "
		}
		if i == 20 {
			return out + "…"
		}
		out += id
	}
	return out
}
