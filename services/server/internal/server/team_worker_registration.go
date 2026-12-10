package server

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

type teamClaimKey struct {
	RunID     string `json:"runId"`
	AttemptID string `json:"attemptId"`
	LeaseID   string `json:"leaseId"`
}

type teamWorkerRegisterRequest struct {
	Version      int                    `json:"version"`
	RequestID    string                 `json:"requestId"`
	Capabilities teamWorkerCapabilities `json:"capabilities"`
	Attempt      *teamClaimKey          `json:"attempt"`
}

type teamWorkerHeartbeatRequest struct {
	RegistrationID string        `json:"registrationId"`
	Sequence       int           `json:"sequence"`
	Attempt        *teamClaimKey `json:"attempt"`
	Stopped        bool          `json:"stopped"`
}

type teamWorkerDirective struct {
	teamClaimKey
	Action string `json:"action"`
}

type teamWorkerRegistrationReply struct {
	WorkerID            string               `json:"workerId"`
	RegistrationID      string               `json:"registrationId"`
	AssignmentVersion   int                  `json:"assignmentVersion"`
	ExpiresAt           time.Time            `json:"expiresAt"`
	HeartbeatIntervalMS int                  `json:"heartbeatIntervalMs"`
	Directive           *teamWorkerDirective `json:"directive"`
}

func (k *teamClaimKey) normalize() bool {
	if k == nil {
		return true
	}
	k.RunID, k.AttemptID, k.LeaseID = strings.ToLower(k.RunID), strings.ToLower(k.AttemptID), strings.ToLower(k.LeaseID)
	return validExternalIDs(k.RunID, k.AttemptID, k.LeaseID)
}

func lockTeamWorkerToken(ctx context.Context, tx *sql.Tx, token AgentToken) (teamWorker, bool, error) {
	w, err := readTeamWorker(ctx, tx, token.TeamWorkerID, true)
	if err != nil {
		return w, false, err
	}
	if w.Origin.Kind != "external" || w.WorkspaceID != token.WorkspaceID || stringValue(w.tokenID) != token.ID {
		return w, false, ErrNotFound
	}
	var paused bool
	err = tx.QueryRowContext(ctx, `SELECT claim_paused FROM agent_tokens WHERE id=$1 AND workspace_id=$2 AND team_worker_id=$3
 AND revoked_at IS NULL FOR SHARE`, token.ID, token.WorkspaceID, w.ID).Scan(&paused)
	return w, paused, dbError(err)
}

