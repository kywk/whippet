package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

type teamSupervisorProbe struct {
	ID            string    `json:"id"`
	ConfigVersion int       `json:"configVersion"`
	State         string    `json:"state"`
	DeadlineAt    time.Time `json:"deadlineAt"`
	Reason        *string   `json:"reason"`
}

func (p teamSupervisorProbe) live() bool { return p.State == "pending" || p.State == "running" }

func (p *teamSupervisorProbe) expire(now time.Time) {
	if p.live() && !now.Before(p.DeadlineAt) {
		p.State, p.Reason = "timed_out", stringPointer("probe_timed_out")
	}
}

type teamSupervisorProbeRow struct {
	teamSupervisorProbe
	SupervisorID, WorkspaceID, RegistrationID string
	NodeID, NodeEpoch, WorkerRevision         *string
	SecretVersion                             *int
	Runtime                                   []byte
	Reclaimed, KeyResolved                    bool
	ResultStatus, ResultCode                  *string
}

func readTeamProbe(ctx context.Context, q queryDB, id string, lock bool) (teamSupervisorProbeRow, error) {
	query := `SELECT id,supervisor_id,workspace_id,registration_id,config_version,node_id,node_epoch,worker_revision,secret_version,
 runtime,state,reason,deadline_at,reclaimed,key_resolved,result_status,result_code FROM team_supervisor_probes WHERE id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	var p teamSupervisorProbeRow
	err := q.QueryRowContext(ctx, query, id).Scan(&p.ID, &p.SupervisorID, &p.WorkspaceID, &p.RegistrationID,
		&p.ConfigVersion, &p.NodeID, &p.NodeEpoch, &p.WorkerRevision, &p.SecretVersion, &p.Runtime, &p.State,
		&p.Reason, &p.DeadlineAt, &p.Reclaimed, &p.KeyResolved, &p.ResultStatus, &p.ResultCode)
	p.DeadlineAt = p.DeadlineAt.UTC()
	return p, dbError(err)
}

func cancelTeamProbes(ctx context.Context, q managementExecer, reason, scope string, args ...any) error {
	_, err := q.ExecContext(ctx, `UPDATE team_supervisor_probes
 SET state=CASE WHEN $1='probe_timed_out' THEN 'timed_out' ELSE 'cancelled' END,
 reason=$1,reclaimed=reclaimed OR state='pending'
 WHERE state IN ('pending','running') AND (`+scope+`)`, append([]any{reason}, args...)...)
	return err
}

func (p *Postgres) expireTeamProbes(ctx context.Context) error {
	_, err := p.DB.ExecContext(ctx, `UPDATE team_supervisor_probes SET state='timed_out',reason='probe_timed_out',reclaimed=reclaimed OR state='pending'
 WHERE state IN ('pending','running') AND deadline_at<=now()`)
	return err
}

type teamProbeStartReply struct {
	Probe     teamSupervisorProbe `json:"probe"`
	Challenge *teamProbeChallenge `json:"challenge"`
}

type teamProbeChallenge struct {
	Prompt    string    `json:"prompt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func teamProbeStartView(probe teamSupervisorProbeRow, currentID string, currentVersion int) teamProbeStartReply {
	out := teamProbeStartReply{Probe: probe.teamSupervisorProbe}
	out.Probe.expire(time.Now())
	if probe.NodeID == nil && out.Probe.live() && probe.RegistrationID == currentID && probe.ConfigVersion == currentVersion {
		out.Challenge = &teamProbeChallenge{"WHIPPET_PROBE:" + probe.ID, probe.DeadlineAt}
	}
	return out
}

