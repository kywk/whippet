package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"time"
)

type teamSupervisorCapabilities struct {
	ProtocolVersion     int
	TaskTypes           []string
	Engines             []string
	Operations          []string
	MaxManagedWorkers   int
	MaxWorkerStarts     int
	ModelSource         string
	RequiredModelFields []string
}

func (c teamSupervisorCapabilities) valid() bool {
	if c.ProtocolVersion < 1 || c.MaxManagedWorkers < 0 || c.MaxWorkerStarts < 0 {
		return false
	}
	for _, values := range [][]string{c.TaskTypes, c.Engines, c.Operations, c.RequiredModelFields} {
		if len(values) > 64 {
			return false
		}
		seen := make(map[string]bool, len(values))
		for _, value := range values {
			if !modelName.MatchString(value) || seen[value] {
				return false
			}
			seen[value] = true
		}
	}
	for _, field := range c.RequiredModelFields {
		if field != "provider" && field != "model" && field != "apiKey" {
			return false
		}
	}
	return true
}

type teamSupervisorSession struct {
	teamSupervisorPrincipal
	ConnectionID string
}

type teamSupervisorRegistration struct {
	capabilities       *teamSupervisorCapabilities
	lastSeenAt         *time.Time
	expiresAt          *time.Time
	freeStarts         *int
	freeTasks          *int
	probeID            *string
	probeConfigVersion *int
	probeExpiresAt     *time.Time
	probeResult        *string
	probeKeyResolved   bool
	verifiedAt         *time.Time
}

const teamSupervisorRegistrationColumns = `r.capabilities,r.last_seen_at,r.expires_at,r.free_starts,r.free_tasks,
 r.probe_id,r.probe_config_version,r.probe_expires_at,r.probe_result,COALESCE(r.probe_key_resolved,false),r.verified_at`

func (r *teamSupervisorRegistration) scan(row scanner, prefix ...any) error {
	var raw []byte
	err := row.Scan(append(prefix, &raw, &r.lastSeenAt, &r.expiresAt, &r.freeStarts, &r.freeTasks,
		&r.probeID, &r.probeConfigVersion, &r.probeExpiresAt, &r.probeResult, &r.probeKeyResolved, &r.verifiedAt)...)
	if err == nil && raw != nil {
		err = json.Unmarshal(raw, &r.capabilities)
	}
	return dbError(err)
}

func (p *Postgres) registerTeamSupervisor(ctx context.Context, principal teamSupervisorPrincipal, capabilities teamSupervisorCapabilities) (teamSupervisorSession, error) {
	if !capabilities.valid() {
		return teamSupervisorSession{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorSession{}, err
	}
	defer tx.Rollback()
	supervisor, err := lockTeamSupervisorAccess(ctx, tx, principal)
	if err != nil {
		return teamSupervisorSession{}, err
	}
	if supervisor.ModelSource != capabilities.ModelSource {
		return teamSupervisorSession{}, errSiteAIUnsupported
	}
	connectionID := NewID()
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `INSERT INTO team_supervisor_registrations(supervisor_id,workspace_id,connection_id,capabilities,last_seen_at,expires_at)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(workspace_id,supervisor_id) DO UPDATE
 SET connection_id=EXCLUDED.connection_id,capabilities=EXCLUDED.capabilities,last_seen_at=EXCLUDED.last_seen_at,expires_at=EXCLUDED.expires_at,
 free_starts=NULL,free_tasks=NULL,probe_id=NULL,probe_config_version=NULL,probe_expires_at=NULL,probe_result=NULL,probe_key_resolved=false,verified_at=NULL`,
		principal.SupervisorID, principal.WorkspaceID, connectionID, jsonText(capabilities), now, now.Add(siteAIMCPRegistrationLifetime))
	if err != nil {
		return teamSupervisorSession{}, err
	}
	return teamSupervisorSession{principal, connectionID}, tx.Commit()
}

func lockTeamSupervisorSession(ctx context.Context, tx *sql.Tx, session teamSupervisorSession) (teamSupervisor, teamSupervisorRegistration, error) {
	var registration teamSupervisorRegistration
	if !ValidID(session.ConnectionID) {
		return teamSupervisor{}, registration, ErrInvalid
	}
	supervisor, err := lockTeamSupervisorAccess(ctx, tx, session.teamSupervisorPrincipal)
	if err != nil {
		return supervisor, registration, err
	}
	err = registration.scan(tx.QueryRowContext(ctx, `SELECT `+teamSupervisorRegistrationColumns+`
 FROM team_supervisor_registrations r WHERE r.workspace_id=$1 AND r.supervisor_id=$2 AND r.connection_id=$3 FOR UPDATE`,
		session.WorkspaceID, session.SupervisorID, session.ConnectionID))
	if errors.Is(err, ErrNotFound) || err == nil && !time.Now().Before(*registration.expiresAt) {
		err = ErrConflict
	}
	return supervisor, registration, err
}

