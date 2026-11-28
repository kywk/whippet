package gateway

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/lib/pq"
)

type Agent struct {
	ID              string     `json:"node_id"`
	Name            string     `json:"name"`
	Kind            string     `json:"kind"`
	Mode            string     `json:"mode"`
	PoolID          string     `json:"pool_id"`
	Capabilities    []string   `json:"capabilities"`
	ReadyModelIDs   []string   `json:"ready_model_ids"`
	Status          string     `json:"status"`
	AvailableSlots  int        `json:"available_slots"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at"`
}

type Node struct {
	Agent
	Capacity   int      `json:"capacity"`
	ProjectIDs []string `json:"project_ids"`
	Enabled    bool     `json:"enabled"`
	draining   bool
}

type assignment struct {
	TaskID          string    `json:"task_id"`
	AttemptID       string    `json:"attempt_id"`
	LeaseVersion    int64     `json:"lease_version"`
	ExpiresAt       time.Time `json:"expires_at"`
	CancelRequested bool      `json:"cancel_requested"`
	ReasonCode      string    `json:"reason_code,omitempty"`
	*AssignmentWork
}

type AssignmentWork struct {
	ProjectID      string          `json:"project_id"`
	WorkspaceID    string          `json:"workspace_id"`
	UserID         string          `json:"user_id"`
	Capability     string          `json:"capability"`
	Input          json.RawMessage `json:"input"`
	Background     string          `json:"background"`
	Tools          []string        `json:"tools"`
	PolicyVersion  int64           `json:"policy_version"`
	ResumeInput    json.RawMessage `json:"resume_input,omitempty"`
	PriorResultRef string          `json:"prior_result_ref,omitempty"`
	ModelID        string          `json:"model_id,omitempty"`
	ModelRequests  int64           `json:"model_requests,omitempty"`
}

