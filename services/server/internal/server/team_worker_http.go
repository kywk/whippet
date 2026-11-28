package server

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

const teamWorkerPath = "/api/admin/ai/team/workers"
const teamWorkerDetail = teamWorkerPath + "/{workerId}"

func (a *API) registerTeamDispatchRoutes(handle func(string, siteAIAPIHandler)) {
	handle("GET "+teamNodePath, a.teamNodesHTTP)
	handle("POST "+teamNodePath, a.teamNodesHTTP)
	handle("GET "+teamNodeDetail, a.teamNodeHTTP)
	handle("POST "+teamNodeDetail+"/access", a.teamNodeAccessHTTP)
	handle("DELETE "+teamNodeDetail+"/access", a.teamNodeAccessHTTP)
	handle("GET "+teamWorkerPath, a.teamWorkersHTTP)
	handle("POST "+teamWorkerPath, a.teamWorkersHTTP)
	handle("GET "+teamWorkerDetail, a.teamWorkerHTTP)
	handle("POST "+teamWorkerDetail+"/access", a.teamWorkerAccessHTTP)
	handle("DELETE "+teamWorkerDetail+"/access", a.teamWorkerAccessHTTP)
	handle("PUT "+teamWorkerDetail+"/assignment", a.teamWorkerAssignmentHTTP)
	handle("GET /api/admin/ai/team/workspaces/{workspaceId}/routing", a.teamRoutingHTTP)
	handle("PUT /api/admin/ai/team/workspaces/{workspaceId}/routing", a.teamRoutingHTTP)
}