func (p *Postgres) heartbeatTeamSupervisor(ctx context.Context, session teamSupervisorSession, freeStarts, freeTasks int) (time.Time, error) {
	if freeStarts < 0 || freeTasks < 0 || freeTasks > math.MaxInt32 {
		return time.Time{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback()
	_, registration, err := lockTeamSupervisorSession(ctx, tx, session)
	if err != nil {
		return time.Time{}, err
	}
	if freeStarts > registration.capabilities.MaxWorkerStarts {
		return time.Time{}, ErrInvalid
	}
	now := time.Now().UTC()
	expiresAt := now.Add(siteAIMCPRegistrationLifetime)
	if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_registrations
 SET free_starts=$2,free_tasks=$3,last_seen_at=$4,expires_at=$5 WHERE connection_id=$1`,
		session.ConnectionID, freeStarts, freeTasks, now, expiresAt); err != nil {
		return time.Time{}, err
	}
	return expiresAt, tx.Commit()
}

func (p *Postgres) teamSupervisorSettings(ctx context.Context, session teamSupervisorSession) (teamSupervisorState, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorState{}, err
	}
	defer tx.Rollback()
	supervisor, registration, err := lockTeamSupervisorSession(ctx, tx, session)
	if err != nil {
		return teamSupervisorState{}, err
	}
	return presentTeamSupervisor(supervisor, session.WorkspaceID, true, registration, time.Now()), tx.Commit()
}

type teamSupervisorState struct {
	teamSupervisor
	WorkspaceID  string
	Capabilities *teamSupervisorCapabilities
	LastSeenAt   *time.Time
	FreeStarts   *int
	FreeTasks    *int
	Online       bool
	ModelStatus  string
	ModelReason  string
	Missing      []string
	VerifiedAt   *time.Time
	ReadyForAI   bool
}

func missingTeamSupervisorModel(supervisor teamSupervisor, caps *teamSupervisorCapabilities) []string {
	var fields []string
	managed := supervisor.ModelSource == siteAIManaged
	if caps != nil {
		fields = caps.RequiredModelFields
	}
	missing := []string{}
	if supervisor.Provider == "" && (managed || slices.Contains(fields, "provider")) {
		missing = append(missing, "provider")
	}
	if supervisor.Model == "" && (managed || slices.Contains(fields, "model")) {
		missing = append(missing, "model")
	}
	if managed && !supervisor.KeyConfigured {
		missing = append(missing, "apiKey")
	}
	return missing
}

func presentTeamSupervisor(supervisor teamSupervisor, workspace string, active bool, registration teamSupervisorRegistration, now time.Time) teamSupervisorState {
	state := teamSupervisorState{
		teamSupervisor: supervisor, WorkspaceID: workspace, Capabilities: registration.capabilities,
		LastSeenAt: registration.lastSeenAt, Missing: missingTeamSupervisorModel(supervisor, registration.capabilities),
		ModelStatus: siteAIWaiting, ModelReason: "verification_required",
	}
	if supervisor.RevokedAt != nil {
		state.ModelStatus, state.ModelReason = siteAIUnavailable, "supervisor_revoked"
		return state
	}
	state.Online = active && registration.expiresAt != nil && now.Before(*registration.expiresAt)
	if state.Online {
		state.FreeStarts, state.FreeTasks = registration.freeStarts, registration.freeTasks
	}
	if len(state.Missing) != 0 {
		state.ModelStatus, state.ModelReason = siteAIUnavailable, "configuration_missing"
		return state
	}
	if registration.probeConfigVersion == nil || *registration.probeConfigVersion != supervisor.ConfigVersion {
		return state
	}
	switch {
	case registration.verifiedAt != nil:
		state.ModelStatus, state.ModelReason = siteAIReady, ""
		state.VerifiedAt, state.ReadyForAI = registration.verifiedAt, state.Online
	case registration.probeResult != nil:
		state.ModelStatus, state.ModelReason = siteAIFailed, *registration.probeResult
	case now.Before(*registration.probeExpiresAt):
		state.ModelStatus, state.ModelReason = siteAIVerifying, ""
	default:
		state.ModelStatus, state.ModelReason = siteAIFailed, "probe_expired"
	}
	return state
}

func (p *Postgres) listTeamSupervisors(ctx context.Context, actor platformActor, workspace string) ([]teamSupervisorState, error) {
	if !ValidID(workspace) {
		return nil, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockSiteAISuperAdmin(ctx, tx, actor); err != nil {
		return nil, err
	}
	workspaceStatus, err := lockWorkspaceWorkStatus(ctx, tx, workspace)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+teamSupervisorColumns+`,`+teamSupervisorRegistrationColumns+`
 FROM team_supervisor_workspaces g JOIN team_supervisors s ON s.id=g.supervisor_id
 LEFT JOIN team_supervisor_registrations r USING(workspace_id,supervisor_id)
 WHERE g.workspace_id=$1 ORDER BY s.id`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []teamSupervisorState{}
	now := time.Now().UTC()
	for rows.Next() {
		var supervisor teamSupervisor
		var registration teamSupervisorRegistration
		if err = registration.scan(rows, supervisor.scanFields()...); err != nil {
			return nil, err
		}
		items = append(items, presentTeamSupervisor(supervisor, workspace, workspaceStatus == workspaceActive, registration, now))
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return items, tx.Commit()
}
