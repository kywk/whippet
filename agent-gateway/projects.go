package gateway

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

type Policy struct {
	WorkspaceIDs       []string `json:"workspace_ids"`
	Capabilities       []string `json:"capabilities"`
	Tools              []string `json:"tools"`
	ResourcePools      []string `json:"resource_pools"`
	ModelIDs           []string `json:"model_ids"`
	MaxConcurrency     int      `json:"max_concurrency"`
	ModelRequestBudget int64    `json:"model_request_budget"`
}

type Project struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	Background            string `json:"background"`
	PolicyVersion         int64  `json:"policy_version"`
	Limits                Policy `json:"limits"`
	Policy                Policy `json:"policy"`
	ModelRequestsUsed     int64  `json:"model_requests_used"`
	ModelRequestsReserved int64  `json:"model_requests_reserved"`
}

type Workspace struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
}

type ProjectKey struct {
	ID           string     `json:"id"`
	ProjectID    string     `json:"project_id"`
	Name         string     `json:"name"`
	Role         Role       `json:"role"`
	WorkspaceIDs []string   `json:"workspace_ids"`
	CreatedAt    time.Time  `json:"created_at"`
	RevokedAt    *time.Time `json:"revoked_at"`
}

func (g *Gateway) projectRoutes() {
	g.route("GET /v1/admin/projects", RoleProjectAdmin, "", listProjects)
	g.route("POST /v1/admin/projects", RolePlatformAdmin, "project.create", createProject)
	g.route("GET /v1/admin/projects/{project_id}", RoleProjectAdmin, "", getProject)
	g.route("PATCH /v1/admin/projects/{project_id}", RoleProjectAdmin, "project.update", updateProject)
	g.route("PUT /v1/admin/projects/{project_id}/policy", RoleProjectAdmin, "policy.update", updatePolicy)
	g.route("GET /v1/admin/projects/{project_id}/workspaces", RoleProjectAdmin, "", listWorkspaces)
	g.route("PUT /v1/admin/projects/{project_id}/workspaces/{workspace_id}", RoleProjectAdmin, "workspace.put", putWorkspace)
	g.route("GET /v1/admin/projects/{project_id}/keys", RoleProjectAdmin, "", listKeys)
	g.route("POST /v1/admin/projects/{project_id}/keys", RoleProjectAdmin, "key.issue", issueKey)
	g.route("POST /v1/admin/projects/{project_id}/keys/{key_id}/rotate", RoleProjectAdmin, "key.rotate", rotateKey)
	g.route("DELETE /v1/admin/projects/{project_id}/keys/{key_id}", RoleProjectAdmin, "key.revoke", revokeKey)
	g.route("GET /v1/admin/projects/{project_id}/models", RolePlatformAdmin, "", listModels)
	g.route("PUT /v1/admin/projects/{project_id}/models/{model_id}", RolePlatformAdmin, "model.put", putModel)
	g.route("GET /v1/admin/audit", RoleProjectAdmin, "", listAudit)
}

func normalizePolicy(p *Policy) error {
	if p.MaxConcurrency < 0 || p.ModelRequestBudget < 0 {
		return invalid("Policy quotas must be non-negative")
	}
	for _, values := range []*[]string{&p.WorkspaceIDs, &p.Capabilities, &p.Tools, &p.ResourcePools, &p.ModelIDs} {
		normalized, err := ids(*values)
		if err != nil {
			return err
		}
		*values = normalized
	}
	return nil
}

func (p Policy) within(ceiling Policy) bool {
	return subset(p.WorkspaceIDs, ceiling.WorkspaceIDs) && subset(p.Capabilities, ceiling.Capabilities) &&
		subset(p.Tools, ceiling.Tools) && subset(p.ResourcePools, ceiling.ResourcePools) &&
		subset(p.ModelIDs, ceiling.ModelIDs) && p.MaxConcurrency <= ceiling.MaxConcurrency &&
		p.ModelRequestBudget <= ceiling.ModelRequestBudget
}

const projectFields = `id,name,background,policy_version,limits,policy,model_used,model_reserved`

