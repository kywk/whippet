package httpapi

import (
	"context"
	"net/http"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
)

// AgentExecution is the workspace execution policy and probe service
// (agentaccess.Service). Only workspace managers reach it through the Web
// session; Agents and MCP tokens have no route here.
type AgentExecution interface {
	GetExecutionPolicy(ctx context.Context, workspaceID, instanceID string) (agentaccess.ExecutionPolicy, error)
	PutExecutionPolicy(ctx context.Context, actor agentaccess.Actor, workspaceID, instanceID string, in agentaccess.ExecutionPolicyInput) (agentaccess.ExecutionPolicy, error)
	InstanceInWorkspace(ctx context.Context, workspaceID, instanceID string) error
	StartProbe(ctx context.Context, actor agentaccess.Actor, workspaceID, instanceID string) (agentaccess.ProbeView, error)
	GetProbe(ctx context.Context, workspaceID, instanceID, probeID string) (agentaccess.ProbeView, error)
	LatestProbe(ctx context.Context, workspaceID, instanceID string) (agentaccess.ProbeView, error)
	Eligibility(ctx context.Context, workspaceID, instanceID string, stage agentaccess.Stage) (agentaccess.Eligibility, error)
}

func (a *API) WithAgentExecution(e AgentExecution) *API {
	a.agentExecution = e
	return a
}

func (a *API) registerAgentExecutionRoutes(mux *http.ServeMux) {
	if a.agentExecution == nil || a.agentAdmin == nil || a.agentAdmin.Admin == nil {
		return
	}
	ws := func(next http.HandlerFunc) http.HandlerFunc {
		return a.workspaceAPI(workspaceByID, core.ManageSettings, next)
	}
	handle := func(p string, next http.HandlerFunc) { mux.Handle(p, boundedRequest(ws(next))) }
	handle("GET /api/workspaces/{id}/agent-execution/{instanceId}", a.executionGet)
	handle("PUT /api/workspaces/{id}/agent-execution/{instanceId}", a.executionPut)
	handle("POST /api/workspaces/{id}/agent-execution/{instanceId}/probe", a.executionProbeStart)
	handle("GET /api/workspaces/{id}/agent-execution/{instanceId}/probe/{probeId}", a.executionProbeGet)
}

func (a *API) executionIDs(r *http.Request) (string, string) {
	return core.WorkspaceGrantFromContext(r.Context()).WorkspaceID, r.PathValue("instanceId")
}

func (a *API) executionGet(w http.ResponseWriter, r *http.Request) {
	wsID, inst := a.executionIDs(r)
	svc := a.agentExecution
	if err := svc.InstanceInWorkspace(r.Context(), wsID, inst); err != nil {
		a.failAgent(w, err)
		return
	}
	out := map[string]any{"configured": true}
	pol, err := svc.GetExecutionPolicy(r.Context(), wsID, inst)
	if agentaccess.CodeOf(err) == "not_found" {
		out["configured"] = false
		pol = agentaccess.ExecutionPolicy{WorkspaceID: wsID, InstanceID: inst, Directory: agentaccess.Directory{Mode: "isolated", Access: "read_write"},
			Origins: []string{}, SiteChecks: []agentaccess.SiteCheck{}, Stages: []agentaccess.Stage{}, Accounts: []agentaccess.ExecAccount{}}
	} else if err != nil {
		a.failAgent(w, err)
		return
	}
	out["policy"] = pol
	elig := []agentaccess.Eligibility{}
	for _, st := range agentaccess.Stages {
		e, err := svc.Eligibility(r.Context(), wsID, inst, st)
		if err != nil {
			a.failAgent(w, err)
			return
		}
		elig = append(elig, e)
	}
	out["eligibility"] = elig
	if p, err := svc.LatestProbe(r.Context(), wsID, inst); err == nil {
		out["latestProbe"] = p
	} else if agentaccess.CodeOf(err) != "not_found" {
		a.failAgent(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (a *API) executionPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID               string                    `json:"requestId"`
		ExpectedRevision        *int64                    `json:"expectedRevision"`
		Directory               agentaccess.Directory     `json:"directory"`
		Origins                 []string                  `json:"origins"`
		SiteChecks              []agentaccess.SiteCheck   `json:"siteChecks"`
		Stages                  []agentaccess.Stage       `json:"stages"`
		Accounts                []agentaccess.ExecAccount `json:"accounts"`
		RequireManagedRecheck   bool                      `json:"requireManagedRecheck"`
		ConfirmDirectDisclosure bool                      `json:"confirmDirectDisclosure"`
	}
	raw, err := readAgentBody(w, r, &body)
	if err != nil || !validRequestID(body.RequestID) || body.ExpectedRevision == nil {
		a.fail(w, core.ErrInvalid)
		return
	}
	wsID, inst := a.executionIDs(r)
	in := agentaccess.ExecutionPolicyInput{ExpectedRevision: *body.ExpectedRevision, Directory: body.Directory, Origins: body.Origins, SiteChecks: body.SiteChecks,
		Stages: body.Stages, Accounts: body.Accounts, RequireManagedRecheck: body.RequireManagedRecheck, ConfirmDirectDisclosure: body.ConfirmDirectDisclosure}
	err = a.replay(w, r, wsID, "put-execution", inst, body.RequestID, raw, func() (int, any, error) {
		p, err := a.agentExecution.PutExecutionPolicy(r.Context(), agentActor(r, true), wsID, inst, in)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, p, nil
	})
	if err != nil {
		a.failAgent(w, err)
	}
}

func (a *API) executionProbeStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RequestID string `json:"requestId"`
	}
	raw, err := readAgentBody(w, r, &body)
	if err != nil || !validRequestID(body.RequestID) {
		a.fail(w, core.ErrInvalid)
		return
	}
	wsID, inst := a.executionIDs(r)
	err = a.replay(w, r, wsID, "probe-execution", inst, body.RequestID, raw, func() (int, any, error) {
		v, err := a.agentExecution.StartProbe(r.Context(), agentActor(r, true), wsID, inst)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusAccepted, map[string]any{"probeId": v.ID, "status": v.Status, "expiresAt": v.ExpiresAt, "scopeRevision": v.ScopeRevision}, nil
	})
	if err != nil {
		a.failAgent(w, err)
	}
}

func (a *API) executionProbeGet(w http.ResponseWriter, r *http.Request) {
	wsID, inst := a.executionIDs(r)
	v, err := a.agentExecution.GetProbe(r.Context(), wsID, inst, r.PathValue("probeId"))
	if err != nil {
		a.failAgent(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v)
}
