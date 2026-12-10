package server

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

const teamNodePath = "/api/admin/ai/team/nodes"
const teamNodeDetail = teamNodePath + "/{nodeId}"

type teamNodeCapacity struct {
	Total     *int `json:"total"`
	Occupied  int  `json:"occupied"`
	Available *int `json:"available"`
}

type teamNode struct {
	ID             string           `json:"id"`
	AccessTokenID  *string          `json:"accessTokenId"`
	Connection     string           `json:"connection"`
	LastActivityAt *time.Time       `json:"lastActivityAt"`
	WorkspaceIDs   []string         `json:"workspaceIds"`
	Control        string           `json:"control"`
	Operations     []string         `json:"operations"`
	Capacity       teamNodeCapacity `json:"capacity"`
}

func (p *Postgres) readTeamNode(ctx context.Context, q queryDB, id string) (teamNode, error) {
	n := teamNode{Connection: managementWaiting, Operations: []string{}}
	var workspaces pq.StringArray
	err := q.QueryRowContext(ctx, `SELECT id,CASE WHEN access_token_hash IS NOT NULL THEN access_token_id END,
 last_heartbeat_at,dispatch_workspace_ids,dispatch_state,capacity FROM managers WHERE id=$1`, id).
		Scan(&n.ID, &n.AccessTokenID, &n.LastActivityAt, &workspaces, &n.Control, &n.Capacity.Total)
	if err != nil {
		return n, dbError(err)
	}
	n.WorkspaceIDs, n.LastActivityAt = workspaces, teamUTCTime(n.LastActivityAt)
	n.Capacity.Occupied, err = nodeOccupancy(ctx, q, id)
	if err != nil {
		return n, err
	}
	conn := p.nodeConnection(id)
	switch {
	case conn.online(time.Now()):
		n.Connection = "online"
		n.Operations = append(n.Operations, conn.TeamOperations...)
		if len(conn.TeamOperations) > 0 && !conn.TeamReconciled {
			n.Connection = "reconciling"
		} else if n.Capacity.Total != nil {
			value := conn.available(*n.Capacity.Total, n.Capacity.Occupied)
			if n.Control != "enabled" {
				value = 0
			}
			n.Capacity.Available = &value
		}
	case n.LastActivityAt != nil:
		n.Connection = "offline"
	}
	return n, nil
}

func validTeamWorkspaceIDs(ids []string) bool {
	if len(ids) < 1 || len(ids) > 100 {
		return false
	}
	for i, id := range ids {
		if !ValidID(id) {
			return false
		}
		ids[i] = strings.ToLower(id)
	}
	slices.Sort(ids)
	return len(slices.Compact(slices.Clone(ids))) == len(ids)
}

type createTeamNodeRequest struct {
	NodeID       string   `json:"nodeId"`
	WorkspaceIDs []string `json:"workspaceIds"`
	RequestID    string   `json:"requestId"`
}