func scanProject(row scanner) (Project, error) {
	var p Project
	var limits, policy []byte
	if err := row.Scan(&p.ID, &p.Name, &p.Background, &p.PolicyVersion, &limits, &policy,
		&p.ModelRequestsUsed, &p.ModelRequestsReserved); err != nil {
		return p, missing(err)
	}
	if err := json.Unmarshal(limits, &p.Limits); err != nil {
		return p, err
	}
	return p, json.Unmarshal(policy, &p.Policy)
}

func (op *operation) project(id string) (Project, error) {
	return scanProject(op.row("SELECT "+projectFields+" FROM gateway_projects WHERE id=$1", id))
}

func (op *operation) managedProject() (Project, error) {
	id := op.request.PathValue("project_id")
	if op.actor.Role != RolePlatformAdmin && op.actor.ProjectID != id {
		return Project{}, errNotFound
	}
	p, err := op.project(id)
	if err == nil {
		op.event.ProjectID, op.event.PolicyVersion = p.ID, p.PolicyVersion
	}
	return p, err
}

func (op *operation) projectFilter() (string, error) {
	id := op.request.URL.Query().Get("project_id")
	if op.actor.Role == RoleProjectAdmin {
		if id != "" && id != op.actor.ProjectID {
			return "", errNotFound
		}
		if !validID(op.actor.ProjectID) {
			return "", errNotFound
		}
		return op.actor.ProjectID, nil
	}
	if id != "" && !validID(id) {
		return "", invalid("Invalid project_id")
	}
	return id, nil
}

func listProjects(op *operation) (reply, error) {
	id, err := op.projectFilter()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+projectFields+" FROM gateway_projects WHERE ($1='' OR id=$1) ORDER BY id", id)
	if err != nil {
		return reply{}, err
	}
	projects, err := collect(rows, scanProject)
	return respond(200, map[string][]Project{"projects": projects}), err
}

func createProject(op *operation) (reply, error) {
	var body struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Background string `json:"background"`
		Limits     Policy `json:"limits"`
		Policy     Policy `json:"policy"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	p := Project{ID: body.ID, Name: body.Name, Background: body.Background,
		Limits: body.Limits, Policy: body.Policy, PolicyVersion: 1}
	if !validID(p.ID) || !validLabel(p.Name, 256) || len(p.Background) > 32768 || strings.ContainsRune(p.Background, 0) {
		return reply{}, invalid("Invalid project id, name or background")
	}
	if err := normalizePolicy(&p.Limits); err != nil {
		return reply{}, err
	}
	if err := normalizePolicy(&p.Policy); err != nil {
		return reply{}, err
	}
	if !p.Policy.within(p.Limits) {
		return reply{}, errPolicy
	}
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	result, err := op.exec(`INSERT INTO gateway_projects (id,name,background,policy_version,limits,policy)
		VALUES ($1,$2,$3,1,$4,$5) ON CONFLICT (id) DO NOTHING`, p.ID, p.Name, p.Background, limits, policy)
	if err != nil {
		return reply{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return reply{}, errState
	}
	op.event.ProjectID, op.event.PolicyVersion = p.ID, p.PolicyVersion
	return respond(201, p), op.recordPolicy(p)
}

func getProject(op *operation) (reply, error) {
	p, err := op.managedProject()
	return respond(200, p), err
}

func updateProject(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Name       *string `json:"name"`
		Background *string `json:"background"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Name != nil {
		p.Name = *body.Name
	}
	if body.Background != nil {
		p.Background = *body.Background
	}
	if !validLabel(p.Name, 256) || len(p.Background) > 32768 || strings.ContainsRune(p.Background, 0) {
		return reply{}, invalid("Invalid project name or background")
	}
	_, err = op.exec(`UPDATE gateway_projects SET name=$2,background=$3 WHERE id=$1`, p.ID, p.Name, p.Background)
	return respond(200, p), err
}

