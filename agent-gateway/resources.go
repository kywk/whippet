package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"time"
)

type resourcePool struct {
	PoolID         string `json:"pool_id"`
	Capacity       *int   `json:"capacity"`
	OccupiedSlots  int    `json:"occupied_slots"`
	AvailableSlots *int   `json:"available_slots"`
}

type ResourceLease struct {
	ID           string    `json:"lease_id"`
	ProjectID    string    `json:"project_id"`
	WorkspaceID  string    `json:"workspace_id"`
	UserID       string    `json:"user_id"`
	NodeID       string    `json:"node_id"`
	LeaseVersion int64     `json:"lease_version"`
	Status       string    `json:"status"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func (g *Gateway) resourceRoutes() {
	g.route("GET /v1/admin/resource-pools/{pool_id}", RolePlatformAdmin, "", getPool)
	g.route("PUT /v1/admin/resource-pools/{pool_id}", RolePlatformAdmin, "pool.put", putPool)
	g.route("POST /v1/resources/leases", RoleProject, "resource.reserve", reserveResource)
	g.route("GET /v1/resources/leases/{id}", RoleProject, "", getResource)
	g.route("POST /v1/resources/leases/{id}/renew", RoleProject, "resource.renew", renewResource)
	g.route("POST /v1/resources/leases/{id}/release", RoleProject, "resource.release", releaseResource)
}

func getPool(op *operation) (reply, error) {
	id := op.request.PathValue("pool_id")
	if !validID(id) {
		return reply{}, invalid("Invalid resource pool id")
	}
	p := resourcePool{PoolID: id}
	if err := op.row(`SELECT p.capacity,COALESCE(o.occupied_slots,0)
		FROM (VALUES ($1::text)) AS requested(pool_id)
		LEFT JOIN gateway_resource_pools p USING (pool_id)
		LEFT JOIN gateway_pool_occupancy o USING (pool_id)`, id).
		Scan(&p.Capacity, &p.OccupiedSlots); err != nil {
		return reply{}, err
	}
	if p.Capacity != nil {
		available := max(0, *p.Capacity-p.OccupiedSlots)
		p.AvailableSlots = &available
	}
	return respond(200, p), nil
}

func putPool(op *operation) (reply, error) {
	id := op.request.PathValue("pool_id")
	if !validID(id) {
		return reply{}, invalid("Invalid resource pool id")
	}
	var body struct {
		Capacity json.RawMessage `json:"capacity"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	var capacity *int
	if err := json.Unmarshal(body.Capacity, &capacity); err != nil ||
		(capacity != nil && (*capacity < 0 || *capacity > math.MaxInt32)) {
		return reply{}, invalid("capacity must be a non-negative integer or null")
	}
	if capacity == nil {
		if _, err := op.exec("DELETE FROM gateway_resource_pools WHERE pool_id=$1", id); err != nil {
			return reply{}, err
		}
	} else if _, err := op.exec(`INSERT INTO gateway_resource_pools (pool_id,capacity) VALUES ($1,$2)
		ON CONFLICT (pool_id) DO UPDATE SET capacity=excluded.capacity`, id, *capacity); err != nil {
		return reply{}, err
	}
	return getPool(op)
}

const resourceSelect = `SELECT id,project_id,workspace_id,user_id,node_id,lease_version,status,expires_at
	FROM gateway_resource_leases`

func scanResource(row scanner) (ResourceLease, error) {
	var lease ResourceLease
	err := row.Scan(&lease.ID, &lease.ProjectID, &lease.WorkspaceID, &lease.UserID, &lease.NodeID,
		&lease.LeaseVersion, &lease.Status, &lease.ExpiresAt)
	asUTC(&lease.ExpiresAt)
	return lease, missing(err)
}

