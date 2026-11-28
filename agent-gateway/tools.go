package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

type ToolGrant struct {
	ID          string    `json:"grant_id"`
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	TaskID      string    `json:"task_id"`
	AttemptID   string    `json:"attempt_id"`
	ToolID      string    `json:"tool_id"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func toolGrant(t taskState, a attemptState, id, tool string, expiry time.Time) ToolGrant {
	return ToolGrant{
		ID: id, ToolID: tool, AttemptID: a.ID, TaskID: t.ID, ProjectID: t.ProjectID,
		WorkspaceID: t.WorkspaceID, UserID: t.UserID, ExpiresAt: expiry.UTC(),
	}
}

func grantTool(op *operation) (reply, error) {
	var body struct {
		Version   int64           `json:"lease_version"`
		CallID    string          `json:"call_id"`
		ToolID    string          `json:"tool_id"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	if body.Version <= 0 || !validID(body.CallID) || !validID(body.ToolID) {
		return reply{}, invalid("Invalid tool, call id or lease version")
	}
	args, err := canonicalJSON(body.Arguments)
	if err != nil {
		return reply{}, err
	}
	a, t, err := op.ownedAttempt(body.Version)
	if err != nil {
		return reply{}, err
	}
	op.event.ToolID = body.ToolID
	if err := op.runningAttempt(a, t); err != nil {
		return reply{}, err
	}
	if !slices.Contains(t.Tools, body.ToolID) {
		return reply{}, errPolicy
	}
	hash := jsonHash(args)
	var id, tool string
	var existingHash []byte
	var expiry time.Time
	err = op.row(`SELECT id,tool_id,args_hash,expires_at FROM gateway_tool_grants WHERE attempt_id=$1 AND call_id=$2`,
		a.ID, body.CallID).Scan(&id, &tool, &existingHash, &expiry)
	if err == nil {
		if body.ToolID != tool || !bytes.Equal(hash, existingHash) {
			return reply{}, errConflict
		}
		if !expiry.After(op.now) {
			return reply{}, errStale
		}
		return respond(200, toolGrant(t, a, id, tool, expiry)), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply{}, err
	}
	id, err = randomID("grant-")
	if err != nil {
		return reply{}, err
	}
	if _, err := op.exec(`INSERT INTO gateway_tool_grants (id,attempt_id,call_id,tool_id,args_hash,expires_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, id, a.ID, body.CallID, body.ToolID, hash, a.ExpiresAt); err != nil {
		return reply{}, err
	}
	return respond(200, toolGrant(t, a, id, body.ToolID, a.ExpiresAt)), nil
}

func consumeGrant(op *operation) (reply, error) {
	var body struct {
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := decode(op.request, &body, false); err != nil {
		return reply{}, err
	}
	args, err := canonicalJSON(body.Arguments)
	if err != nil {
		return reply{}, err
	}
	id := op.request.PathValue("id")
	var attemptID, taskID, workspaceID, tool string
	var hash []byte
	var expiry time.Time
	var used *time.Time
	if err := op.row(`SELECT a.id,t.id,t.workspace_id,g.tool_id,g.args_hash,g.expires_at,g.used_at
		FROM gateway_tool_grants g JOIN gateway_attempts a ON a.id=g.attempt_id JOIN gateway_tasks t ON t.id=a.task_id
		WHERE g.id=$1 AND t.project_id=$2 AND t.user_id=$3`, id, op.actor.ProjectID, op.actor.UserID).
		Scan(&attemptID, &taskID, &workspaceID, &tool, &hash, &expiry, &used); err != nil {
		return reply{}, missing(err)
	}
	if _, err := op.workspace(workspaceID, false); err != nil {
		return reply{}, err
	}
	t, err := op.task(taskID)
	if err != nil {
		return reply{}, err
	}
	a, err := scanAttempt(op.row(attemptSelect+" WHERE id=$1", attemptID))
	if err != nil {
		return reply{}, err
	}
	op.setTaskScope(t)
	op.event.AttemptID, op.event.NodeID, op.event.ToolID = a.ID, a.NodeID, tool
	if err := op.runningAttempt(a, t); err != nil {
		return reply{}, err
	}
	if !expiry.After(op.now) {
		return reply{}, errStale
	}
	if used != nil {
		return reply{}, errState
	}
	if !bytes.Equal(hash, jsonHash(args)) {
		return reply{}, errConflict
	}
	if _, err := op.exec("UPDATE gateway_tool_grants SET used_at=$2 WHERE id=$1", id, op.now); err != nil {
		return reply{}, err
	}
	return respond(200, toolGrant(t, a, id, tool, expiry)), nil
}