func updatePolicy(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		ExpectedVersion int64   `json:"expected_version"`
		Policy          *Policy `json:"policy"`
		Limits          *Policy `json:"limits"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.ExpectedVersion <= 0 || body.Policy == nil {
		return reply{}, invalid("expected_version and policy are required")
	}
	if body.ExpectedVersion != p.PolicyVersion {
		return reply{}, errVersion
	}
	if body.Limits != nil {
		if op.actor.Role != RolePlatformAdmin {
			return reply{}, errForbidden
		}
		p.Limits = *body.Limits
	}
	p.Policy = *body.Policy
	if err := normalizePolicy(&p.Policy); err != nil {
		return reply{}, err
	}
	if err := normalizePolicy(&p.Limits); err != nil {
		return reply{}, err
	}
	if !p.Policy.within(p.Limits) {
		return reply{}, errPolicy
	}
	p.PolicyVersion++
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	if _, err := op.exec(`UPDATE gateway_projects SET policy_version=$2,limits=$3,policy=$4 WHERE id=$1`,
		p.ID, p.PolicyVersion, limits, policy); err != nil {
		return reply{}, err
	}
	op.event.PolicyVersion = p.PolicyVersion
	if err := op.recordPolicy(p); err != nil {
		return reply{}, err
	}
	return respond(200, p), op.expire()
}

func (op *operation) recordPolicy(p Project) error {
	limits, _ := json.Marshal(p.Limits)
	policy, _ := json.Marshal(p.Policy)
	_, err := op.exec(`INSERT INTO gateway_policy_versions (project_id,version,limits,policy)
		VALUES ($1,$2,$3,$4)`, p.ID, p.PolicyVersion, limits, policy)
	return err
}

func scanWorkspace(row scanner) (Workspace, error) {
	var w Workspace
	err := row.Scan(&w.ID, &w.ProjectID, &w.Name, &w.Enabled)
	return w, missing(err)
}

func listWorkspaces(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows(`SELECT id,project_id,name,enabled FROM gateway_workspaces
		WHERE project_id=$1 ORDER BY id`, p.ID)
	if err != nil {
		return reply{}, err
	}
	workspaces, err := collect(rows, scanWorkspace)
	return respond(200, map[string][]Workspace{"workspaces": workspaces}), err
}

func putWorkspace(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	w := Workspace{ID: op.request.PathValue("workspace_id"), ProjectID: p.ID}
	var body struct {
		Name    string `json:"name"`
		Enabled *bool  `json:"enabled"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if !validID(w.ID) || !validLabel(body.Name, 256) || body.Enabled == nil {
		return reply{}, invalid("Invalid workspace id, name or enabled state")
	}
	if op.actor.Role != RolePlatformAdmin && !slices.Contains(p.Limits.WorkspaceIDs, w.ID) {
		return reply{}, errNotFound
	}
	w.Name, w.Enabled = body.Name, *body.Enabled
	op.event.WorkspaceID = w.ID
	if _, err := op.exec(`INSERT INTO gateway_workspaces (id,project_id,name,enabled) VALUES ($1,$2,$3,$4)
		ON CONFLICT (project_id,id) DO UPDATE SET name=excluded.name,enabled=excluded.enabled`,
		w.ID, w.ProjectID, w.Name, w.Enabled); err != nil {
		return reply{}, err
	}
	return respond(200, w), op.expire()
}

func (op *operation) workspace(id string, cleanup bool) (Project, error) {
	if !slices.Contains(op.actor.WorkspaceIDs, id) {
		return Project{}, errNotFound
	}
	p, err := op.project(op.actor.ProjectID)
	if err != nil {
		return p, err
	}
	var enabled bool
	if err := op.row(`SELECT enabled FROM gateway_workspaces WHERE project_id=$1 AND id=$2`, p.ID, id).Scan(&enabled); err != nil {
		return p, missing(err)
	}
	if !cleanup && (!enabled || !slices.Contains(p.Policy.WorkspaceIDs, id)) {
		return p, errNotFound
	}
	op.event.WorkspaceID, op.event.PolicyVersion = id, p.PolicyVersion
	return p, nil
}

const keyFields = `id,project_id,name,role,workspace_ids,created_at,revoked_at`

func scanKey(row scanner) (ProjectKey, error) {
	var k ProjectKey
	err := row.Scan(&k.ID, &k.ProjectID, &k.Name, &k.Role, pq.Array(&k.WorkspaceIDs), &k.CreatedAt, &k.RevokedAt)
	asUTC(&k.CreatedAt)
	asUTC(k.RevokedAt)
	return k, missing(err)
}

