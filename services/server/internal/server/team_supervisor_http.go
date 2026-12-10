package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const teamSupervisorPath = "/api/admin/ai/team/supervisors"
const teamSupervisorDetail = teamSupervisorPath + "/{supervisorId}"

var teamAdminActions = map[string]string{
	"POST " + teamSupervisorPath:                               "create_supervisor",
	"PUT " + teamSupervisorDetail:                              "set_supervisor",
	"POST " + teamSupervisorDetail + "/access/{workspaceId}":   "issue_access",
	"DELETE " + teamSupervisorDetail + "/access/{workspaceId}": "revoke_access",
	"PUT " + teamSupervisorDetail + "/model":                   "set_model",
	"PUT " + teamSupervisorDetail + "/model-key":               "set_model_key",
	"DELETE " + teamSupervisorDetail + "/model-key":            "revoke_model_key",
	"POST " + teamSupervisorDetail + "/model/probes":           "start_probe",
	"POST " + teamNodePath:                                     "create_node",
	"POST " + teamNodeDetail + "/access":                       "issue_access",
	"DELETE " + teamNodeDetail + "/access":                     "revoke_access",
	"POST " + teamWorkerPath:                                   "enroll_worker",
	"POST " + teamWorkerDetail + "/access":                     "issue_access",
	"DELETE " + teamWorkerDetail + "/access":                   "revoke_access",
	"PUT " + teamWorkerDetail + "/assignment":                  "assign",
	"POST " + teamWorkerDetail + "/actions/set_accepting":      "set_accepting",
	"POST " + teamWorkerDetail + "/actions/cancel":             "cancel",
	"POST " + teamWorkerDetail + "/actions/stop":               "stop",
	"PUT /api/admin/ai/team/workspaces/{workspaceId}/routing":  "set_routing",
}

func (a *API) registerTeamSupervisorRoutes(handle func(string, managementAPIHandler)) {
	handle("GET "+teamSupervisorPath, a.teamSupervisorsHTTP)
	handle("POST "+teamSupervisorPath, a.teamSupervisorsHTTP)
	handle("GET "+teamSupervisorDetail, a.teamSupervisorHTTP)
	handle("PUT "+teamSupervisorDetail, a.teamSupervisorHTTP)
	handle("POST "+teamSupervisorDetail+"/access/{workspaceId}", a.teamSupervisorAccessHTTP)
	handle("DELETE "+teamSupervisorDetail+"/access/{workspaceId}", a.teamSupervisorAccessHTTP)
	handle("PUT "+teamSupervisorDetail+"/model", a.teamSupervisorModelHTTP)
	handle("PUT "+teamSupervisorDetail+"/model-key", a.teamSupervisorKeyHTTP)
	handle("DELETE "+teamSupervisorDetail+"/model-key", a.teamSupervisorKeyHTTP)
	handle("POST "+teamSupervisorDetail+"/model/probes", a.teamSupervisorProbeHTTP)
	handle("GET /api/admin/ai/team/audit", a.teamAuditHTTP)
}

func teamErrorCode(err error) string {
	var code managementError
	switch {
	case errors.As(err, &code):
		return string(code)
	case workspaceErrorCode(err) != "":
		return workspaceErrorCode(err)
	case errors.Is(err, ErrInvalid):
		return "invalid_request"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, errForbidden):
		return "forbidden"
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrCredentialUnavailable):
		return "credential_unavailable"
	case errors.Is(err, ErrSecretsUnavailable):
		return "secrets_unavailable"
	default:
		return "internal_error"
	}
}

func (a *API) failTeamAdmin(w http.ResponseWriter, r *http.Request, actor platformActor, err error, details ...teamAuditRequest) {
	if p, ok := a.store.(*Postgres); ok {
		if action := teamAdminActions[r.Pattern]; action != "" {
			var data teamAuditRequest
			if len(details) > 0 {
				data = details[0]
			}
			entry := platformAudit(actor, action, "supervisor", stringValue(auditUUID(r.PathValue("supervisorId"))), auditUUID(r.PathValue("workspaceId")))
			entry.requestID, entry.team = auditUUID(data.RequestID), data.refs()
			if entry.workspace == nil {
				entry.workspace = auditUUID(data.WorkspaceID)
			}
			if worker := auditUUID(r.PathValue("workerId")); worker != nil {
				entry.target, entry.targetID, entry.team.worker = "worker", *worker, worker
				_ = p.DB.QueryRowContext(r.Context(), `SELECT workspace_id FROM team_workers WHERE id=$1`, *worker).Scan(&entry.workspace)
			} else if node := r.PathValue("nodeId"); node != "" && len(node) <= 128 {
				entry.target, entry.targetID = "node", node
			} else if action == "enroll_worker" || action == "create_node" {
				entry.target = strings.TrimPrefix(strings.TrimPrefix(action, "enroll_"), "create_")
			} else if action == "set_routing" {
				entry.target, entry.targetID = "routing", stringValue(entry.workspace)
			}
			a.recordTeamDenial(r.Context(), p, entry, teamErrorCode(err))
		}
	}
	a.fail(w, err)
}