func activateTeamSelfProbe(ctx context.Context, tx *sql.Tx, probe *teamSupervisorProbeRow, admin bool, registration string, version int) error {
	if admin || probe.NodeID != nil || probe.State != "pending" || probe.RegistrationID != registration ||
		probe.ConfigVersion != version || !time.Now().Before(probe.DeadlineAt) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET state='running' WHERE id=$1 AND state='pending'`, probe.ID); err != nil {
		return err
	}
	probe.State = "running"
	return nil
}

type teamProbeStartArgs struct {
	RegistrationID string `json:"registrationId"`
	RequestID      string `json:"requestId"`
	ConfigVersion  int    `json:"configVersion"`
}

func (p *Postgres) startTeamSupervisorProbe(ctx context.Context, actor platformActor, principal teamSupervisorPrincipal, args teamProbeStartArgs) (teamProbeStartReply, error) {
	if !ValidID(principal.SupervisorID) || !ValidID(principal.WorkspaceID) || !ValidID(args.RequestID) || !validTeamVersion(args.ConfigVersion) {
		return teamProbeStartReply{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamProbeStartReply{}, err
	}
	defer tx.Rollback()
	admin := principal.CredentialID == ""
	action := "team_probe_start"
	if admin {
		action = "start_probe"
		if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
			return teamProbeStartReply{}, err
		}
		if err = requireActiveWorkspace(ctx, tx, principal.WorkspaceID); err != nil {
			return teamProbeStartReply{}, err
		}
		if err = tx.QueryRowContext(ctx, `SELECT credential_id FROM team_supervisor_workspaces
 WHERE supervisor_id=$1 AND workspace_id=$2 AND granted AND credential_hash IS NOT NULL`,
			principal.SupervisorID, principal.WorkspaceID).Scan(&principal.CredentialID); err != nil {
			return teamProbeStartReply{}, dbError(err)
		}
	}
	s, err := lockTeamSupervisorAccess(ctx, tx, principal, true)
	if err != nil {
		return teamProbeStartReply{}, err
	}
	if admin {
		if err = tx.QueryRowContext(ctx, `SELECT connection_id FROM team_supervisor_registrations
 WHERE supervisor_id=$1 AND workspace_id=$2 FOR UPDATE`, s.ID, principal.WorkspaceID).Scan(&args.RegistrationID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				err = errTeamRegistration
			}
			return teamProbeStartReply{}, err
		}
	} else if !ValidID(args.RegistrationID) {
		return teamProbeStartReply{}, ErrInvalid
	}
	registration, err := lockTeamRegistration(ctx, tx, principal, args.RegistrationID)
	if err != nil {
		return teamProbeStartReply{}, err
	}
	request := teamRequest{"supervisor", s.ID, principal.WorkspaceID, action, args.RequestID}
	if admin {
		request = adminTeamRequest(actor, principal.WorkspaceID, action, args.RequestID)
	}
	id, fingerprint, err := request.lookup(ctx, tx, struct {
		SupervisorID  string
		ConfigVersion int
	}{s.ID, args.ConfigVersion})
	if err != nil {
		return teamProbeStartReply{}, err
	}
	if id != "" {
		prior, err := readTeamProbe(ctx, tx, id, true)
		if err != nil {
			return teamProbeStartReply{}, err
		}
		if err = activateTeamSelfProbe(ctx, tx, &prior, admin, registration.id, s.Model.ConfigVersion); err != nil {
			return teamProbeStartReply{}, err
		}
		return teamProbeStartView(prior, registration.id, s.Model.ConfigVersion), tx.Commit()
	}
	if s.Model.ConfigVersion != args.ConfigVersion {
		return teamProbeStartReply{}, errTeamProbeStale
	}
	if len(s.Model.Missing) != 0 {
		return teamProbeStartReply{}, errTeamModel
	}
	if !slices.Contains(registration.capabilities.ModelModes, s.Model.Mode) || !slices.Contains(registration.capabilities.Engines, stringValue(s.Model.Engine)) {
		return teamProbeStartReply{}, errManagementUnsupported
	}
	var openID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM team_supervisor_probes WHERE workspace_id=$1 AND supervisor_id=$2
 AND registration_id=$3 AND config_version=$4 AND state IN ('pending','running') FOR UPDATE`,
		principal.WorkspaceID, s.ID, registration.id, s.Model.ConfigVersion).Scan(&openID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return teamProbeStartReply{}, err
	}
	if openID != "" {
		existing, err := readTeamProbe(ctx, tx, openID, false)
		if err != nil {
			return teamProbeStartReply{}, err
		}
		if time.Now().Before(existing.DeadlineAt) {
			if err = activateTeamSelfProbe(ctx, tx, &existing, admin, registration.id, s.Model.ConfigVersion); err != nil {
				return teamProbeStartReply{}, err
			}
			if err = request.save(ctx, tx, fingerprint, openID); err != nil {
				return teamProbeStartReply{}, err
			}
			return teamProbeStartView(existing, registration.id, s.Model.ConfigVersion), tx.Commit()
		}
		// The deadline ends eligibility immediately. Expired probes keep any
		// physical reservation until the node confirms cleanup.
		if _, err = tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET state='timed_out',
 reason='probe_timed_out',reclaimed=reclaimed OR state='pending' WHERE id=$1`, openID); err != nil {
			return teamProbeStartReply{}, err
		}
	}
	probe := teamSupervisorProbeRow{SupervisorID: s.ID, WorkspaceID: principal.WorkspaceID,
		RegistrationID: registration.id, Reclaimed: true}
	var runtime any
	if s.Model.Mode == managementManaged {
		frozen, err := s.Model.frozenRuntime()
		if err != nil {
			return teamProbeStartReply{}, err
		}
		conn, err := p.reserveTeamProbeNode(ctx, tx, principal.WorkspaceID, s.Model.ProbeNodeID, frozen.Engine)
		if err != nil {
			return teamProbeStartReply{}, err
		}
		probe.NodeID, probe.NodeEpoch = &conn.ManagerID, &conn.Epoch
		probe.WorkerRevision, probe.SecretVersion = &conn.Capabilities.WorkerRevision, &s.Model.keyVersion
		probe.Reclaimed, runtime = false, jsonText(frozen)
	}
	probe.teamSupervisorProbe = teamSupervisorProbe{ID: NewID(), ConfigVersion: s.Model.ConfigVersion,
		State: "pending", DeadlineAt: time.Now().UTC().Add(30 * time.Second)}
	if s.Model.Mode == managementSelfManaged && !admin {
		probe.State = "running"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO team_supervisor_probes(id,supervisor_id,workspace_id,registration_id,
 config_version,node_id,node_epoch,worker_revision,secret_version,runtime,state,deadline_at,reclaimed)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, probe.ID, probe.SupervisorID, probe.WorkspaceID, probe.RegistrationID,
		probe.ConfigVersion, probe.NodeID, probe.NodeEpoch, probe.WorkerRevision, probe.SecretVersion, runtime, probe.State, probe.DeadlineAt, probe.Reclaimed)
	if err != nil {
		return teamProbeStartReply{}, err
	}
	if err = request.save(ctx, tx, fingerprint, probe.ID); err != nil {
		return teamProbeStartReply{}, err
	}
	if admin {
		err = recordManagementAction(ctx, tx, actor, action, "supervisor", s.ID, &principal.WorkspaceID, &args.RequestID)
	} else {
		err = auditTeamSupervisor(ctx, tx, principal, action, "succeeded", &args.RequestID, nil)
	}
	if err != nil {
		return teamProbeStartReply{}, err
	}
	return teamProbeStartView(probe, registration.id, s.Model.ConfigVersion), tx.Commit()
}

type teamProbeReportArgs struct {
	RegistrationID string `json:"registrationId"`
	ConfigVersion  int    `json:"configVersion"`
	ProbeID        string `json:"probeId"`
	Status         string `json:"status"`
}

func (p *Postgres) finishTeamSupervisorProbe(ctx context.Context, principal teamSupervisorPrincipal, args teamProbeReportArgs) (teamSupervisorWorkspace, error) {
	if !ValidID(args.ProbeID) || !ValidID(args.RegistrationID) || !validTeamVersion(args.ConfigVersion) ||
		!slices.Contains([]string{"passed", "provider_auth_failed", "provider_unavailable", "probe_failed"}, args.Status) {
		return teamSupervisorWorkspace{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisorWorkspace{}, err
	}
	defer tx.Rollback()
	s, err := lockTeamSupervisorAccess(ctx, tx, principal, true)
	if err != nil {
		return teamSupervisorWorkspace{}, err
	}
	reg, err := lockTeamRegistration(ctx, tx, principal, args.RegistrationID)
	if err != nil {
		return teamSupervisorWorkspace{}, err
	}
	if s.Model.Mode != managementSelfManaged {
		return teamSupervisorWorkspace{}, errManagementAction
	}
	probe, err := readTeamProbe(ctx, tx, args.ProbeID, true)
	if err != nil {
		return teamSupervisorWorkspace{}, err
	}
	if probe.SupervisorID != s.ID || probe.WorkspaceID != principal.WorkspaceID {
		return teamSupervisorWorkspace{}, ErrNotFound
	}
	now := time.Now().UTC()
	if probe.NodeID != nil || probe.RegistrationID != reg.id || probe.ConfigVersion != args.ConfigVersion ||
		s.Model.ConfigVersion != args.ConfigVersion || !now.Before(probe.DeadlineAt) {
		return teamSupervisorWorkspace{}, errTeamProbeStale
	}
	if probe.ResultStatus != nil {
		if *probe.ResultStatus != args.Status {
			return teamSupervisorWorkspace{}, errTeamProbeStale
		}
	} else {
		if probe.State != "running" {
			return teamSupervisorWorkspace{}, errTeamProbeStale
		}
		state, outcome := "failed", "failed"
		var reason *string
		var verified *time.Time
		if args.Status == "passed" {
			state, outcome, verified = "passed", "succeeded", &now
		} else {
			reason = &args.Status
		}
		_, err = tx.ExecContext(ctx, `UPDATE team_supervisor_probes SET state=$2,reason=$3,verified_at=$4,result_status=$5 WHERE id=$1`,
			probe.ID, state, reason, verified, args.Status)
		if err != nil {
			return teamSupervisorWorkspace{}, err
		}
		if err = auditTeamSupervisor(ctx, tx, principal, "team_probe_report", outcome, &probe.ID, reason); err != nil {
			return teamSupervisorWorkspace{}, err
		}
	}
	result, err := p.readTeamSupervisorContext(ctx, tx, s, principal.WorkspaceID)
	if err != nil {
		return teamSupervisorWorkspace{}, err
	}
	return result.Workspace, tx.Commit()
}

type teamManagedProbeCommand struct {
	ProbeID       string        `json:"probeId"`
	SupervisorID  string        `json:"supervisorId"`
	WorkspaceID   string        `json:"workspaceId"`
	ConfigVersion int           `json:"configVersion"`
	SecretVersion int           `json:"secretVersion"`
	Runtime       AuthorRuntime `json:"runtime"`
	DeadlineAt    time.Time     `json:"deadlineAt"`
}

func (p teamSupervisorProbeRow) command() (teamManagedProbeCommand, error) {
	out := teamManagedProbeCommand{
		ProbeID: p.ID, SupervisorID: p.SupervisorID, WorkspaceID: p.WorkspaceID, ConfigVersion: p.ConfigVersion,
		SecretVersion: *p.SecretVersion, DeadlineAt: p.DeadlineAt,
	}
	if json.Unmarshal(p.Runtime, &out.Runtime) != nil || !validAuthorRuntime(&out.Runtime) {
		return teamManagedProbeCommand{}, ErrInvalid
	}
	return out, nil
}
