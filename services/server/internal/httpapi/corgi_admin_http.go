package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/notice"
)

// CorgiAdmin is what the Corgi v2 management routes need from the subproject
// manager. Nil disables corgi-link, diagnostics and the 202 on first selection.
type CorgiAdmin interface {
	RecordIntent(ctx context.Context, workspaceID string) (corgi.Link, bool, error)
	ReadLink(ctx context.Context, workspaceID string) (corgi.Link, error)
	Archive(ctx context.Context, workspaceID, projectID, reason string) (corgi.Link, error)
	Reconcile(ctx context.Context, workspaceID string) (corgi.Link, error)
	Impact(ctx context.Context, sourceID string) ([]string, error)
	Settings(ctx context.Context, sourceID string) (corgi.ParentSettings, error)
	Wake()
}

// WithCorgi enables the Corgi v2 routes. Call once before Handler.
func (a *API) WithCorgi(admin CorgiAdmin) *API {
	a.corgiAdmin = admin
	return a
}

func (a *API) registerCorgiRoutes(mux *http.ServeMux) {
	if a.corgiAdmin == nil || a.agentAdmin == nil || a.agentAdmin.Admin == nil {
		return
	}
	handle := func(p string, next http.HandlerFunc) { mux.Handle(p, boundedRequest(next)) }
	handle("POST /api/admin/agent-sources/{sourceId}/diagnose", a.siteAPI(manageExecutionNodes, a.corgiDiagnose))
	handle("GET /api/workspaces/{id}/corgi-link", a.workspaceAPI(workspaceByID, core.UseTests, a.corgiGetLink))
	handle("POST /api/workspaces/{id}/corgi-link/archive", a.workspaceAPI(workspaceByID, core.ManageSettings, a.corgiArchive))
	handle("POST /api/workspaces/{id}/corgi-link/reconcile", a.workspaceAPI(workspaceByID, core.ManageSettings, a.corgiReconcile))
}

type corgiLinkView struct {
	LinkID            string            `json:"linkId"`
	WorkspaceID       string            `json:"workspaceId"`
	SourceID          string            `json:"sourceId"`
	ExternalProjectID string            `json:"externalProjectId"`
	ProjectID         string            `json:"projectId,omitempty"`
	Status            string            `json:"status"`
	Revision          int64             `json:"revision"`
	LastCheckedAt     *time.Time        `json:"lastCheckedAt,omitempty"`
	Reason            string            `json:"reason,omitempty"`
	TraceID           string            `json:"traceId,omitempty"`
	RetryAt           *time.Time        `json:"retryAt,omitempty"`
	Available         int               `json:"available"`
	Total             int               `json:"total"`
	Aliases           []corgi.AliasView `json:"aliases"`
}

func toLinkView(l corgi.Link) corgiLinkView {
	aliases := l.Runtime.Aliases
	if aliases == nil {
		aliases = []corgi.AliasView{}
	}
	return corgiLinkView{
		LinkID: l.LinkID, WorkspaceID: l.WorkspaceID, SourceID: l.SourceID, ExternalProjectID: l.ExternalProjectID,
		ProjectID: l.ProjectID, Status: l.Status, Revision: l.Revision, LastCheckedAt: l.LastCheckedAt,
		Reason: l.Runtime.LastError, TraceID: l.Runtime.TraceID, RetryAt: l.Runtime.RetryAt,
		Available: l.Runtime.Available, Total: l.Runtime.Total, Aliases: aliases,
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
			return 0, nil, agentaccess.Noticed(http.StatusNotFound, "not_found", notice.CorgiIntentMissing.Text())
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

func (a *API) corgiArchive(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"requestId"`
		ProjectID string `json:"projectId"`
		Reason    string `json:"reason"`
	}
	raw, err := readAgentBody(w, r, &body)
	if err != nil || !validRequestID(body.RequestID) || body.ProjectID == "" || strings.TrimSpace(body.Reason) == "" {
		a.fail(w, core.ErrInvalid)
		return
	}
	_, ws := a.agentScope(r, false)
	err = a.replay(w, r, ws, "corgi-archive", body.ProjectID, body.RequestID, raw, func() (int, any, error) {
		l, err := a.corgiAdmin.Archive(r.Context(), ws, body.ProjectID, body.Reason)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]any{"link": toLinkView(l)}, nil
	})
	if err != nil {
		a.failAgent(w, err)
	}
}

func (a *API) corgiDiagnose(w http.ResponseWriter, r *http.Request) {
	src, _, ok := a.agentLoadSource(w, r, true)
	if !ok {
		return
	}
	if src.Kind != agentaccess.KindCorgi {
		a.failAgent(w, agentaccess.Noticed(http.StatusBadRequest, "invalid_request", notice.CorgiParentOnly.Text()))
		return
	}
	s, err := a.corgiAdmin.Settings(r.Context(), src.ID)
	if err != nil {
		a.failAgent(w, err)
		return
	}
	writeJSON(w, http.StatusOK, corgi.DiagnoseParent(r.Context(), s))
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
	return agentaccess.Noticed(http.StatusConflict, "corgi_mapping_impact", notice.CorgiMappingImpact.Text("workspaces", joinIDs(ids)))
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