func (p *Postgres) createTeamNode(ctx context.Context, actor platformActor, request createTeamNodeRequest) (teamNode, teamSupervisorAccess, error) {
	if !teamNodeID.MatchString(request.NodeID) || !validTeamWorkspaceIDs(request.WorkspaceIDs) || !ValidID(request.RequestID) {
		return teamNode{}, teamSupervisorAccess{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamNode{}, teamSupervisorAccess{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamNode{}, teamSupervisorAccess{}, err
	}
	request.RequestID = strings.ToLower(request.RequestID)
	receipt := adminTeamRequest(actor, "", "create_node", request.RequestID)
	prior, fingerprint, err := receipt.lookup(ctx, tx, request)
	if err != nil {
		return teamNode{}, teamSupervisorAccess{}, err
	}
	if prior != "" {
		node, err := p.readTeamNode(ctx, tx, prior)
		if err != nil {
			return node, teamSupervisorAccess{}, err
		}
		return node, teamSupervisorAccess{}, tx.Commit()
	}
	for _, id := range request.WorkspaceIDs {
		if err = requireActiveWorkspace(ctx, tx, id); err != nil {
			return teamNode{}, teamSupervisorAccess{}, err
		}
	}
	access, digest, err := mintTeamBearer()
	if err != nil {
		return teamNode{}, teamSupervisorAccess{}, err
	}
	err = affected(tx.ExecContext(ctx, `INSERT INTO managers(id,dispatch_workspace_ids,access_token_id,access_token_hash)
 VALUES($1,$2,$3,$4) ON CONFLICT (id) DO NOTHING`, request.NodeID, pq.Array(request.WorkspaceIDs), access.TokenID, digest))
	if err != nil {
		return teamNode{}, teamSupervisorAccess{}, err
	}
	if err = receipt.save(ctx, tx, fingerprint, request.NodeID); err != nil {
		return teamNode{}, teamSupervisorAccess{}, err
	}
	if err = recordManagementAction(ctx, tx, actor, "create_node", "node", request.NodeID, nil, &request.RequestID); err != nil {
		return teamNode{}, teamSupervisorAccess{}, err
	}
	node, err := p.readTeamNode(ctx, tx, request.NodeID)
	if err != nil {
		return node, teamSupervisorAccess{}, err
	}
	return node, access, tx.Commit()
}

type teamAccessRequest struct {
	RequestID string  `json:"requestId"`
	Expected  *string `json:"expectedTokenId"`
}

func (p *Postgres) changeTeamNodeAccess(ctx context.Context, actor platformActor, id string, request teamAccessRequest, revoke bool) (teamSupervisorAccess, *string, error) {
	if id == "" || len(id) > 128 || (request.Expected != nil && !ValidID(*request.Expected)) ||
		(revoke && request.Expected == nil) || (!revoke && !ValidID(request.RequestID)) {
		return teamSupervisorAccess{}, nil, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorAccess{}, nil, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisorAccess{}, nil, err
	}
	var last *string
	var active, legacy bool
	err = tx.QueryRowContext(ctx, `SELECT access_token_id,access_token_hash IS NOT NULL,legacy_allowed
 FROM managers WHERE id=$1 FOR UPDATE`, id).Scan(&last, &active, &legacy)
	if err != nil {
		return teamSupervisorAccess{}, nil, dbError(err)
	}
	if revoke {
		if !sameTeamToken(last, request.Expected) {
			return teamSupervisorAccess{}, nil, errManagementStale
		}
		if !active {
			return teamSupervisorAccess{}, nil, tx.Commit()
		}
		if _, err = tx.ExecContext(ctx, `UPDATE managers SET access_token_hash=NULL WHERE id=$1`, id); err != nil {
			return teamSupervisorAccess{}, nil, err
		}
		if err = recordManagementAction(ctx, tx, actor, "revoke_access", "node", id, nil, nil); err != nil {
			return teamSupervisorAccess{}, nil, err
		}
		return teamSupervisorAccess{}, last, tx.Commit()
	}
	request.RequestID = strings.ToLower(request.RequestID)
	receipt := adminTeamRequest(actor, "", "issue_node_access", request.RequestID)
	prior, fingerprint, err := receipt.lookup(ctx, tx, []string{id, strings.ToLower(stringValue(request.Expected))})
	if err != nil {
		return teamSupervisorAccess{}, nil, err
	}
	if prior != "" {
		return teamSupervisorAccess{TokenID: prior}, nil, tx.Commit()
	}
	var current *string
	if active {
		current = last
	}
	if !sameTeamToken(current, request.Expected) {
		return teamSupervisorAccess{}, nil, errManagementStale
	}
	access, digest, err := mintTeamBearer()
	if err != nil {
		return teamSupervisorAccess{}, nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE managers SET access_token_id=$2,access_token_hash=$3,legacy_allowed=false WHERE id=$1`, id, access.TokenID, digest); err != nil {
		return teamSupervisorAccess{}, nil, err
	}
	if err = receipt.save(ctx, tx, fingerprint, access.TokenID); err != nil {
		return teamSupervisorAccess{}, nil, err
	}
	if err = recordManagementAction(ctx, tx, actor, "issue_access", "node", id, nil, &request.RequestID); err != nil {
		return teamSupervisorAccess{}, nil, err
	}
	if legacy {
		current = stringPointer("")
	}
	return access, current, tx.Commit()
}

func readTeamAccessRequest(w http.ResponseWriter, r *http.Request) (teamAccessRequest, error) {
	var request teamAccessRequest
	if r.Method == http.MethodDelete {
		err := readTeamBody(w, r, &request, nil, "expectedTokenId")
		return request, err
	}
	err := readTeamBody(w, r, &request, []string{"expectedTokenId"}, "requestId", "expectedTokenId")
	return request, err
}

func (a *API) teamNodeURL(r *http.Request) string {
	base := strings.TrimSuffix(a.teamMCPURL(r), "/mcp")
	base = strings.Replace(base, "https://", "wss://", 1)
	base = strings.Replace(base, "http://", "wss://", 1)
	return base + "/api/manager/connect"
}

func (a *API) teamNodesHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	if r.Method == http.MethodPost {
		w.Header().Set("Cache-Control", "no-store")
		if !protectedCredentialTransport(r) {
			a.failTeamAdmin(w, r, actor, errManagementTransport)
			return
		}
		var request createTeamNodeRequest
		if err := readTeamBody(w, r, &request, nil, "nodeId", "workspaceIds", "requestId"); err != nil {
			a.failTeamAdmin(w, r, actor, err)
			return
		}
		node, access, err := p.createTeamNode(r.Context(), actor, request)
		if err != nil {
			a.failTeamAdmin(w, r, actor, err, teamAuditRequest{RequestID: request.RequestID})
		} else if access.Token == "" {
			writeJSON(w, 200, map[string]any{"node": node})
		} else {
			access.URL = a.teamNodeURL(r)
			writeJSON(w, 201, map[string]any{"node": node, "access": access})
		}
		return
	}
	after, limit, err := managementPageQuery(r, "workspaceId")
	workspace := r.URL.Query().Get("workspaceId")
	if err != nil || (r.URL.Query().Has("workspaceId") && !ValidID(workspace)) || len(after) > 128 {
		a.fail(w, ErrInvalid)
		return
	}
	tx, err := p.DB.BeginTx(r.Context(), nil)
	if err != nil {
		a.fail(w, err)
		return
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(r.Context(), tx, actor); err != nil {
		a.fail(w, err)
		return
	}
	rows, err := tx.QueryContext(r.Context(), `SELECT id FROM managers WHERE id COLLATE "C">$1
 AND ($2='' OR dispatch_workspace_ids IS NULL OR NULLIF($2,'')::uuid=ANY(dispatch_workspace_ids)) ORDER BY id COLLATE "C" LIMIT $3`, after, workspace, limit+1)
	if err != nil {
		a.fail(w, err)
		return
	}
	ids, err := scanTeamIDs(rows)
	if err != nil {
		a.fail(w, err)
		return
	}
	items := make([]teamNode, 0, len(ids))
	for _, id := range ids {
		node, err := p.readTeamNode(r.Context(), tx, id)
		if err != nil {
			a.fail(w, err)
			return
		}
		items = append(items, node)
	}
	if err = tx.Commit(); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, paginateManagement(items, limit, func(n teamNode) string { return n.ID }))
}

func scanTeamIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (a *API) teamNodeHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
	id := r.PathValue("nodeId")
	if id == "" || len(id) > 128 {
		a.fail(w, ErrInvalid)
		return
	}
	tx, err := p.DB.BeginTx(r.Context(), nil)
	if err != nil {
		a.fail(w, err)
		return
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(r.Context(), tx, actor); err != nil {
		a.fail(w, err)
		return
	}
	item, err := p.readTeamNode(r.Context(), tx, id)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, item)
}

func (a *API) teamNodeAccessHTTP(w http.ResponseWriter, r *http.Request, p *Postgres, actor platformActor) {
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
	id := r.PathValue("nodeId")
	access, old, err := p.changeTeamNodeAccess(r.Context(), actor, id, request, r.Method == http.MethodDelete)
	if err != nil {
		a.failTeamAdmin(w, r, actor, err, teamAuditRequest{RequestID: request.RequestID})
		return
	}
	if old != nil && a.engine != nil {
		a.engine.disconnectNode(id, *old)
	}
	a.writeTeamAccess(w, r, access, a.teamNodeURL(r))
}

func (a *API) writeTeamAccess(w http.ResponseWriter, r *http.Request, access teamSupervisorAccess, targetURL string) {
	switch {
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case access.Token == "":
		writeJSON(w, 200, map[string]string{"tokenId": access.TokenID})
	default:
		access.URL = targetURL
		writeJSON(w, 201, map[string]teamSupervisorAccess{"access": access})
	}
}
