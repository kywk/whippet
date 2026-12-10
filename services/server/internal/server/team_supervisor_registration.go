package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

type teamSupervisorCapabilities struct {
	Operations  []string `json:"operations"`
	RunKinds    []string `json:"runKinds"`
	Engines     []string `json:"engines"`
	SkillIDs    []string `json:"skillIds"`
	MaxWorkers  int      `json:"maxWorkers"`
	MaxLaunches int      `json:"maxLaunches"`
	ModelModes  []string `json:"modelModes"`
}

func (c teamSupervisorCapabilities) valid() bool {
	return (teamSupervisorLimits{c.MaxWorkers, c.MaxLaunches}).valid() &&
		validTeamEnum(c.Operations, teamOperations) && validTeamEnum(c.RunKinds, []string{"author", "run", "validation"}) &&
		validTeamEnum(c.Engines, teamEngines) && validTeamEnum(c.SkillIDs, managementPrimarySkills) &&
		validTeamEnum(c.ModelModes, teamModelModes)
}

type teamSupervisorRegistration struct {
	id           string
	credentialID string
	capabilities teamSupervisorCapabilities
	expiresAt    time.Time
	sequence     int
	freeLaunches *int
	freeDispatch *int
	receipt      []byte
}

func readTeamRegistration(ctx context.Context, tx *sql.Tx, supervisor, workspace string, lock bool) (teamSupervisorRegistration, error) {
	var r teamSupervisorRegistration
	var raw []byte
	query := `SELECT connection_id,credential_id,capabilities,expires_at,heartbeat_sequence,free_starts,free_tasks,heartbeat_receipt
 FROM team_supervisor_registrations WHERE supervisor_id=$1 AND workspace_id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	err := tx.QueryRowContext(ctx, query, supervisor, workspace).Scan(&r.id, &r.credentialID, &raw, &r.expiresAt, &r.sequence,
		&r.freeLaunches, &r.freeDispatch, &r.receipt)
	if err == nil {
		err = json.Unmarshal(raw, &r.capabilities)
	}
	return r, dbError(err)
}

func lockTeamRegistration(ctx context.Context, tx *sql.Tx, principal teamSupervisorPrincipal, id string) (teamSupervisorRegistration, error) {
	r, err := readTeamRegistration(ctx, tx, principal.SupervisorID, principal.WorkspaceID, true)
	if errors.Is(err, ErrNotFound) || err == nil && (r.id != id || r.credentialID != principal.CredentialID || !time.Now().Before(r.expiresAt)) {
		err = errTeamRegistration
	}
	return r, err
}

type teamSupervisorContext struct {
	SupervisorID string                  `json:"supervisorId"`
	Name         string                  `json:"name"`
	Limits       teamSupervisorLimits    `json:"limits"`
	Model        teamSupervisorModel     `json:"model"`
	Workspace    teamSupervisorWorkspace `json:"workspace"`
}

type teamSupervisorRegistrationReply struct {
	RegistrationID      string                `json:"registrationId"`
	HeartbeatIntervalMS int                   `json:"heartbeatIntervalMs"`
	ExpiresAt           time.Time             `json:"expiresAt"`
	Context             teamSupervisorContext `json:"context"`
}

func (p *Postgres) registerTeamSupervisor(ctx context.Context, principal teamSupervisorPrincipal, requestID string, caps teamSupervisorCapabilities) (teamSupervisorRegistrationReply, error) {
	if !ValidID(requestID) || !caps.valid() {
		return teamSupervisorRegistrationReply{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorRegistrationReply{}, err
	}
	defer tx.Rollback()
	supervisor, err := lockTeamSupervisorAccess(ctx, tx, principal, true)
	if err != nil {
		return teamSupervisorRegistrationReply{}, err
	}
	request := teamRequest{"supervisor", principal.SupervisorID, principal.WorkspaceID, "team_register", requestID}
	id, digest, err := request.lookup(ctx, tx, caps)
	if err != nil {
		return teamSupervisorRegistrationReply{}, err
	}
	if id != "" {
		if _, err = lockTeamRegistration(ctx, tx, principal, id); err != nil {
			return teamSupervisorRegistrationReply{}, err
		}
	} else {
		id = NewID()
		now := time.Now().UTC()
		_, err = tx.ExecContext(ctx, `INSERT INTO team_supervisor_registrations(supervisor_id,workspace_id,connection_id,credential_id,capabilities,last_seen_at,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(workspace_id,supervisor_id) DO UPDATE SET
 connection_id=EXCLUDED.connection_id,credential_id=EXCLUDED.credential_id,capabilities=EXCLUDED.capabilities,last_seen_at=EXCLUDED.last_seen_at,
 expires_at=EXCLUDED.expires_at,heartbeat_sequence=0,heartbeat_receipt=NULL,free_starts=NULL,free_tasks=NULL`,
			principal.SupervisorID, principal.WorkspaceID, id, principal.CredentialID, jsonText(caps), now, now.Add(teamRegistrationLifetime))
		if err != nil {
			return teamSupervisorRegistrationReply{}, err
		}
		if err = cancelTeamProbes(ctx, tx, "verification_required", `supervisor_id=$2 AND workspace_id=$3 AND registration_id<>$4`,
			principal.SupervisorID, principal.WorkspaceID, id); err != nil {
			return teamSupervisorRegistrationReply{}, err
		}
		if err = request.save(ctx, tx, digest, id); err != nil {
			return teamSupervisorRegistrationReply{}, err
		}
		if err = auditTeamSupervisor(ctx, tx, principal, "team_register", "succeeded", &requestID, nil); err != nil {
			return teamSupervisorRegistrationReply{}, err
		}
	}
	current, err := p.readTeamSupervisorContext(ctx, tx, supervisor, principal.WorkspaceID)
	if err != nil {
		return teamSupervisorRegistrationReply{}, err
	}
	return teamSupervisorRegistrationReply{id, 30000, *current.Workspace.ExpiresAt, current}, tx.Commit()
}

type teamSupervisorHeartbeatArgs struct {
	RegistrationID string `json:"registrationId"`
	Sequence       int    `json:"sequence"`
	FreeLaunches   int    `json:"freeLaunches"`
	FreeDispatches int    `json:"freeDispatches"`
}

type teamSupervisorHeartbeat struct {
	ExpiresAt time.Time               `json:"expiresAt"`
	Workspace teamSupervisorWorkspace `json:"workspace"`
}

func (p *Postgres) heartbeatTeamSupervisor(ctx context.Context, principal teamSupervisorPrincipal, args teamSupervisorHeartbeatArgs) (teamSupervisorHeartbeat, error) {
	if !ValidID(args.RegistrationID) || !validTeamVersion(args.Sequence) || args.FreeDispatches < 0 || args.FreeDispatches > 100 || args.FreeLaunches < 0 {
		return teamSupervisorHeartbeat{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorHeartbeat{}, err
	}
	defer tx.Rollback()
	supervisor, err := lockTeamSupervisorAccess(ctx, tx, principal, true)
	if err != nil {
		return teamSupervisorHeartbeat{}, err
	}
	r, err := lockTeamRegistration(ctx, tx, principal, args.RegistrationID)
	if err != nil {
		return teamSupervisorHeartbeat{}, err
	}
	if args.Sequence < r.sequence || r.sequence == 0 && args.Sequence != 1 {
		return teamSupervisorHeartbeat{}, errTeamHeartbeat
	}
	if args.Sequence == r.sequence {
		if args.FreeLaunches != *r.freeLaunches || args.FreeDispatches != *r.freeDispatch {
			return teamSupervisorHeartbeat{}, errTeamHeartbeat
		}
		var saved teamSupervisorHeartbeat
		if err = json.Unmarshal(r.receipt, &saved); err != nil {
			return teamSupervisorHeartbeat{}, err
		}
		return saved, tx.Commit()
	}
	if args.FreeLaunches > r.capabilities.MaxLaunches {
		return teamSupervisorHeartbeat{}, ErrInvalid
	}
	now := time.Now().UTC()
	expires := now.Add(teamRegistrationLifetime)
	_, err = tx.ExecContext(ctx, `UPDATE team_supervisor_registrations SET heartbeat_sequence=$2,free_starts=$3,free_tasks=$4,
 last_seen_at=$5,expires_at=$6,heartbeat_receipt='{}' WHERE connection_id=$1`,
		r.id, args.Sequence, args.FreeLaunches, args.FreeDispatches, now, expires)
	if err != nil {
		return teamSupervisorHeartbeat{}, err
	}
	current, err := p.readTeamSupervisorContext(ctx, tx, supervisor, principal.WorkspaceID)
	if err != nil {
		return teamSupervisorHeartbeat{}, err
	}
	reply := teamSupervisorHeartbeat{*current.Workspace.ExpiresAt, current.Workspace}
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_registrations SET heartbeat_receipt=$2 WHERE connection_id=$1`, r.id, jsonText(reply)); err != nil {
		return teamSupervisorHeartbeat{}, err
	}
	if err = auditTeamSupervisor(ctx, tx, principal, "team_heartbeat", "succeeded", nil, nil); err != nil {
		return teamSupervisorHeartbeat{}, err
	}
	return reply, tx.Commit()
}