type nodeHeartbeat struct {
	Agent                    Agent        `json:"agent"`
	Assignments              []assignment `json:"assignments"`
	HeartbeatIntervalSeconds int64        `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds          int64        `json:"lease_ttl_seconds"`
}

type leaseReference struct {
	AttemptID    string `json:"attempt_id"`
	LeaseVersion int64  `json:"lease_version"`
}

type attemptState struct {
	AttemptLease
	TaskID       string
	ModelVersion int64
	Reserved     int64
	Used         int64
	ReclaimedAt  *time.Time
	FinishHash   []byte
	FinishReply  json.RawMessage
}

func (g *Gateway) nodeRoutes() {
	g.route("GET /v1/agents", RoleProject, "", listAgents)
	g.route("GET /v1/admin/nodes", RolePlatformAdmin, "", listNodes)
	g.route("POST /v1/admin/nodes", RolePlatformAdmin, "node.create", createNode)
	g.route("PUT /v1/admin/nodes/{node_id}", RolePlatformAdmin, "node.update", updateNode)
	g.route("POST /v1/nodes/{node_id}/register", roleNode, "node.register", registerNode)
	g.route("POST /v1/nodes/{node_id}/heartbeat", roleNode, "", heartbeatNode)
	g.route("POST /v1/nodes/{node_id}/claim", roleNode, "attempt.claim", claimTask)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/finish", roleNode, "attempt.finish", finishAttempt)
	g.route("POST /v1/nodes/{node_id}/attempts/{attempt_id}/tool-grants", roleNode, "tool.grant", grantTool)
}

const nodeSelect = `SELECT n.id,n.name,n.kind,n.mode,n.pool_id,n.capabilities,n.ready_model_ids,n.heartbeat_at,
	n.capacity,n.project_ids,n.enabled,n.draining,
	(SELECT count(*) FROM gateway_attempts WHERE node_id=n.id AND reclaimed_at IS NULL) +
	(SELECT count(*) FROM gateway_resource_leases WHERE node_id=n.id AND status IN ('active','cancelling')),
	p.capacity, COALESCE(o.occupied_slots,0)
	FROM gateway_nodes n
	LEFT JOIN gateway_resource_pools p ON p.pool_id=n.pool_id
	LEFT JOIN gateway_pool_occupancy o ON o.pool_id=p.pool_id`

func (op *operation) scanNode(row scanner) (Node, error) {
	var n Node
	var nodeOccupied, poolOccupied int
	var poolCapacity *int
	err := row.Scan(&n.ID, &n.Name, &n.Kind, &n.Mode, &n.PoolID, pq.Array(&n.Capabilities),
		pq.Array(&n.ReadyModelIDs), &n.LastHeartbeatAt, &n.Capacity, pq.Array(&n.ProjectIDs),
		&n.Enabled, &n.draining, &nodeOccupied, &poolCapacity, &poolOccupied)
	if err != nil {
		return n, missing(err)
	}
	asUTC(n.LastHeartbeatAt)
	n.AvailableSlots = max(0, n.Capacity-nodeOccupied)
	if poolCapacity != nil {
		n.AvailableSlots = min(n.AvailableSlots, max(0, *poolCapacity-poolOccupied))
	}
	switch {
	case !n.Enabled || n.LastHeartbeatAt == nil || !n.LastHeartbeatAt.After(op.now.Add(-op.gateway.leaseTTL)):
		n.Status, n.AvailableSlots = "offline", 0
	case n.draining:
		n.Status, n.AvailableSlots = "draining", 0
	case n.AvailableSlots == 0:
		n.Status = "busy"
	default:
		n.Status = "online"
	}
	return n, nil
}

func (op *operation) node(id string) (Node, error) {
	return op.scanNode(op.row(nodeSelect+" WHERE n.id=$1", id))
}

func (op *operation) nodesForProject(id string) ([]Node, error) {
	rows, err := op.rows(nodeSelect+" WHERE $1=ANY(n.project_ids) ORDER BY n.id", id)
	if err != nil {
		return nil, err
	}
	return collect(rows, op.scanNode)
}

func listNodes(op *operation) (reply, error) {
	rows, err := op.rows(nodeSelect + " ORDER BY n.id")
	if err != nil {
		return reply{}, err
	}
	nodes, err := collect(rows, op.scanNode)
	return respond(200, map[string][]Node{"nodes": nodes}), err
}

func listAgents(op *operation) (reply, error) {
	id := op.request.URL.Query().Get("workspace_id")
	if !validID(id) {
		return reply{}, invalid("workspace_id is required")
	}
	p, err := op.workspace(id, false)
	if err != nil {
		return reply{}, err
	}
	nodes, err := op.nodesForProject(p.ID)
	if err != nil {
		return reply{}, err
	}
	occupied, err := op.projectOccupied(p.ID)
	if err != nil {
		return reply{}, err
	}
	var readyModels []string
	if err := op.row(`SELECT COALESCE(array_agg(id ORDER BY id), '{}') FROM gateway_models
		WHERE project_id=$1 AND enabled AND credential IS NOT NULL`, p.ID).Scan(pq.Array(&readyModels)); err != nil {
		return reply{}, err
	}
	readyModels = intersection(readyModels, p.Policy.ModelIDs)
	agents := []Agent{}
	for _, n := range nodes {
		if !slices.Contains(p.Policy.ResourcePools, n.PoolID) {
			continue
		}
		a := n.Agent
		a.Capabilities = intersection(a.Capabilities, p.Policy.Capabilities)
		a.ReadyModelIDs = []string{}
		if n.Mode == "managed" && n.Status != "offline" {
			a.ReadyModelIDs = intersection(n.ReadyModelIDs, readyModels)
		}
		a.AvailableSlots = min(a.AvailableSlots, max(0, p.Policy.MaxConcurrency-occupied))
		if a.Status == "online" && a.AvailableSlots == 0 {
			a.Status = "busy"
		}
		agents = append(agents, a)
	}
	return respond(200, map[string][]Agent{"agents": agents}), nil
}

type nodeForm struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Mode       string   `json:"mode"`
	PoolID     string   `json:"pool_id"`
	Capacity   int      `json:"capacity"`
	ProjectIDs []string `json:"project_ids"`
	Enabled    *bool    `json:"enabled"`
}

func (op *operation) nodeForm(create bool) (nodeForm, error) {
	var n nodeForm
	if err := decode(op.request, &n, false); err != nil {
		return n, err
	}
	if !create {
		id := op.request.PathValue("node_id")
		if n.ID != "" && n.ID != id {
			return n, invalid("Node body id differs from path")
		}
		n.ID = id
	}
	if !validID(n.ID) || !validLabel(n.Name, 256) || !validID(n.PoolID) || n.Capacity < 1 ||
		n.Capacity > math.MaxInt32 || (n.Kind != "manager" && n.Kind != "worker") ||
		(n.Mode != "managed" && n.Mode != "self_managed") {
		return n, invalid("Invalid node id, name, pool, capacity, kind or mode")
	}
	var err error
	n.ProjectIDs, err = ids(n.ProjectIDs)
	if err != nil {
		return n, err
	}
	var found int
	if err := op.row("SELECT count(*) FROM gateway_projects WHERE id=ANY($1)", pq.Array(n.ProjectIDs)).
		Scan(&found); err != nil {
		return n, err
	}
	if found != len(n.ProjectIDs) {
		return n, errNotFound
	}
	op.event.NodeID = n.ID
	return n, nil
}

func createNode(op *operation) (reply, error) {
	f, err := op.nodeForm(true)
	if err != nil {
		return reply{}, err
	}
	token, err := randomID("gw_node_")
	if err != nil {
		return reply{}, err
	}
	result, err := op.exec(`INSERT INTO gateway_nodes (id,name,kind,mode,pool_id,capacity,project_ids,token_hash,enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,COALESCE($9,true)) ON CONFLICT (id) DO NOTHING`,
		f.ID, f.Name, f.Kind, f.Mode, f.PoolID, f.Capacity, pq.Array(f.ProjectIDs), tokenHash(token), f.Enabled)
	if err != nil {
		return reply{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return reply{}, errState
	}
	n, err := op.node(f.ID)
	return respond(201, struct {
		Node  Node   `json:"node"`
		Token string `json:"token"`
	}{n, token}), err
}

func updateNode(op *operation) (reply, error) {
	f, err := op.nodeForm(false)
	if err != nil {
		return reply{}, err
	}
	result, err := op.exec(`UPDATE gateway_nodes SET name=$2,kind=$3,mode=$4,pool_id=$5,capacity=$6,
		project_ids=$7,enabled=COALESCE($8,enabled) WHERE id=$1`,
		f.ID, f.Name, f.Kind, f.Mode, f.PoolID, f.Capacity, pq.Array(f.ProjectIDs), f.Enabled)
	if err != nil {
		return reply{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return reply{}, errNotFound
	}
	if err := op.expire(); err != nil {
		return reply{}, err
	}
	n, err := op.node(f.ID)
	return respond(200, n), err
}

func registerNode(op *operation) (reply, error) {
	var body struct {
		Capabilities  []string `json:"capabilities"`
		ReadyModelIDs []string `json:"ready_model_ids"`
		Draining      bool     `json:"draining"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	capabilities, err := ids(body.Capabilities)
	if err != nil {
		return reply{}, err
	}
	models, err := ids(body.ReadyModelIDs)
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_nodes SET capabilities=$2,ready_model_ids=$3,draining=$4,heartbeat_at=$5
		WHERE id=$1`, op.actor.nodeID, pq.Array(capabilities), pq.Array(models), body.Draining, op.now); err != nil {
		return reply{}, err
	}
	if err := op.expire(); err != nil {
		return reply{}, err
	}
	return op.heartbeatReply()
}

func heartbeatNode(op *operation) (reply, error) {
	var body struct {
		Draining      *bool            `json:"draining"`
		ReadyModelIDs *[]string        `json:"ready_model_ids"`
		Leases        []leaseReference `json:"leases"`
	}
	if err := decode(op.request, &body, true); err != nil {
		return reply{}, err
	}
	var models any
	if body.ReadyModelIDs != nil {
		modelIDs, err := ids(*body.ReadyModelIDs)
		if err != nil {
			return reply{}, err
		}
		models = pq.Array(modelIDs)
	}
	changed, err := op.exec(`UPDATE gateway_nodes SET draining=COALESCE($2,draining),
		ready_model_ids=COALESCE($3,ready_model_ids),heartbeat_at=$4 WHERE id=$1 AND heartbeat_at IS NOT NULL`,
		op.actor.nodeID, body.Draining, models, op.now)
	if err != nil {
		return reply{}, err
	}
	if count, _ := changed.RowsAffected(); count == 0 {
		return reply{}, errState
	}
	for _, lease := range body.Leases {
		if !validID(lease.AttemptID) || lease.LeaseVersion <= 0 {
			return reply{}, invalid("Invalid heartbeat lease")
		}
		if _, err := op.exec(`UPDATE gateway_attempts a SET expires_at=$4
			FROM gateway_tasks t WHERE a.id=$1 AND a.node_id=$2 AND a.lease_version=$3
			AND a.reclaimed_at IS NULL AND t.attempt_id=a.id AND t.status='running'`,
			lease.AttemptID, op.actor.nodeID, lease.LeaseVersion, op.now.Add(op.gateway.leaseTTL)); err != nil {
			return reply{}, err
		}
	}
	return op.heartbeatReply()
}

func (op *operation) heartbeatReply() (reply, error) {
	n, err := op.node(op.actor.nodeID)
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(taskSelect+` WHERE a.node_id=$1 AND a.reclaimed_at IS NULL
		AND t.status IN ('running','cancelling') ORDER BY t.queue_order`, n.ID)
	if err != nil {
		return reply{}, err
	}
	tasks, err := collect(rows, scanTask)
	if err != nil {
		return reply{}, err
	}
	assignments := make([]assignment, 0, len(tasks))
	for _, t := range tasks {
		assignments = append(assignments, t.assignment())
	}
	return respond(200, nodeHeartbeat{
		Agent: n.Agent, Assignments: assignments,
		HeartbeatIntervalSeconds: int64(op.gateway.heartbeat / time.Second),
		LeaseTTLSeconds:          int64(op.gateway.leaseTTL / time.Second),
	}), nil
}

func (t taskState) assignment() assignment {
	a := assignment{
		TaskID: t.ID, AttemptID: t.Attempt.ID, LeaseVersion: t.Attempt.LeaseVersion,
		ExpiresAt: t.Attempt.ExpiresAt, CancelRequested: t.Status == "cancelling", ReasonCode: t.ReasonCode,
	}
	if !a.CancelRequested {
		a.AssignmentWork = &AssignmentWork{
			ProjectID: t.ProjectID, WorkspaceID: t.WorkspaceID, UserID: t.UserID, Capability: t.Capability,
			Input: t.Input, Background: t.Background, Tools: t.Tools, PolicyVersion: t.PolicyVersion,
			ResumeInput: t.ResumeInput, PriorResultRef: t.PriorResultRef, ModelID: t.ModelID, ModelRequests: t.ModelRequests,
		}
	}
	return a
}

func (n Node) eligible(p Project, t taskState) bool {
	return (n.Status == "online" || n.Status == "busy") &&
		slices.Contains(n.ProjectIDs, p.ID) && slices.Contains(p.Policy.ResourcePools, n.PoolID) &&
		slices.Contains(t.ResourcePools, n.PoolID) && slices.Contains(n.Capabilities, t.Capability)
}

func (n Node) canRunModel(modelID string, modelVersion int64) bool {
	return modelID == "" || (modelVersion > 0 && n.Mode == "managed" && slices.Contains(n.ReadyModelIDs, modelID))
}

func claimTask(op *operation) (reply, error) {
	var body struct {
		RequestID string          `json:"request_id"`
		TaskID    json.RawMessage `json:"task_id"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(body.RequestID) {
		return reply{}, invalid("Invalid claim request_id")
	}
	var requestedTaskID string
	if len(body.TaskID) != 0 {
		if err := json.Unmarshal(body.TaskID, &requestedTaskID); err != nil || !validID(requestedTaskID) {
			return reply{}, invalid("Invalid claim task_id")
		}
	}
	nodeID := op.actor.nodeID
	if _, err := op.exec(`INSERT INTO gateway_claim_requests (node_id,request_id,requested_task_id) VALUES ($1,$2,$3)
		ON CONFLICT (node_id,request_id) DO NOTHING`, nodeID, body.RequestID, requestedTaskID); err != nil {
		return reply{}, err
	}
	var recordedTaskID, taskID, attemptID string
	if err := op.row(`SELECT r.requested_task_id,COALESCE(a.task_id,''),COALESCE(a.id,'')
		FROM gateway_claim_requests r LEFT JOIN gateway_attempts a ON a.node_id=r.node_id AND a.claim_id=r.request_id
		WHERE r.node_id=$1 AND r.request_id=$2`, nodeID, body.RequestID).
		Scan(&recordedTaskID, &taskID, &attemptID); err != nil {
		return reply{}, err
	}
	if recordedTaskID != requestedTaskID {
		return reply{}, errConflict
	}
	if attemptID != "" {
		t, err := op.task(taskID)
		if err != nil {
			return reply{}, err
		}
		op.setTaskScope(t)
		if t.Status != "running" || t.Attempt == nil || t.Attempt.ID != attemptID {
			return reply{}, errStale
		}
		return claimed(t), nil
	}
	node, err := op.node(nodeID)
	if err != nil {
		return reply{}, err
	}
	if node.Status == "online" {
		rows, err := op.rows(taskSelect+` WHERE t.status='queued' AND t.project_id=ANY($1)
			AND t.capability=ANY($2) AND ($3='' OR t.id=$3) ORDER BY t.queue_order`,
			pq.Array(node.ProjectIDs), pq.Array(node.Capabilities), requestedTaskID)
		if err != nil {
			return reply{}, err
		}
		tasks, err := collect(rows, scanTask)
		if err != nil {
			return reply{}, err
		}
		for _, t := range tasks {
			p, err := op.project(t.ProjectID)
			if err != nil {
				return reply{}, err
			}
			if !node.eligible(p, t) || !budgetFits(p, t.ModelRequests) {
				continue
			}
			occupied, err := op.projectOccupied(p.ID)
			if err != nil {
				return reply{}, err
			}
			if occupied >= p.Policy.MaxConcurrency {
				continue
			}
			modelVersion, err := op.readyModelVersion(p.ID, t.ModelID)
			if err != nil {
				return reply{}, err
			}
			if !node.canRunModel(t.ModelID, modelVersion) {
				continue
			}
			return op.assign(t, node, body.RequestID, modelVersion)
		}
	}
	op.event.Action = ""
	return respond(204, nil), nil
}