func (p *Postgres) reconcileTeamWorkerClaim(ctx context.Context, tx *sql.Tx, token AgentToken, attempt *teamClaimKey, stopped bool, delivered *string) (*teamWorkerDirective, bool, error) {
	if attempt == nil {
		var key teamClaimKey
		var status string
		err := tx.QueryRowContext(ctx, `SELECT c.run_id,c.attempt_id,c.lease_id,r.status FROM external_author_claims c
 JOIN team_dispatches d ON d.attempt_id=c.attempt_id JOIN runs r ON r.id=c.run_id AND r.attempt_id=c.attempt_id
 WHERE d.worker_id=$1 AND c.token_id=$2 AND c.workspace_id=$3 AND c.state='active'
 AND c.expires_at>clock_timestamp() AND c.deadline_at>clock_timestamp()`, token.TeamWorkerID, token.ID, token.WorkspaceID).
			Scan(&key.RunID, &key.AttemptID, &key.LeaseID, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, true, nil
		}
		if err != nil || status != "cancelling" {
			return nil, false, err
		}
		return &teamWorkerDirective{key, "cancel"}, false, nil
	}
	c, err := p.lockExternalClaim(ctx, tx, token, attempt.RunID, attempt.AttemptID, attempt.LeaseID)
	if err != nil {
		return nil, false, err
	}
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1 AND attempt_id=$2 FOR UPDATE`, c.RunID, c.AttemptID).Scan(&status); err != nil {
		return nil, false, dbError(err)
	}
	live := c.State == "active" && time.Now().Before(c.ExpiresAt) && time.Now().Before(c.DeadlineAt)
	if stopped {
		if stringValue(delivered) != attempt.AttemptID {
			return nil, false, errTeamStaleAttempt
		}
		if status == "cancelled" && c.State == "cancelled" {
			return nil, true, nil
		}
		if !live || status != "cancelling" {
			return nil, false, errTeamStaleAttempt
		}
		err = finishTeamExternalAttempt(ctx, tx, c, true, "cancelled", "worker", token.TeamWorkerID, "team_worker_heartbeat")
		return nil, err == nil, err
	}
	if live && status == "cancelling" {
		return &teamWorkerDirective{*attempt, "cancel"}, false, nil
	}
	if live && status == "running" {
		return &teamWorkerDirective{*attempt, "continue"}, true, nil
	}
	return &teamWorkerDirective{*attempt, "discard"}, false, nil
}

func (p *Postgres) registerTeamWorker(ctx context.Context, token AgentToken, req teamWorkerRegisterRequest) (teamWorkerRegistrationReply, error) {
	req.RequestID = strings.ToLower(req.RequestID)
	caps := req.Capabilities
	if req.Version != 1 || !ValidID(req.RequestID) || !slices.Contains(teamEngines, caps.Engine) ||
		!slices.Equal(caps.RunKinds, []string{"author"}) || !validTeamEnum(caps.SkillIDs, managementPrimarySkills) || !req.Attempt.normalize() {
		return teamWorkerRegistrationReply{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	defer tx.Rollback()
	status, err := lockWorkspaceWorkStatus(ctx, tx, token.WorkspaceID)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	if status == workspaceArchived {
		return teamWorkerRegistrationReply{}, errWorkspaceArchived
	}
	w, _, err := lockTeamWorkerToken(ctx, tx, token)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	receipt := teamRequest{"worker", w.ID, w.WorkspaceID, "team_worker_register", req.RequestID}
	id, digest, err := receipt.lookup(ctx, tx, req)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	var expires time.Time
	if id != "" {
		reg, err := readTeamWorkerRegistration(ctx, tx, w.ID)
		if errors.Is(err, ErrNotFound) || err == nil && (reg.id != id || reg.tokenID != token.ID || !time.Now().Before(reg.expiresAt)) {
			return teamWorkerRegistrationReply{}, errTeamRegistration
		}
		if err != nil {
			return teamWorkerRegistrationReply{}, err
		}
		expires = reg.expiresAt.UTC()
	} else {
		id, expires = NewID(), time.Now().UTC().Add(teamRegistrationLifetime)
		_, err = tx.ExecContext(ctx, `INSERT INTO team_worker_registrations(worker_id,token_id,registration_id,capabilities,expires_at)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(worker_id) DO UPDATE SET token_id=EXCLUDED.token_id,
 registration_id=EXCLUDED.registration_id,capabilities=EXCLUDED.capabilities,expires_at=EXCLUDED.expires_at,
 sequence=0,reconciled=false,heartbeat_fingerprint=NULL,heartbeat_receipt=NULL,cancel_attempt_id=NULL`, w.ID, token.ID, id, jsonText(caps), expires)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE team_workers SET last_activity_at=clock_timestamp() WHERE id=$1`, w.ID)
		}
		if err == nil {
			err = receipt.save(ctx, tx, digest, id)
		}
		if err == nil {
			err = teamWorkerAudit(w, "team_worker_register", &req.RequestID).record(ctx, tx, "succeeded", nil)
		}
		if err != nil {
			return teamWorkerRegistrationReply{}, err
		}
	}
	directive, _, err := p.reconcileTeamWorkerClaim(ctx, tx, token, req.Attempt, false, nil)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	if directive != nil && directive.Action == "cancel" {
		if _, err = tx.ExecContext(ctx, `UPDATE team_worker_registrations SET cancel_attempt_id=$2 WHERE worker_id=$1`, w.ID, directive.AttemptID); err != nil {
			return teamWorkerRegistrationReply{}, err
		}
	}
	return teamWorkerRegistrationReply{w.ID, id, w.AssignmentVersion, expires, 30000, directive}, tx.Commit()
}

