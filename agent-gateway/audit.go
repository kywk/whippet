package gateway

import (
	"strconv"
	"time"
)

type AuditEvent struct {
	ID            int64     `json:"id"`
	At            time.Time `json:"at"`
	Action        string    `json:"action"`
	Outcome       string    `json:"outcome"`
	ProjectID     string    `json:"project_id,omitempty"`
	WorkspaceID   string    `json:"workspace_id,omitempty"`
	UserID        string    `json:"user_id,omitempty"`
	TaskID        string    `json:"task_id,omitempty"`
	AttemptID     string    `json:"attempt_id,omitempty"`
	NodeID        string    `json:"node_id,omitempty"`
	ToolID        string    `json:"tool_id,omitempty"`
	PolicyVersion int64     `json:"policy_version,omitempty"`
}

const auditFields = `at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version`

func (op *operation) audit(e AuditEvent) error {
	_, err := op.exec("INSERT INTO gateway_audit ("+auditFields+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)",
		e.At, e.Action, e.Outcome, e.ProjectID, e.WorkspaceID, e.UserID, e.TaskID, e.AttemptID,
		e.NodeID, e.ToolID, e.PolicyVersion)
	return err
}

func listAudit(op *operation) (reply, error) {
	p, err := op.projectFilter()
	if err != nil {
		return reply{}, err
	}
	var after int64
	limit := int64(50)
	query := op.request.URL.Query()
	if raw := query.Get("after_id"); raw != "" {
		after, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || after < 0 {
			return reply{}, invalid("Invalid after_id")
		}
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || limit < 1 || limit > 200 {
			return reply{}, invalid("Invalid limit")
		}
	}
	rows, err := op.rows("SELECT id,"+auditFields+` FROM gateway_audit
		WHERE id>$1 AND ($2='' OR project_id=$2) ORDER BY id LIMIT $3`, after, p, limit)
	if err != nil {
		return reply{}, err
	}
	events, err := collect(rows, func(row scanner) (AuditEvent, error) {
		var e AuditEvent
		err := row.Scan(&e.ID, &e.At, &e.Action, &e.Outcome, &e.ProjectID, &e.WorkspaceID, &e.UserID,
			&e.TaskID, &e.AttemptID, &e.NodeID, &e.ToolID, &e.PolicyVersion)
		asUTC(&e.At)
		return e, err
	})
	return respond(200, map[string][]AuditEvent{"events": events}), err
}