func listKeys(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	rows, err := op.rows("SELECT "+keyFields+" FROM gateway_keys WHERE project_id=$1 ORDER BY created_at,id", p.ID)
	if err != nil {
		return reply{}, err
	}
	keys, err := collect(rows, scanKey)
	return respond(200, map[string][]ProjectKey{"keys": keys}), err
}

func issueKey(op *operation) (reply, error) {
	p, err := op.managedProject()
	if err != nil {
		return reply{}, err
	}
	var body struct {
		Name         string   `json:"name"`
		Role         Role     `json:"role"`
		WorkspaceIDs []string `json:"workspace_ids"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Role == "" {
		body.Role = RoleProject
	}
	if !validLabel(body.Name, 256) || (body.Role != RoleProject && body.Role != RoleProjectAdmin) {
		return reply{}, invalid("Invalid key name or role")
	}
	if body.Role == RoleProjectAdmin && op.actor.Role != RolePlatformAdmin {
		return reply{}, errForbidden
	}
	workspaces, err := ids(body.WorkspaceIDs)
	if err != nil {
		return reply{}, err
	}
	return op.saveKey(p, ProjectKey{ProjectID: p.ID, Name: body.Name, Role: body.Role, WorkspaceIDs: workspaces})
}

func (op *operation) manageKey() (Project, ProjectKey, error) {
	p, err := op.managedProject()
	if err != nil {
		return p, ProjectKey{}, err
	}
	key, err := scanKey(op.row("SELECT "+keyFields+" FROM gateway_keys WHERE project_id=$1 AND id=$2",
		p.ID, op.request.PathValue("key_id")))
	if err == nil && key.Role == RoleProjectAdmin && op.actor.Role != RolePlatformAdmin {
		err = errForbidden
	}
	return p, key, err
}

func rotateKey(op *operation) (reply, error) {
	p, key, err := op.manageKey()
	if err != nil {
		return reply{}, err
	}
	if err := decode(op.request, &struct{}{}, true); err != nil {
		return reply{}, err
	}
	if key.RevokedAt != nil {
		return reply{}, errState
	}
	return op.saveKey(p, key)
}

func (op *operation) saveKey(p Project, key ProjectKey) (reply, error) {
	if !subset(key.WorkspaceIDs, p.Limits.WorkspaceIDs) {
		return reply{}, errPolicy
	}
	if (key.Role == RoleProject && len(key.WorkspaceIDs) == 0) ||
		(key.Role == RoleProjectAdmin && len(key.WorkspaceIDs) != 0) {
		return reply{}, invalid("Consumer keys require workspace_ids and admin keys use project scope")
	}
	var count int
	if err := op.row(`SELECT count(*) FROM gateway_workspaces WHERE project_id=$1 AND id=ANY($2)`,
		p.ID, pq.Array(key.WorkspaceIDs)).Scan(&count); err != nil {
		return reply{}, err
	}
	if count != len(key.WorkspaceIDs) {
		return reply{}, errNotFound
	}
	id, err := randomID("key-")
	if err != nil {
		return reply{}, err
	}
	token, err := randomID("gw_project_")
	if err != nil {
		return reply{}, err
	}
	key.ID, key.CreatedAt = id, op.now
	if _, err := op.exec(`INSERT INTO gateway_keys (id,project_id,name,role,workspace_ids,token_hash,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, key.ID, key.ProjectID, key.Name, key.Role, pq.Array(key.WorkspaceIDs),
		tokenHash(token), key.CreatedAt); err != nil {
		return reply{}, err
	}
	return respond(201, struct {
		Key   ProjectKey `json:"key"`
		Token string     `json:"token"`
	}{key, token}), nil
}

func revokeKey(op *operation) (reply, error) {
	_, key, err := op.manageKey()
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`UPDATE gateway_keys SET revoked_at=$2 WHERE id=$1 AND revoked_at IS NULL`, key.ID, op.now); err != nil {
		return reply{}, err
	}
	return respond(204, nil), op.expire()
}

func nilID(id string) any {
	if id == "" {
		return nil
	}
	return id
}