func (p *Postgres) heartbeatTeamWorker(ctx context.Context, token AgentToken, req teamWorkerHeartbeatRequest) (teamWorkerRegistrationReply, error) {
	req.RegistrationID = strings.ToLower(req.RegistrationID)
	if !ValidID(req.RegistrationID) || !validTeamVersion(req.Sequence) || !req.Attempt.normalize() || (req.Stopped && req.Attempt == nil) {
		return teamWorkerRegistrationReply{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	defer tx.Rollback()
	if _, err = lockWorkspaceWorkStatus(ctx, tx, token.WorkspaceID); err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	w, _, err := lockTeamWorkerToken(ctx, tx, token)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	reg, err := readTeamWorkerRegistration(ctx, tx, w.ID)
	if errors.Is(err, ErrNotFound) || err == nil && (reg.id != req.RegistrationID || reg.tokenID != token.ID || !time.Now().Before(reg.expiresAt)) {
		return teamWorkerRegistrationReply{}, errTeamRegistration
	}
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	if req.Sequence < reg.sequence || reg.sequence == 0 && req.Sequence != 1 {
		return teamWorkerRegistrationReply{}, errTeamHeartbeat
	}
	digest, err := managementRequestDigest(req, nil)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	if req.Sequence == reg.sequence {
		if !hmac.Equal(digest, reg.fingerprint) {
			return teamWorkerRegistrationReply{}, errTeamHeartbeat
		}
		var saved teamWorkerRegistrationReply
		if err = json.Unmarshal(reg.receipt, &saved); err != nil {
			return teamWorkerRegistrationReply{}, err
		}
		return saved, tx.Commit()
	}
	directive, reconciled, err := p.reconcileTeamWorkerClaim(ctx, tx, token, req.Attempt, req.Stopped, reg.cancelAttempt)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	out := teamWorkerRegistrationReply{w.ID, reg.id, w.AssignmentVersion, time.Now().UTC().Add(teamRegistrationLifetime), 30000, directive}
	if directive != nil && directive.Action == "cancel" {
		reg.cancelAttempt = &directive.AttemptID
	} else if req.Stopped {
		reg.cancelAttempt = nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_worker_registrations SET sequence=$2,expires_at=$3,reconciled=$4,
 heartbeat_fingerprint=$5,heartbeat_receipt=$6,cancel_attempt_id=$7 WHERE worker_id=$1`, w.ID, req.Sequence, out.ExpiresAt, reconciled, digest, jsonText(out), reg.cancelAttempt)
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE team_workers SET last_activity_at=clock_timestamp() WHERE id=$1`, w.ID)
	}
	if err == nil && !req.Stopped {
		entry := teamWorkerAudit(w, "team_worker_heartbeat", nil)
		if req.Attempt != nil {
			entry.team.run, entry.team.attempt = &req.Attempt.RunID, &req.Attempt.AttemptID
		}
		err = entry.record(ctx, tx, "succeeded", nil)
	}
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	return out, tx.Commit()
}

func (p *Postgres) claimTeamExternalAuthor(ctx context.Context, token AgentToken, requestID string) (*ExternalTask, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	workspace, err := lockWorkspaceWorkStatus(ctx, tx, token.WorkspaceID)
	if err != nil {
		return nil, err
	}
	before, err := readTeamWorker(ctx, tx, token.TeamWorkerID, false)
	if err != nil {
		return nil, err
	}
	if err = lockTeamSupervisorIDs(ctx, tx, before.SupervisorID); err != nil {
		return nil, err
	}
	w, paused, err := lockTeamWorkerToken(ctx, tx, token)
	if err != nil {
		return nil, err
	}
	if workspace == workspaceArchived {
		return nil, errWorkspaceArchived
	}
	prior, err := scanExternalClaim(tx.QueryRowContext(ctx, `SELECT `+externalClaimColumns+adoptTeamClaimWhere,
		token.ID, requestID))
	if err == nil {
		if err = p.externalLive(ctx, tx, prior); err != nil {
			return nil, err
		}
		task, err := p.externalTask(ctx, tx, prior)
		if err != nil {
			return nil, err
		}
		return &task, tx.Commit()
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if err = workspace.workError(); err != nil {
		return nil, err
	}
	if !w.Accepting || paused {
		return nil, errManagementClaimPaused
	}
	if w.SupervisorID == nil || stringValue(before.SupervisorID) != *w.SupervisorID {
		return nil, tx.Commit()
	}
	var dispatch, run, supervisorRegistration string
	var version, configVersion int
	var raw []byte
	var skill *string
	err = tx.QueryRowContext(ctx, `SELECT d.id,d.run_id,d.assignment_version,d.registration_id,d.supervisor_config_version,
 r.author_payload,r.author_payload->>'skillId' FROM team_dispatches d JOIN runs r ON r.id=d.run_id
 WHERE d.worker_id=$1 AND d.workspace_id=$2 AND d.supervisor_id=$3 AND d.state='offered'
 AND d.offer_expires_at>clock_timestamp() AND r.status='queued' AND r.team_mode='external'
 AND NOT EXISTS(SELECT FROM gateway_author_dispatches g WHERE g.run_id=r.id) FOR UPDATE OF r`,
		w.ID, w.WorkspaceID, *w.SupervisorID).Scan(&dispatch, &run, &version, &supervisorRegistration, &configVersion, &raw, &skill)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	var currentOffer string
	err = tx.QueryRowContext(ctx, `SELECT id FROM team_dispatches WHERE id=$1 AND state='offered'
 AND offer_expires_at>clock_timestamp() FOR UPDATE`, dispatch).Scan(&currentOffer)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	if version != w.AssignmentVersion {
		return nil, errTeamAssignment
	}
	reg, err := readTeamWorkerRegistration(ctx, tx, w.ID)
	if errors.Is(err, ErrNotFound) || err == nil && (reg.tokenID != token.ID || reg.sequence == 0 || !reg.reconciled || !time.Now().Before(reg.expiresAt)) {
		return nil, errTeamWorker
	}
	if err != nil {
		return nil, err
	}
	principal := teamSupervisorPrincipal{SupervisorID: *w.SupervisorID, WorkspaceID: w.WorkspaceID}
	err = tx.QueryRowContext(ctx, `SELECT credential_id FROM team_supervisor_workspaces WHERE supervisor_id=$1 AND workspace_id=$2
 AND granted AND credential_hash IS NOT NULL`, principal.SupervisorID, principal.WorkspaceID).Scan(&principal.CredentialID)
	if err != nil {
		return nil, dbError(err)
	}
	s, r, err := lockTeamCommand(ctx, tx, principal, supervisorRegistration, "dispatch")
	if err != nil {
		return nil, err
	}
	view, err := p.readTeamSupervisorContext(ctx, tx, s, w.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if s.Model.ConfigVersion != configVersion || view.Workspace.Readiness != "ready" {
		return nil, errTeamModel
	}
	if !teamSupportsWork(r.capabilities, reg.capabilities, "author", skill, nil, "external") {
		return nil, errManagementUnsupported
	}
	task, err := p.claimExternalRunInTx(ctx, tx, token, requestID, run, raw)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, tx.Commit()
	}
	err = affected(tx.ExecContext(ctx, `UPDATE team_dispatches SET state='active',attempt_id=$2,lease_id=$3,offer_expires_at=NULL
 WHERE id=$1 AND state='offered'`, dispatch, task.AttemptID, task.LeaseID))
	if err != nil {
		return nil, err
	}
	entry := teamWorkerAudit(w, "task_claim", &requestID)
	entry.team.run, entry.team.attempt = &task.RunID, &task.AttemptID
	if err = entry.record(ctx, tx, "succeeded", nil); err != nil {
		return nil, err
	}
	return task, tx.Commit()
}

const adoptTeamClaimWhere = ` FROM external_author_claims WHERE token_id=$1 AND request_id=$2 FOR UPDATE`