func (p *Postgres) listTeamWorkers(ctx context.Context, q queryDB, workspace, supervisor, after string, limit int, admin bool) (siteAIPage[teamWorker], error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM team_workers WHERE ($1='' OR workspace_id=NULLIF($1,'')::uuid)
 AND ($2='' OR supervisor_id=NULLIF($2,'')::uuid) AND ($3='' OR id>NULLIF($3,'')::uuid) ORDER BY id LIMIT $4`,
		workspace, supervisor, after, limit+1)
	if err != nil {
		return siteAIPage[teamWorker]{}, err
	}
	ids, err := scanTeamIDs(rows)
	if err != nil {
		return siteAIPage[teamWorker]{}, err
	}
	page := paginateSiteAI(ids, limit, func(id string) string { return id })
	items := make([]teamWorker, 0, len(page.Items))
	for _, id := range page.Items {
		w, err := readTeamWorker(ctx, q, id, false)
		if err == nil {
			w, err = p.teamWorkerView(ctx, q, w, admin)
		}
		if err != nil {
			return siteAIPage[teamWorker]{}, err
		}
		items = append(items, w)
	}
	return siteAIPage[teamWorker]{Items: items, NextAfter: page.NextAfter}, nil
}

func (a *API) teamWorkersHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	if r.Method == http.MethodPost {
		w.Header().Set("Cache-Control", "no-store")
		if !protectedCredentialTransport(r) {
			a.fail(w, errSiteAITransport)
			return
		}
		if a.adminToken == "" {
			a.fail(w, errSiteAIDisabled)
			return
		}
		var request teamWorkerEnrollRequest
		if err := readTeamBody(w, r, &request, nil, "workspaceId", "name", "requestId"); err != nil {
			a.fail(w, err)
			return
		}
		item, access, err := p.enrollTeamWorker(r.Context(), actor, request)
		if err != nil {
			a.fail(w, err)
		} else if access.Token == "" {
			writeJSON(w, 200, map[string]any{"worker": item})
		} else {
			access.URL = a.teamMCPURL(r)
			writeJSON(w, 201, map[string]any{"worker": item, "access": access})
		}
		return
	}
	after, limit, err := siteAIPageQuery(r, "workspaceId", "supervisorId")
	workspace, supervisor := r.URL.Query().Get("workspaceId"), r.URL.Query().Get("supervisorId")
	if err != nil || !validTeamQueryID(r, "workspaceId", workspace) || !validTeamQueryID(r, "supervisorId", supervisor) || !validTeamQueryID(r, "after", after) {
		a.fail(w, ErrInvalid)
		return
	}
	tx, err := p.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		a.fail(w, err)
		return
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(r.Context(), tx, actor); err != nil {
		a.fail(w, err)
		return
	}
	items, err := p.listTeamWorkers(r.Context(), tx, workspace, supervisor, after, limit, true)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func validTeamQueryID(r *http.Request, name, value string) bool {
	return !r.URL.Query().Has(name) || ValidID(value)
}

func (a *API) teamWorkerHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	id := strings.ToLower(r.PathValue("workerId"))
	if !ValidID(id) {
		a.fail(w, ErrInvalid)
		return
	}
	tx, err := p.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		a.fail(w, err)
		return
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(r.Context(), tx, actor); err != nil {
		a.fail(w, err)
		return
	}
	item, err := readTeamWorker(r.Context(), tx, id, false)
	if err == nil {
		item, err = p.teamWorkerView(r.Context(), tx, item, true)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, item)
}

func (p *Postgres) changeTeamWorkerAccess(ctx context.Context, actor platformActor, id string, request teamAccessRequest, deleting bool) (teamSupervisorAccess, error) {
	if !ValidID(id) || (request.Expected != nil && !ValidID(*request.Expected)) ||
		(deleting && request.Expected == nil) || (!deleting && !ValidID(request.RequestID)) {
		return teamSupervisorAccess{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisorAccess{}, err
	}
	w, err := readTeamWorker(ctx, tx, id, false)
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	status, err := lockWorkspaceWorkStatus(ctx, tx, w.WorkspaceID)
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	if !deleting && status.workError() != nil {
		return teamSupervisorAccess{}, status.workError()
	}
	w, err = readTeamWorker(ctx, tx, id, true)
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	if w.Origin.Kind != "external" {
		return teamSupervisorAccess{}, errSiteAIAction
	}
	var active *string
	if w.tokenID != nil {
		if err = tx.QueryRowContext(ctx, `SELECT CASE WHEN revoked_at IS NULL THEN id END FROM agent_tokens WHERE id=$1 FOR UPDATE`, *w.tokenID).Scan(&active); err != nil {
			return teamSupervisorAccess{}, dbError(err)
		}
	}
	if deleting {
		if !sameTeamToken(w.tokenID, request.Expected) {
			return teamSupervisorAccess{}, errSiteAIStale
		}
		if active != nil {
			if err = revokeTeamWorkerToken(ctx, tx, p, w); err != nil {
				return teamSupervisorAccess{}, err
			}
			if err = recordSiteAIAction(ctx, tx, actor, "revoke_access", "worker", w.ID, &w.WorkspaceID, nil); err != nil {
				return teamSupervisorAccess{}, err
			}
		}
		return teamSupervisorAccess{}, tx.Commit()
	}
	request.RequestID = strings.ToLower(request.RequestID)
	receipt := adminTeamRequest(actor, w.WorkspaceID, "issue_worker_access", request.RequestID)
	prior, digest, err := receipt.lookup(ctx, tx, []string{w.ID, strings.ToLower(stringValue(request.Expected))})
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	if prior != "" {
		return teamSupervisorAccess{TokenID: prior}, tx.Commit()
	}
	if !sameTeamToken(active, request.Expected) {
		return teamSupervisorAccess{}, errSiteAIStale
	}
	if err = revokeTeamWorkerToken(ctx, tx, p, w); err != nil {
		return teamSupervisorAccess{}, err
	}
	access, err := issueTeamWorkerToken(ctx, tx, w)
	if err == nil {
		err = receipt.save(ctx, tx, digest, access.TokenID)
	}
	if err == nil {
		err = recordSiteAIAction(ctx, tx, actor, "issue_access", "worker", w.ID, &w.WorkspaceID, &request.RequestID)
	}
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	return access, tx.Commit()
}

func (a *API) teamWorkerAccessHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	w.Header().Set("Cache-Control", "no-store")
	if !protectedCredentialTransport(r) {
		a.fail(w, errSiteAITransport)
		return
	}
	request, err := readTeamAccessRequest(w, r)
	if err != nil {
		a.fail(w, err)
		return
	}
	access, err := p.changeTeamWorkerAccess(r.Context(), actor, strings.ToLower(r.PathValue("workerId")), request, r.Method == http.MethodDelete)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.wakeSiteAI(r)
	a.writeTeamAccess(w, r, access, a.teamMCPURL(r))
}

func (a *API) teamWorkerAssignmentHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	var request struct {
		Expected     int     `json:"expectedAssignmentVersion"`
		SupervisorID *string `json:"supervisorId"`
	}
	if err := readTeamBody(w, r, &request, []string{"supervisorId"}, "expectedAssignmentVersion", "supervisorId"); err != nil {
		a.fail(w, err)
		return
	}
	item, err := p.assignTeamWorker(r.Context(), actor, strings.ToLower(r.PathValue("workerId")), request.Expected, request.SupervisorID)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, item)
}
