package server

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

const teamWorkerPath = "/api/admin/ai/team/workers"
const teamWorkerDetail = teamWorkerPath + "/{workerId}"

func (a *API) registerTeamDispatchRoutes(handle func(string, managementAPIHandler)) {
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
	handle("POST "+teamWorkerDetail+"/actions/set_accepting", a.teamWorkerAcceptingHTTP)
	handle("POST "+teamWorkerDetail+"/actions/cancel", a.teamWorkerCancelHTTP)
	handle("POST "+teamWorkerDetail+"/actions/stop", a.teamWorkerStopHTTP)
	handle("GET /api/admin/ai/team/workspaces/{workspaceId}/routing", a.teamRoutingHTTP)
	handle("PUT /api/admin/ai/team/workspaces/{workspaceId}/routing", a.teamRoutingHTTP)
}

func (p *Postgres) listTeamWorkers(ctx context.Context, q queryDB, workspace, supervisor, after string, limit int, admin bool, operations ...string) (managementPage[teamWorker], error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM team_workers WHERE ($1='' OR workspace_id=NULLIF($1,'')::uuid)
 AND ($2='' OR supervisor_id=NULLIF($2,'')::uuid) AND ($3='' OR id>NULLIF($3,'')::uuid) ORDER BY id LIMIT $4`,
		workspace, supervisor, after, limit+1)
	if err != nil {
		return managementPage[teamWorker]{}, err
	}
	ids, err := scanTeamIDs(rows)
	if err != nil {
		return managementPage[teamWorker]{}, err
	}
	page := paginateManagement(ids, limit, func(id string) string { return id })
	items := make([]teamWorker, 0, len(page.Items))
	for _, id := range page.Items {
		w, err := readTeamWorker(ctx, q, id, false)
		if err == nil {
			w.controlOperations = operations
			w, err = p.teamWorkerView(ctx, q, w, admin)
		}
		if err != nil {
			return managementPage[teamWorker]{}, err
		}
		items = append(items, w)
	}
	return managementPage[teamWorker]{Items: items, NextAfter: page.NextAfter}, nil
}

func (a *API) teamWorkersHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	if r.Method == http.MethodPost {
		w.Header().Set("Cache-Control", "no-store")
		if !protectedCredentialTransport(r) {
			a.failTeamAdmin(w, r, actor, errManagementTransport)
			return
		}
		if a.adminToken == "" {
			a.failTeamAdmin(w, r, actor, errManagementDisabled)
			return
		}
		var request teamWorkerEnrollRequest
		if err := readTeamBody(w, r, &request, nil, "workspaceId", "name", "requestId"); err != nil {
			a.failTeamAdmin(w, r, actor, err)
			return
		}
		item, access, err := p.enrollTeamWorker(r.Context(), actor, request)
		if err != nil {
			a.failTeamAdmin(w, r, actor, err, teamAuditRequest{WorkspaceID: request.WorkspaceID, RequestID: request.RequestID})
		} else if access.Token == "" {
			writeJSON(w, 200, map[string]any{"worker": item})
		} else {
			access.URL = a.teamMCPURL(r)
			writeJSON(w, 201, map[string]any{"worker": item, "access": access})
		}
		return
	}
	after, limit, err := managementPageQuery(r, "workspaceId", "supervisorId")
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
	if err = lockManagementSuperAdmin(r.Context(), tx, actor); err != nil {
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
	if err = lockManagementSuperAdmin(r.Context(), tx, actor); err != nil {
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
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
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
		return teamSupervisorAccess{}, errManagementAction
	}
	var active *string
	if w.tokenID != nil {
		if err = tx.QueryRowContext(ctx, `SELECT CASE WHEN revoked_at IS NULL THEN id END FROM agent_tokens WHERE id=$1 FOR UPDATE`, *w.tokenID).Scan(&active); err != nil {
			return teamSupervisorAccess{}, dbError(err)
		}
	}
	if deleting {
		if !sameTeamToken(w.tokenID, request.Expected) {
			return teamSupervisorAccess{}, errManagementStale
		}
		if active != nil {
			if err = revokeTeamWorkerToken(ctx, tx, p, w); err != nil {
				return teamSupervisorAccess{}, err
			}
			if err = recordManagementAction(ctx, tx, actor, "revoke_access", "worker", w.ID, &w.WorkspaceID, nil); err != nil {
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
		return teamSupervisorAccess{}, errManagementStale
	}
	if err = revokeTeamWorkerToken(ctx, tx, p, w); err != nil {
		return teamSupervisorAccess{}, err
	}
	access, err := issueTeamWorkerToken(ctx, tx, w)
	if err == nil {
		err = receipt.save(ctx, tx, digest, access.TokenID)
	}
	if err == nil {
		err = recordManagementAction(ctx, tx, actor, "issue_access", "worker", w.ID, &w.WorkspaceID, &request.RequestID)
	}
	if err != nil {
		return teamSupervisorAccess{}, err
	}
	return access, tx.Commit()
}

func (a *API) teamWorkerAccessHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	w.Header().Set("Cache-Control", "no-store")
	if !protectedCredentialTransport(r) {
		a.failTeamAdmin(w, r, actor, errManagementTransport)
		return
	}
	request, err := readTeamAccessRequest(w, r)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	access, err := p.changeTeamWorkerAccess(r.Context(), actor, strings.ToLower(r.PathValue("workerId")), request, r.Method == http.MethodDelete)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err, teamAuditRequest{RequestID: request.RequestID})
		return
	}
	a.wakeManagement(r)
	a.writeTeamAccess(w, r, access, a.teamMCPURL(r))
}

func (a *API) teamWorkerAssignmentHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	var request struct {
		Expected     int     `json:"expectedAssignmentVersion"`
		SupervisorID *string `json:"supervisorId"`
	}
	if err := readTeamBody(w, r, &request, []string{"supervisorId"}, "expectedAssignmentVersion", "supervisorId"); err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	item, err := p.assignTeamWorker(r.Context(), actor, strings.ToLower(r.PathValue("workerId")), request.Expected, request.SupervisorID)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err, teamAuditRequest{SupervisorID: stringValue(request.SupervisorID), Version: request.Expected})
		return
	}
	writeJSON(w, 200, item)
}

func (a *API) teamWorkerAcceptingHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	var request struct {
		teamWorkerCommand
		Accepting bool `json:"accepting"`
	}
	if err := readTeamBody(w, r, &request, nil, "expectedAssignmentVersion", "accepting"); err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	request.WorkerID = r.PathValue("workerId")
	item, err := p.setTeamWorkerAccepting(r.Context(), teamWorkerActor{admin: actor}, request.teamWorkerCommand, request.Accepting)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err, teamAuditRequest{Version: request.Version})
		return
	}
	writeJSON(w, 200, item)
}

func (a *API) teamWorkerCancelHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	var request teamCancelRequest
	if err := readTeamBody(w, r, &request, nil, "expectedAssignmentVersion", "requestId", "runId", "attemptId"); err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	request.WorkerID = r.PathValue("workerId")
	reply, err := p.cancelTeamWorkerAttempt(r.Context(), teamWorkerActor{admin: actor}, request)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err, teamAuditRequest{RequestID: request.RequestID, RunID: request.RunID, AttemptID: request.AttemptID, Version: request.Version})
		return
	}
	a.wakeManagement(r)
	status := http.StatusOK
	if reply.Status == "cancelling" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, reply)
}

func (a *API) teamWorkerStopHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	var request teamStopRequest
	if err := readTeamBody(w, r, &request, nil, "expectedAssignmentVersion", "requestId"); err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	request.WorkerID = r.PathValue("workerId")
	item, err := p.stopTeamWorker(r.Context(), teamWorkerActor{admin: actor}, request)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err, teamAuditRequest{RequestID: request.RequestID, Version: request.Version})
		return
	}
	a.wakeManagement(r)
	status := http.StatusOK
	if !item.Process.Reclaimed {
		status = http.StatusAccepted
	}
	writeJSON(w, status, item)
}
