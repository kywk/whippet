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

func reconcileTeamWorkerClaim(ctx context.Context, tx *sql.Tx, token AgentToken, attempt *teamClaimKey) (*teamWorkerDirective, bool, error) {
	if attempt == nil {
		var present bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM external_author_claims c JOIN team_dispatches d ON d.attempt_id=c.attempt_id
 WHERE d.worker_id=$1 AND c.state='active' AND c.expires_at>clock_timestamp() AND c.deadline_at>clock_timestamp())`, token.TeamWorkerID).Scan(&present)
		return nil, !present, err
	}
	var state string
	var live bool
	err := tx.QueryRowContext(ctx, `SELECT c.state,c.expires_at>clock_timestamp() AND c.deadline_at>clock_timestamp() AND r.status='running'
 FROM external_author_claims c JOIN runs r ON r.id=c.run_id JOIN team_dispatches d ON d.attempt_id=c.attempt_id
 WHERE c.run_id=$1 AND c.attempt_id=$2 AND c.lease_id=$3 AND c.workspace_id=$4 AND c.token_id=$5 AND d.worker_id=$6`,
		attempt.RunID, attempt.AttemptID, attempt.LeaseID, token.WorkspaceID, token.ID, token.TeamWorkerID).Scan(&state, &live)
	if err != nil {
		return nil, false, dbError(err)
	}
	action := "discard"
	if state == "active" && live {
		action = "continue"
	}
	return &teamWorkerDirective{*attempt, action}, action == "continue", nil
}

func (p *Postgres) registerTeamWorker(ctx context.Context, token AgentToken, req teamWorkerRegisterRequest) (teamWorkerRegistrationReply, error) {
	req.RequestID = strings.ToLower(req.RequestID)
	caps := req.Capabilities
	if req.Version != 1 || !ValidID(req.RequestID) || !slices.Contains(teamEngines, caps.Engine) ||
		!slices.Equal(caps.RunKinds, []string{"author"}) || !validTeamEnum(caps.SkillIDs, siteAIPrimarySkills) || !req.Attempt.normalize() {
		return teamWorkerRegistrationReply{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	defer tx.Rollback()
	if err = requireActiveWorkspace(ctx, tx, token.WorkspaceID); err != nil {
		return teamWorkerRegistrationReply{}, err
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
		id, expires = NewID(), time.Now().UTC().Add(siteAIMCPRegistrationLifetime)
		_, err = tx.ExecContext(ctx, `INSERT INTO team_worker_registrations(worker_id,token_id,registration_id,capabilities,expires_at)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(worker_id) DO UPDATE SET token_id=EXCLUDED.token_id,
 registration_id=EXCLUDED.registration_id,capabilities=EXCLUDED.capabilities,expires_at=EXCLUDED.expires_at,
 sequence=0,reconciled=false,heartbeat_fingerprint=NULL,heartbeat_receipt=NULL`, w.ID, token.ID, id, jsonText(caps), expires)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE team_workers SET last_activity_at=clock_timestamp() WHERE id=$1`, w.ID)
		}
		if err == nil {
			err = receipt.save(ctx, tx, digest, id)
		}
		if err != nil {
			return teamWorkerRegistrationReply{}, err
		}
	}
	directive, _, err := reconcileTeamWorkerClaim(ctx, tx, token, req.Attempt)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	return teamWorkerRegistrationReply{w.ID, id, w.AssignmentVersion, expires, 30000, directive}, tx.Commit()
}

func (p *Postgres) heartbeatTeamWorker(ctx context.Context, token AgentToken, req teamWorkerHeartbeatRequest) (teamWorkerRegistrationReply, error) {
	req.RegistrationID = strings.ToLower(req.RegistrationID)
	if !ValidID(req.RegistrationID) || !validTeamVersion(req.Sequence) || !req.Attempt.normalize() || req.Stopped {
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
	digest, err := siteAIRequestDigest(req, nil)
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
	directive, reconciled, err := reconcileTeamWorkerClaim(ctx, tx, token, req.Attempt)
	if err != nil {
		return teamWorkerRegistrationReply{}, err
	}
	out := teamWorkerRegistrationReply{w.ID, reg.id, w.AssignmentVersion, time.Now().UTC().Add(siteAIMCPRegistrationLifetime), 30000, directive}
	_, err = tx.ExecContext(ctx, `UPDATE team_worker_registrations SET sequence=$2,expires_at=$3,reconciled=$4,
 heartbeat_fingerprint=$5,heartbeat_receipt=$6 WHERE worker_id=$1`, w.ID, req.Sequence, out.ExpiresAt, reconciled, digest, jsonText(out))
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE team_workers SET last_activity_at=clock_timestamp() WHERE id=$1`, w.ID)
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
		return nil, errSiteAIClaimPaused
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
 AND d.offer_expires_at>clock_timestamp() AND r.status='queued' AND r.team_mode='external' FOR UPDATE OF r,d`,
		w.ID, w.WorkspaceID, *w.SupervisorID).Scan(&dispatch, &run, &version, &supervisorRegistration, &configVersion, &raw, &skill)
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
		return nil, errSiteAIUnsupported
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
	return task, tx.Commit()
}

const adoptTeamClaimWhere = ` FROM external_author_claims WHERE token_id=$1 AND request_id=$2 FOR UPDATE`
