package server

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

type teamAuditRequest struct {
	RequestID    string `json:"requestId"`
	WorkspaceID  string `json:"workspaceId"`
	SupervisorID string `json:"supervisorId"`
	WorkerID     string `json:"workerId"`
	RunID        string `json:"runId"`
	AttemptID    string `json:"attemptId"`
	Version      int    `json:"expectedAssignmentVersion"`
}

func teamAuditDetails(raw []byte) teamAuditRequest {
	var item teamAuditRequest
	if json.Unmarshal(raw, &item) != nil {
		return teamAuditRequest{}
	}
	return item
}

func auditUUID(value string) *string {
	if !ValidID(value) {
		return nil
	}
	return stringPointer(strings.ToLower(value))
}

func (d teamAuditRequest) refs() teamAuditRefs {
	refs := teamAuditRefs{supervisor: auditUUID(d.SupervisorID), worker: auditUUID(d.WorkerID), run: auditUUID(d.RunID), attempt: auditUUID(d.AttemptID)}
	if validTeamVersion(d.Version) {
		refs.version = &d.Version
	}
	return refs
}

func (a *API) recordTeamDenial(ctx context.Context, p *Postgres, entry managementAudit, code string) {
	outcome := "denied"
	if code == "internal_error" || code == "secrets_unavailable" {
		outcome = "failed"
	}
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer done()
	if err := entry.record(ctx, p.DB, outcome, &code); err != nil {
		a.log.Warn("team audit failed", "action", entry.action, "code", code)
	}
}

func teamWorkerAudit(w teamWorker, action string, request *string) managementAudit {
	return managementAudit{actorKind: "worker", actorID: w.ID, action: action, target: "worker", targetID: w.ID,
		workspace: &w.WorkspaceID, requestID: request, team: teamAuditRefs{supervisor: w.SupervisorID, worker: &w.ID, version: &w.AssignmentVersion}}
}

func (a *API) recordTeamWorkerDenial(ctx context.Context, p *Postgres, token AgentToken, action, code string, details teamAuditRequest) {
	entry := managementAudit{actorKind: "worker", actorID: token.TeamWorkerID, action: action, target: "worker",
		targetID: token.TeamWorkerID, workspace: &token.WorkspaceID, requestID: auditUUID(details.RequestID), team: details.refs()}
	entry.team.worker = &token.TeamWorkerID
	a.recordTeamDenial(ctx, p, entry, code)
}