func (p *Postgres) teamSupervisorStatus(ctx context.Context, principal teamSupervisorPrincipal) (teamSupervisorContext, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorContext{}, err
	}
	defer tx.Rollback()
	supervisor, err := lockTeamSupervisorAccess(ctx, tx, principal, false)
	if err != nil {
		return teamSupervisorContext{}, err
	}
	current, err := p.readTeamSupervisorContext(ctx, tx, supervisor, principal.WorkspaceID)
	if err != nil {
		return teamSupervisorContext{}, err
	}
	if err = auditTeamSupervisor(ctx, tx, principal, "team_status", "succeeded", nil, nil); err != nil {
		return teamSupervisorContext{}, err
	}
	return current, tx.Commit()
}

func (p *Postgres) readTeamSupervisorContext(ctx context.Context, q queryDB, s teamSupervisor, workspace string) (teamSupervisorContext, error) {
	workspaces, err := p.teamSupervisorWorkspaces(ctx, q, s, &workspace)
	if err != nil {
		return teamSupervisorContext{}, err
	}
	if len(workspaces) != 1 {
		return teamSupervisorContext{}, ErrNotFound
	}
	return teamSupervisorContext{s.ID, s.Name, s.Limits, s.Model, workspaces[0]}, nil
}

type teamSupervisorCapacity struct {
	AssignedWorkers        int  `json:"assignedWorkers"`
	RetainedLaunches       int  `json:"retainedLaunches"`
	Running                int  `json:"running"`
	ReportedFreeLaunches   *int `json:"reportedFreeLaunches"`
	ReportedFreeDispatches *int `json:"reportedFreeDispatches"`
	Launchable             *int `json:"launchable"`
	Dispatchable           *int `json:"dispatchable"`
}