func teamFrameHasFields(raw []byte, names ...string) bool {
	var fields map[string]json.RawMessage
	return json.Unmarshal(raw, &fields) == nil && teamFieldsMatch(fields, names, names...)
}

func teamFieldsMatch(fields map[string]json.RawMessage, nullable []string, names ...string) bool {
	if len(fields) != len(names) {
		return false
	}
	for _, name := range names {
		value, ok := fields[name]
		if !ok || (bytes.Equal(bytes.TrimSpace(value), []byte("null")) && !slices.Contains(nullable, name)) {
			return false
		}
	}
	return true
}

func readTeamBody(w http.ResponseWriter, r *http.Request, dst any, nullable []string, names ...string) error {
	fields, err := readManagementBody(w, r, dst)
	if err != nil || !teamFieldsMatch(fields, nullable, names...) {
		return ErrInvalid
	}
	return nil
}

type teamSupervisorPolicyRequest struct {
	teamSupervisorPolicy
	RequestID string `json:"requestId"`
	ModelMode string `json:"modelMode"`
	Revision  int    `json:"revision"`
}

func readTeamPolicy(w http.ResponseWriter, r *http.Request) (teamSupervisorPolicyRequest, error) {
	var request teamSupervisorPolicyRequest
	fields, err := readManagementBody(w, r, &request)
	names := []string{"name", "enabled", "workspaceIds", "operations", "limits"}
	if r.Method == http.MethodPost {
		names = append(names, "requestId", "modelMode")
	} else {
		names = append(names, "revision")
	}
	var limits map[string]json.RawMessage
	if err != nil || !teamFieldsMatch(fields, nil, names...) || json.Unmarshal(fields["limits"], &limits) != nil ||
		!teamFieldsMatch(limits, nil, "workers", "launches") {
		return request, ErrInvalid
	}
	return request, nil
}

func (a *API) teamSupervisorsHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	if r.Method == http.MethodGet {
		after, limit, err := managementPageQuery(r, "workspaceId")
		workspace := r.URL.Query().Get("workspaceId")
		if err != nil || (r.URL.Query().Has("workspaceId") && !ValidID(workspace)) ||
			(r.URL.Query().Has("after") && !ValidID(after)) {
			a.failTeamAdmin(w, r, actor, ErrInvalid)
			return
		}
		out, err := p.teamSupervisorList(r.Context(), actor, strings.ToLower(workspace), strings.ToLower(after), limit)
		if err != nil {
			a.failTeamAdmin(w, r, actor, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	body, err := readTeamPolicy(w, r)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	out, created, err := p.createTeamSupervisor(r.Context(), actor, body.teamSupervisorPolicy, body.ModelMode, strings.ToLower(body.RequestID))
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}

func (a *API) teamSupervisorHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	id := strings.ToLower(r.PathValue("supervisorId"))
	if !ValidID(id) {
		a.failTeamAdmin(w, r, actor, ErrInvalid)
		return
	}
	var out teamSupervisor
	var err error
	if r.Method == http.MethodGet {
		out, err = p.getTeamSupervisor(r.Context(), actor, id)
	} else {
		var body teamSupervisorPolicyRequest
		body, err = readTeamPolicy(w, r)
		if err == nil {
			out, err = p.setTeamSupervisor(r.Context(), actor, id, body.Revision, body.teamSupervisorPolicy)
		}
	}
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	a.wakeManagement(r)
	writeJSON(w, http.StatusOK, out)
}

func (a *API) teamSupervisorAccessHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	w.Header().Set("Cache-Control", "no-store")
	if !protectedCredentialTransport(r) {
		a.failTeamAdmin(w, r, actor, errManagementTransport)
		return
	}
	id, workspace := strings.ToLower(r.PathValue("supervisorId")), strings.ToLower(r.PathValue("workspaceId"))
	var body struct {
		RequestID       string  `json:"requestId"`
		ExpectedTokenID *string `json:"expectedTokenId"`
	}
	if r.Method == http.MethodDelete {
		err := readTeamBody(w, r, &body, nil, "expectedTokenId")
		if err == nil {
			err = p.revokeTeamSupervisorAccess(r.Context(), actor, id, workspace, stringValue(body.ExpectedTokenID))
		}
		if err != nil {
			a.failTeamAdmin(w, r, actor, err)
			return
		}
		a.wakeManagement(r)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := readTeamBody(w, r, &body, []string{"expectedTokenId"}, "requestId", "expectedTokenId"); err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	if a.adminToken == "" {
		a.failTeamAdmin(w, r, actor, errManagementDisabled)
		return
	}
	access, err := p.issueTeamSupervisorAccess(r.Context(), actor, id, workspace, strings.ToLower(body.RequestID), body.ExpectedTokenID)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	a.wakeManagement(r)
	if access.Token == "" {
		writeJSON(w, http.StatusOK, map[string]string{"tokenId": access.TokenID})
		return
	}
	access.URL = a.teamMCPURL(r)
	writeJSON(w, http.StatusCreated, map[string]teamSupervisorAccess{"access": access})
}

func (a *API) teamMCPURL(r *http.Request) string {
	origin := a.publicOrigin
	if origin == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		origin = (&url.URL{Scheme: scheme, Host: r.Host}).String()
	}
	prefix := strings.TrimSuffix(r.Header.Get("X-Forwarded-Prefix"), "/")
	if prefix != "" {
		u, err := url.ParseRequestURI(prefix)
		if err != nil || u.Path != prefix || prefix != path.Clean(prefix) || !strings.HasPrefix(prefix, "/") || strings.Contains(prefix, "\\") {
			prefix = ""
		}
	}
	return origin + (&url.URL{Path: prefix + "/mcp"}).EscapedPath()
}