func claimed(t taskState) reply {
	return respond(200, map[string]assignment{"assignment": t.assignment()})
}

func (op *operation) assign(t taskState, node Node, claimID string, modelVersion int64) (reply, error) {
	id, err := randomID("attempt-")
	if err != nil {
		return reply{}, err
	}
	version := int64(1)
	if t.Attempt != nil {
		version = t.Attempt.LeaseVersion + 1
	}
	expiry := op.now.Add(op.gateway.leaseTTL)
	if _, err := op.exec(`INSERT INTO gateway_attempts
		(id,task_id,node_id,pool_id,claim_id,lease_version,expires_at,model_version,model_reserved)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, t.ID, node.ID, node.PoolID, claimID, version,
		expiry, modelVersion, t.ModelRequests); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved+$2 WHERE id=$1`,
		t.ProjectID, t.ModelRequests); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status='running',reason_code='',attempt_id=$2,updated_at=$3 WHERE id=$1`,
		t.ID, id, op.now); err != nil {
		return reply{}, err
	}
	t.Status, t.ReasonCode, t.UpdatedAt = "running", "", op.now
	t.Attempt = &AttemptLease{ID: id, NodeID: node.ID, LeaseVersion: version, ExpiresAt: expiry}
	op.setTaskScope(t)
	return claimed(t), nil
}

func scanAttempt(row scanner) (attemptState, error) {
	var a attemptState
	var finishReply []byte
	err := row.Scan(&a.ID, &a.NodeID, &a.TaskID, &a.LeaseVersion, &a.ExpiresAt, &a.ModelVersion,
		&a.Reserved, &a.Used, &a.ReclaimedAt, &a.FinishHash, &finishReply)
	asUTC(&a.ExpiresAt)
	a.FinishReply = finishReply
	return a, missing(err)
}

const attemptSelect = `SELECT id,node_id,task_id,lease_version,expires_at,model_version,model_reserved,
	model_used,reclaimed_at,finish_hash,finish_response FROM gateway_attempts`

func (op *operation) ownedAttempt(version int64) (attemptState, taskState, error) {
	a, err := scanAttempt(op.row(attemptSelect+" WHERE id=$1 AND node_id=$2",
		op.request.PathValue("attempt_id"), op.actor.nodeID))
	if err != nil {
		return a, taskState{}, err
	}
	t, err := op.task(a.TaskID)
	if err != nil {
		return a, t, err
	}
	op.setTaskScope(t)
	op.event.AttemptID, op.event.NodeID = a.ID, a.NodeID
	if version != a.LeaseVersion {
		return a, t, errStale
	}
	return a, t, nil
}

func (op *operation) runningAttempt(a attemptState, t taskState) error {
	if t.Status == "cancelling" && t.ReasonCode == "policy_revoked" {
		return errPolicy
	}
	if a.ReclaimedAt != nil || t.Attempt == nil || t.Attempt.ID != a.ID ||
		t.Status != "running" || !a.ExpiresAt.After(op.now) {
		return errStale
	}
	return nil
}

func finishAttempt(op *operation) (reply, error) {
	var body struct {
		Version   int64  `json:"lease_version"`
		Status    string `json:"status"`
		Reclaimed bool   `json:"reclaimed"`
		ResultRef string `json:"result_ref"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Version <= 0 || !body.Reclaimed || (body.ResultRef != "" && !resultRef.MatchString(body.ResultRef)) {
		return reply{}, invalid("Invalid lease version, result reference or reclamation confirmation")
	}
	switch body.Status {
	case "succeeded", "failed", "waiting_input", "cancelled":
	default:
		return reply{}, invalid("Invalid completion status")
	}
	a, t, err := op.ownedAttempt(body.Version)
	if err != nil {
		return reply{}, err
	}
	hash := jsonHash(body)
	if a.ReclaimedAt != nil {
		if bytes.Equal(hash, a.FinishHash) {
			op.event.Action = ""
			return respond(200, a.FinishReply), nil
		}
		return reply{}, errStale
	}
	if t.Attempt == nil || t.Attempt.ID != a.ID {
		return reply{}, errStale
	}
	if t.Status == "cancelling" {
		if body.Status != "cancelled" {
			return reply{}, errStale
		}
	} else if err := op.runningAttempt(a, t); err != nil {
		return reply{}, err
	}
	switch body.Status {
	case "cancelled":
		if t.ReasonCode == "" {
			t.ReasonCode = "cancelled"
		}
		body.ResultRef = ""
	case "waiting_input":
		t.ReasonCode = "input_required"
	case "failed":
		t.ReasonCode = "execution_failed"
	}
	t.Status, t.ResultRef, t.UpdatedAt = body.Status, body.ResultRef, op.now
	data, _ := json.Marshal(t.Task)
	if _, err := op.exec(`UPDATE gateway_attempts SET reclaimed_at=$2,finish_hash=$3,finish_response=$4 WHERE id=$1`,
		a.ID, op.now, hash, data); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_projects SET model_reserved=model_reserved-$2,model_used=model_used+$3 WHERE id=$1`,
		t.ProjectID, a.Reserved, a.Used); err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_tasks SET status=$2,reason_code=$3,result_ref=$4,updated_at=$5 WHERE id=$1`,
		t.ID, t.Status, t.ReasonCode, t.ResultRef, t.UpdatedAt); err != nil {
		return reply{}, err
	}
	op.event.Outcome = t.Status
	return respond(200, t.Task), nil
}