type teamSupervisorWorkspace struct {
	WorkspaceID       string                      `json:"workspaceId"`
	TokenID           *string                     `json:"tokenId"`
	RegistrationID    *string                     `json:"registrationId"`
	Connection        string                      `json:"connection"`
	LastActivityAt    *time.Time                  `json:"lastActivityAt"`
	ExpiresAt         *time.Time                  `json:"expiresAt"`
	Capabilities      *teamSupervisorCapabilities `json:"capabilities"`
	AllowedOperations []string                    `json:"allowedOperations"`
	Readiness         string                      `json:"readiness"`
	Probe             *teamSupervisorProbe        `json:"probe"`
	VerifiedAt        *time.Time                  `json:"verifiedAt"`
	Reasons           []string                    `json:"reasons"`
	Capacity          teamSupervisorCapacity      `json:"capacity"`
}

func (p *Postgres) teamSupervisorWorkspaces(ctx context.Context, q queryDB, s teamSupervisor, workspace *string) ([]teamSupervisorWorkspace, error) {
	rows, err := q.QueryContext(ctx, `SELECT g.workspace_id,CASE WHEN g.credential_hash IS NOT NULL THEN g.credential_id END,
 w.archive_status,r.connection_id,r.credential_id,r.last_seen_at,r.expires_at,r.capabilities,r.heartbeat_sequence,r.free_starts,r.free_tasks,
 p.id,p.state,p.reason,p.deadline_at,p.verified_at,p.node_id,p.worker_revision
 FROM team_supervisor_workspaces g JOIN workspaces w ON w.id=g.workspace_id
 LEFT JOIN team_supervisor_registrations r USING(workspace_id,supervisor_id)
 LEFT JOIN LATERAL (
 SELECT id,state,reason,deadline_at,verified_at,node_id,worker_revision FROM team_supervisor_probes
 WHERE workspace_id=g.workspace_id AND supervisor_id=g.supervisor_id AND registration_id=r.connection_id AND config_version=$3
 ORDER BY created_at DESC,id DESC LIMIT 1
 ) p ON true
 WHERE g.supervisor_id=$1 AND ($2::uuid IS NULL OR g.workspace_id=$2) AND g.granted ORDER BY g.workspace_id`, s.ID, workspace, s.Model.ConfigVersion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []teamSupervisorWorkspace{}
	now := time.Now().UTC()
	for rows.Next() {
		item, err := scanTeamSupervisorWorkspace(rows, s, p.nodeConnection, now)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(items) != 0 {
		assigned, retained, err := teamSupervisorManagedCount(ctx, q, s.ID)
		if err != nil {
			return nil, err
		}
		for i := range items {
			if err = p.fillTeamSupervisorCapacity(ctx, q, s, &items[i], assigned, retained); err != nil {
				return nil, err
			}
		}
	}
	return items, nil
}

func scanTeamSupervisorWorkspace(row scanner, s teamSupervisor, connection func(string) nodeConnectionView, now time.Time) (teamSupervisorWorkspace, error) {
	item := teamSupervisorWorkspace{AllowedOperations: []string{}, Reasons: []string{}}
	var state workspaceArchiveStatus
	var registeredToken, node, worker, probeID, probeState, probeReason *string
	var seen, expires, deadline, verified *time.Time
	var sequence *int
	var reportedLaunches, reportedDispatches *int
	var raw []byte
	err := row.Scan(&item.WorkspaceID, &item.TokenID, &state, &item.RegistrationID, &registeredToken, &seen, &expires, &raw,
		&sequence, &reportedLaunches, &reportedDispatches, &probeID, &probeState, &probeReason, &deadline, &verified, &node, &worker)
	if err != nil {
		return item, err
	}
	item.LastActivityAt, item.ExpiresAt = teamUTCTime(seen), teamUTCTime(expires)
	if len(raw) > 0 {
		var caps teamSupervisorCapabilities
		if err = json.Unmarshal(raw, &caps); err != nil {
			return item, err
		}
		if caps.valid() {
			item.Capabilities = &caps
		}
	}
	connected := s.Enabled && item.TokenID != nil && stringValue(item.TokenID) == stringValue(registeredToken) &&
		expires != nil && now.Before(*expires) && state == workspaceActive && item.Capabilities != nil
	switch {
	case state != workspaceActive:
		item.Connection = "offline"
		item.Reasons = append(item.Reasons, workspaceErrorCode(state.workError()))
	case !s.Enabled || item.RegistrationID != nil && (item.TokenID == nil || stringValue(item.TokenID) != stringValue(registeredToken)):
		item.Connection = "offline"
		item.Reasons = append(item.Reasons, "token_revoked")
	case item.RegistrationID == nil:
		item.Connection = managementWaiting
		item.Reasons = append(item.Reasons, managementWaiting)
	case !connected:
		item.Connection = "offline"
		item.Reasons = append(item.Reasons, "heartbeat_timeout")
	case *sequence == 0:
		item.Connection = "reconciling"
		item.Reasons = append(item.Reasons, "reconciling")
	default:
		item.Connection = "online"
		item.Capacity.ReportedFreeLaunches, item.Capacity.ReportedFreeDispatches = reportedLaunches, reportedDispatches
		item.AllowedOperations = teamEffectiveOperations(s.Operations, item.Capabilities.Operations)
	}
	if probeID != nil {
		item.Probe = &teamSupervisorProbe{ID: *probeID, ConfigVersion: s.Model.ConfigVersion,
			State: *probeState, Reason: probeReason, DeadlineAt: deadline.UTC()}
		item.Probe.expire(now)
	}
	item.Readiness = "needs_probe"
	if len(s.Model.Missing) > 0 {
		item.Readiness = "needs_configuration"
		reason := "model_not_ready"
		if slices.Contains(s.Model.Missing, "apiKey") {
			reason = "key_missing"
		}
		item.Reasons = append(item.Reasons, reason)
	} else if item.Probe != nil && connected {
		switch item.Probe.State {
		case "passed":
			conn := connection(stringValue(node))
			if conn.Capabilities != nil && conn.Capabilities.WorkerRevision != stringValue(worker) {
				item.Reasons = append(item.Reasons, "worker_changed")
			} else {
				item.Readiness, item.VerifiedAt = managementReady, teamUTCTime(verified)
			}
		case "pending", "running":
			item.Readiness = managementVerifying
			if item.Probe.Reason != nil {
				item.Reasons = append(item.Reasons, *item.Probe.Reason)
			}
		case "failed", "timed_out":
			item.Readiness = managementFailed
			item.Reasons = append(item.Reasons, stringValue(item.Probe.Reason))
		default:
			item.Reasons = append(item.Reasons, "verification_required")
		}
	} else {
		item.Reasons = append(item.Reasons, "verification_required")
	}
	return item, nil
}

func teamUTCTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func teamEffectiveOperations(policy, advertised []string) []string {
	operations := []string{}
	for _, operation := range policy {
		if slices.Contains(advertised, operation) {
			operations = append(operations, operation)
		}
	}
	return operations
}

const teamRegistrationLifetime = 90 * time.Second