func reserveResource(op *operation) (reply, error) {
	var body struct {
		WorkspaceID    string `json:"workspace_id"`
		NodeID         string `json:"node_id"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.WorkspaceID) || !validID(body.NodeID) || !validID(body.IdempotencyKey) {
		return reply{}, invalid("Invalid workspace, node or idempotency key")
	}
	p, err := op.workspace(body.WorkspaceID, false)
	if err != nil {
		return reply{}, err
	}
	hash := jsonHash(struct {
		WorkspaceID, NodeID, UserID string
	}{body.WorkspaceID, body.NodeID, op.actor.UserID})
	var id string
	var existingHash []byte
	err = op.row(`SELECT id,request_hash FROM gateway_resource_leases WHERE project_id=$1 AND idempotency_key=$2`,
		p.ID, body.IdempotencyKey).Scan(&id, &existingHash)
	if err == nil {
		if !bytes.Equal(hash, existingHash) {
			return reply{}, errConflict
		}
		lease, err := scanResource(op.row(resourceSelect+" WHERE id=$1", id))
		return respond(201, lease), err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	node, err := op.node(body.NodeID)
	if err != nil {
		return reply{}, err
	}
	if !slices.Contains(node.ProjectIDs, p.ID) || !slices.Contains(p.Policy.ResourcePools, node.PoolID) {
		return reply{}, errNotFound
	}
	op.event.NodeID = node.ID
	occupied, err := op.projectOccupied(p.ID)
	if err != nil {
		return reply{}, err
	}
	if node.AvailableSlots == 0 || occupied >= p.Policy.MaxConcurrency {
		return reply{}, errCapacity
	}
	id, err = randomID("resource-")
	if err != nil {
		return reply{}, err
	}
	lease := ResourceLease{
		ID: id, ProjectID: p.ID, WorkspaceID: body.WorkspaceID, UserID: op.actor.UserID, NodeID: node.ID,
		LeaseVersion: 1, Status: "active", ExpiresAt: op.now.Add(op.gateway.leaseTTL),
	}
	_, err = op.exec(`INSERT INTO gateway_resource_leases (id,project_id,workspace_id,user_id,key_id,node_id,pool_id,
		status,expires_at,idempotency_key,request_hash) VALUES ($1,$2,$3,$4,$5,$6,$7,'active',$8,$9,$10)`,
		lease.ID, lease.ProjectID, lease.WorkspaceID, lease.UserID, nilID(op.actor.keyID), lease.NodeID, node.PoolID,
		lease.ExpiresAt, body.IdempotencyKey, hash)
	return respond(201, lease), err
}

func (op *operation) resource(cleanup bool) (ResourceLease, error) {
	lease, err := scanResource(op.row(resourceSelect+" WHERE id=$1 AND project_id=$2 AND user_id=$3",
		op.request.PathValue("id"), op.actor.ProjectID, op.actor.UserID))
	if err != nil {
		return lease, err
	}
	_, err = op.workspace(lease.WorkspaceID, cleanup)
	if err == nil {
		op.event.NodeID = lease.NodeID
	}
	return lease, err
}

func getResource(op *operation) (reply, error) {
	lease, err := op.resource(false)
	return respond(200, lease), err
}

func renewResource(op *operation) (reply, error) {
	var body struct {
		Version int64 `json:"lease_version"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Version <= 0 {
		return reply{}, invalid("Invalid lease version")
	}
	lease, err := op.resource(false)
	if err != nil {
		return reply{}, err
	}
	if lease.Status != "active" || body.Version != lease.LeaseVersion {
		return reply{}, errStale
	}
	lease.ExpiresAt = op.now.Add(op.gateway.leaseTTL)
	_, err = op.exec("UPDATE gateway_resource_leases SET expires_at=$2 WHERE id=$1", lease.ID, lease.ExpiresAt)
	return respond(200, lease), err
}

func releaseResource(op *operation) (reply, error) {
	var body struct {
		Version   int64 `json:"lease_version"`
		Reclaimed bool  `json:"reclaimed"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Version <= 0 || !body.Reclaimed {
		return reply{}, invalid("Lease version and reclamation confirmation are required")
	}
	lease, err := op.resource(true)
	if err != nil {
		return reply{}, err
	}
	if body.Version != lease.LeaseVersion {
		return reply{}, errStale
	}
	if lease.Status != "released" {
		if _, err := op.exec("UPDATE gateway_resource_leases SET status='released' WHERE id=$1", lease.ID); err != nil {
			return reply{}, err
		}
		lease.Status = "released"
	}
	return respond(200, lease), nil
}

func (op *operation) expireResources() error {
	_, err := op.exec(`WITH checked AS (
		SELECT l.id,p.policy_version, CASE
			WHEN NOT w.enabled OR NOT n.enabled OR NOT (l.project_id=ANY(n.project_ids))
				OR NOT (p.policy->'workspace_ids' ? l.workspace_id) OR NOT (p.policy->'resource_pools' ? n.pool_id)
				OR k.revoked_at IS NOT NULL THEN 'policy_revoked'
			WHEN l.expires_at <= $1 OR n.heartbeat_at <= $2 THEN 'lease_expired'
			ELSE '' END AS reason
		FROM gateway_resource_leases l JOIN gateway_projects p ON p.id=l.project_id
		JOIN gateway_workspaces w ON w.project_id=l.project_id AND w.id=l.workspace_id
		JOIN gateway_nodes n ON n.id=l.node_id LEFT JOIN gateway_keys k ON k.id=l.key_id
		WHERE l.status='active'
	), changed AS (
		UPDATE gateway_resource_leases l SET status='cancelling' FROM checked c WHERE l.id=c.id AND c.reason<>''
		RETURNING l.project_id,l.workspace_id,l.user_id,l.node_id,c.policy_version,c.reason
	)
	INSERT INTO gateway_audit (`+auditFields+`)
	SELECT $1,'resource.stop',reason,project_id,workspace_id,user_id,'','',node_id,'',policy_version FROM changed`,
		op.now, op.now.Add(-op.gateway.leaseTTL))
	return err
}