func (a *API) teamSupervisorModelHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	var body struct {
		teamSupervisorModelSettings
		ConfigVersion int `json:"configVersion"`
	}
	nullable := []string{"engine", "provider", "model", "profileId", "probeNodeId"}
	err := readTeamBody(w, r, &body, nullable, "configVersion", "mode", "engine", "provider", "model", "profileId", "probeNodeId")
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	id := strings.ToLower(r.PathValue("supervisorId"))
	out, err := p.configureTeamSupervisorModel(r.Context(), actor, id, body.ConfigVersion, body.teamSupervisorModelSettings)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	a.wakeManagement(r)
	writeJSON(w, http.StatusOK, out)
}

func (a *API) teamSupervisorKeyHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	w.Header().Set("Cache-Control", "no-store")
	if !protectedCredentialTransport(r) {
		a.failTeamAdmin(w, r, actor, errManagementTransport)
		return
	}
	var body struct {
		Key       *string `json:"apiKey"`
		Version   int     `json:"expectedSecretVersion"`
		Confirmed bool    `json:"confirmed"`
	}
	field := "apiKey"
	if r.Method == http.MethodDelete {
		field = "confirmed"
	}
	if err := readTeamBody(w, r, &body, nil, "expectedSecretVersion", field); err != nil || r.Method == http.MethodDelete && !body.Confirmed {
		a.failTeamAdmin(w, r, actor, ErrInvalid)
		return
	}
	id := strings.ToLower(r.PathValue("supervisorId"))
	out, err := p.changeTeamSupervisorKey(r.Context(), actor, id, body.Version, body.Key)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	a.wakeManagement(r)
	writeJSON(w, http.StatusOK, out)
}

func (a *API) teamSupervisorProbeHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	var body struct {
		WorkspaceID string `json:"workspaceId"`
		teamProbeStartArgs
	}
	if err := readTeamBody(w, r, &body, nil, "workspaceId", "configVersion", "requestId"); err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	principal := teamSupervisorPrincipal{SupervisorID: strings.ToLower(r.PathValue("supervisorId")),
		WorkspaceID: strings.ToLower(body.WorkspaceID)}
	body.RequestID = strings.ToLower(body.RequestID)
	reply, err := p.startTeamSupervisorProbe(r.Context(), actor, principal, body.teamProbeStartArgs)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err)
		return
	}
	a.wakeManagement(r)
	status := http.StatusAccepted
	if !reply.Probe.live() {
		status = http.StatusOK
	}
	writeJSON(w, status, reply.Probe)
}

func (a *API) teamResolveSupervisorKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil {
		a.fail(w, errManagementTransport)
		return
	}
	p, ok := a.store.(*Postgres)
	if !ok {
		a.fail(w, ErrCredentialUnavailable)
		return
	}
	var body teamSupervisorKeyRequest
	if err := readTeamBody(w, r, &body, nil, "probeId", "supervisorId", "configVersion", "secretVersion"); err != nil || !ValidID(body.ProbeID) || !ValidID(body.SupervisorID) ||
		!validTeamVersion(body.ConfigVersion) || !validTeamVersion(body.SecretVersion) {
		a.fail(w, ErrInvalid)
		return
	}
	body.ProbeID, body.SupervisorID = strings.ToLower(body.ProbeID), strings.ToLower(body.SupervisorID)
	conn := p.connectionForRequest(r.Context())
	nonces := r.Header.Values("X-Whippet-Manager-Session")
	if len(nonces) != 1 || !conn.TeamProbe || conn.Nonce == "" || subtle.ConstantTimeCompare([]byte(nonces[0]), []byte(conn.Nonce)) != 1 {
		a.fail(w, ErrCredentialUnavailable)
		return
	}
	result, err := p.resolveManagedTeamSupervisorProbeKey(r.Context(), conn, body)
	if err != nil {
		a.fail(w, err)
		return
	}
	if current := p.nodeConnection(conn.ManagerID); current.Epoch != conn.Epoch || !current.online(time.Now()) {
		a.fail(w, ErrCredentialUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type teamAuditItem struct {
	ID                string    `json:"id"`
	ActorKind         string    `json:"actorKind"`
	ActorID           string    `json:"actorId"`
	Action            string    `json:"action"`
	TargetType        string    `json:"targetType"`
	TargetID          string    `json:"targetId"`
	WorkspaceID       *string   `json:"workspaceId"`
	Outcome           string    `json:"outcome"`
	Code              *string   `json:"code"`
	RequestID         *string   `json:"requestId"`
	CreatedAt         time.Time `json:"at"`
	SupervisorID      *string   `json:"supervisorId"`
	WorkerID          *string   `json:"workerId"`
	RunID             *string   `json:"runId"`
	AttemptID         *string   `json:"attemptId"`
	AssignmentVersion *int      `json:"assignmentVersion"`
}

func (a *API) teamAuditHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	after, limit, err := managementPageQuery(r, "workspaceId")
	workspace := strings.ToLower(r.URL.Query().Get("workspaceId"))
	if err != nil || (r.URL.Query().Has("workspaceId") && !ValidID(workspace)) {
		a.fail(w, ErrInvalid)
		return
	}
	var seq int64
	if r.URL.Query().Has("after") {
		seq, err = strconv.ParseInt(after, 10, 64)
		if err != nil || seq <= 0 {
			a.fail(w, ErrInvalid)
			return
		}
	}
	items, err := p.listTeamAudit(r.Context(), actor, workspace, seq, limit)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (p *Postgres) listTeamAudit(ctx context.Context, actor platformActor, workspace string, after int64, limit int) (managementPage[teamAuditItem], error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return managementPage[teamAuditItem]{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return managementPage[teamAuditItem]{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id::text,actor_kind,actor_id,action,target_type,target_id,workspace_id,outcome,code,request_id,created_at,
 team_supervisor_id,team_worker_id,team_run_id,team_attempt_id,team_assignment_version
 FROM site_management_audit a WHERE target_type IN ('supervisor','worker','node','routing') AND a.id>$1
 AND (NULLIF($2,'') IS NULL OR workspace_id=NULLIF($2,'')::uuid) ORDER BY a.id LIMIT $3`, after, workspace, limit+1)
	if err != nil {
		return managementPage[teamAuditItem]{}, err
	}
	defer rows.Close()
	items := []teamAuditItem{}
	for rows.Next() {
		var item teamAuditItem
		err = rows.Scan(&item.ID, &item.ActorKind, &item.ActorID, &item.Action, &item.TargetType, &item.TargetID,
			&item.WorkspaceID, &item.Outcome, &item.Code, &item.RequestID, &item.CreatedAt,
			&item.SupervisorID, &item.WorkerID, &item.RunID, &item.AttemptID, &item.AssignmentVersion)
		if err != nil {
			return managementPage[teamAuditItem]{}, err
		}
		if ValidID(item.TargetID) {
			switch item.TargetType {
			case "supervisor":
				if item.SupervisorID == nil {
					item.SupervisorID = &item.TargetID
				}
			case "worker":
				if item.WorkerID == nil {
					item.WorkerID = &item.TargetID
				}
			}
		}
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return managementPage[teamAuditItem]{}, err
	}
	return paginateManagement(items, limit, func(item teamAuditItem) string { return item.ID }), tx.Commit()
}
