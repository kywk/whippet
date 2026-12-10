package server

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"strings"

	"github.com/lib/pq"
)

const (
	errTeamRegistration managementError = "stale_registration"
	errTeamHeartbeat    managementError = "stale_heartbeat"
	errTeamProbeStale   managementError = "probe_stale"
	errTeamModel        managementError = "model_not_ready"
	errTeamNode         managementError = "node_unavailable"
	errTeamCapacity     managementError = "no_capacity"
)

var teamOperations = []string{"launch", "dispatch", "set_accepting", "cancel", "stop"}
var teamEngines = []string{"builtin", "vercel", "pi", "codex"}
var teamModelModes = []string{managementManaged, managementSelfManaged}

func validTeamEnum(values, options []string) bool {
	return values != nil && (len(values) == 0 || validManagementEnumList(values, options))
}

func validTeamVersion(version int) bool { return version > 0 && version <= math.MaxInt32 }

type teamSupervisorLimits struct {
	Workers  int `json:"workers"`
	Launches int `json:"launches"`
}

func (l teamSupervisorLimits) valid() bool {
	return l.Workers >= 0 && l.Workers <= 100 && l.Launches >= 0 && l.Launches <= l.Workers
}

type teamSupervisorPolicy struct {
	Name         string               `json:"name"`
	Enabled      bool                 `json:"enabled"`
	WorkspaceIDs []string             `json:"workspaceIds"`
	Operations   []string             `json:"operations"`
	Limits       teamSupervisorLimits `json:"limits"`
}

func (s *teamSupervisorPolicy) normalize() error {
	s.Name = strings.TrimSpace(s.Name)
	if !configName(s.Name) || !s.Limits.valid() || !validTeamEnum(s.Operations, teamOperations) ||
		s.WorkspaceIDs == nil || len(s.WorkspaceIDs) > 100 {
		return ErrInvalid
	}
	for i, id := range s.WorkspaceIDs {
		if !ValidID(id) {
			return ErrInvalid
		}
		s.WorkspaceIDs[i] = strings.ToLower(id)
	}
	slices.Sort(s.WorkspaceIDs)
	if len(slices.Compact(slices.Clone(s.WorkspaceIDs))) != len(s.WorkspaceIDs) {
		return ErrInvalid
	}
	operations := make([]string, 0, len(s.Operations))
	for _, operation := range teamOperations {
		if slices.Contains(s.Operations, operation) {
			operations = append(operations, operation)
		}
	}
	s.Operations = operations
	return nil
}

type teamSupervisor struct {
	teamSupervisorPolicy
	ID         string                    `json:"id"`
	Revision   int                       `json:"revision"`
	Model      teamSupervisorModel       `json:"model"`
	Workspaces []teamSupervisorWorkspace `json:"workspaces"`
}

func readTeamSupervisor(ctx context.Context, q queryDB, id string, lock bool) (teamSupervisor, error) {
	query := `SELECT id,name,enabled,revision,operations,max_workers,max_launches,model_source,engine,provider,model,
 profile_id,probe_node_id,config_version,key_version,key_ciphertext IS NOT NULL FROM team_supervisors WHERE id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	var s teamSupervisor
	var operations pq.StringArray
	err := q.QueryRowContext(ctx, query, id).Scan(&s.ID, &s.Name, &s.Enabled, &s.Revision, &operations,
		&s.Limits.Workers, &s.Limits.Launches, &s.Model.Mode, &s.Model.Engine, &s.Model.Provider, &s.Model.Model,
		&s.Model.ProfileID, &s.Model.ProbeNodeID, &s.Model.ConfigVersion, &s.Model.keyVersion, &s.Model.keyConfigured)
	s.Operations = operations
	s.Model.project()
	return s, dbError(err)
}

func (p *Postgres) teamSupervisorView(ctx context.Context, q queryDB, s teamSupervisor) (teamSupervisor, error) {
	workspaces, err := p.teamSupervisorWorkspaces(ctx, q, s, nil)
	if err != nil {
		return teamSupervisor{}, err
	}
	s.Workspaces = workspaces
	s.WorkspaceIDs = make([]string, 0, len(workspaces))
	for _, workspace := range workspaces {
		s.WorkspaceIDs = append(s.WorkspaceIDs, workspace.WorkspaceID)
	}
	return s, nil
}

func (p *Postgres) teamSupervisorList(ctx context.Context, actor platformActor, workspace, after string, limit int) (managementPage[teamSupervisor], error) {
	tx, err := p.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return managementPage[teamSupervisor]{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return managementPage[teamSupervisor]{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.id FROM team_supervisors s
 WHERE (NULLIF($1,'') IS NULL OR s.id>NULLIF($1,'')::uuid)
 AND (NULLIF($2,'') IS NULL OR EXISTS(SELECT FROM team_supervisor_workspaces g WHERE g.supervisor_id=s.id AND g.workspace_id=NULLIF($2,'')::uuid AND g.granted))
 ORDER BY s.id LIMIT $3`, after, workspace, limit+1)
	if err != nil {
		return managementPage[teamSupervisor]{}, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return managementPage[teamSupervisor]{}, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return managementPage[teamSupervisor]{}, err
	}
	page := paginateManagement(ids, limit, func(id string) string { return id })
	out := managementPage[teamSupervisor]{Items: make([]teamSupervisor, 0, len(page.Items)), NextAfter: page.NextAfter}
	for _, id := range page.Items {
		s, err := readTeamSupervisor(ctx, tx, id, false)
		if err == nil {
			s, err = p.teamSupervisorView(ctx, tx, s)
		}
		if err != nil {
			return managementPage[teamSupervisor]{}, err
		}
		out.Items = append(out.Items, s)
	}
	return out, tx.Commit()
}

func (p *Postgres) getTeamSupervisor(ctx context.Context, actor platformActor, id string) (teamSupervisor, error) {
	tx, err := p.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return teamSupervisor{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisor{}, err
	}
	return p.commitTeamSupervisorView(ctx, tx, id)
}

func (p *Postgres) commitTeamSupervisorView(ctx context.Context, tx *sql.Tx, id string) (teamSupervisor, error) {
	s, err := readTeamSupervisor(ctx, tx, id, false)
	if err == nil {
		s, err = p.teamSupervisorView(ctx, tx, s)
	}
	if err != nil {
		return teamSupervisor{}, err
	}
	return s, tx.Commit()
}

func lockTeamPolicyWorkspaces(ctx context.Context, tx *sql.Tx, ids []string) (map[string]workspaceArchiveStatus, error) {
	states := make(map[string]workspaceArchiveStatus, len(ids))
	for _, id := range ids {
		status, err := lockWorkspaceWorkStatus(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		states[id] = status
	}
	return states, nil
}

func setTeamSupervisorGrants(ctx context.Context, tx *sql.Tx, id string, policy teamSupervisorPolicy) error {
	if _, err := tx.ExecContext(ctx, `UPDATE team_supervisor_workspaces SET
 granted=workspace_id=ANY($2::uuid[]),credential_hash=NULL WHERE supervisor_id=$1 AND (NOT $3 OR NOT workspace_id=ANY($2::uuid[]))`,
		id, pq.Array(policy.WorkspaceIDs), policy.Enabled); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_supervisor_workspaces(supervisor_id,workspace_id)
 SELECT $1,unnest($2::uuid[]) ON CONFLICT(workspace_id,supervisor_id) DO UPDATE SET granted=true`,
		id, pq.Array(policy.WorkspaceIDs)); err != nil {
		return err
	}
	return cancelTeamProbes(ctx, tx, "token_revoked", `supervisor_id=$2 AND (NOT $3 OR NOT workspace_id=ANY($4::uuid[]))`,
		id, policy.Enabled, pq.Array(policy.WorkspaceIDs))
}

func (p *Postgres) createTeamSupervisor(ctx context.Context, actor platformActor, policy teamSupervisorPolicy, mode, requestID string) (teamSupervisor, bool, error) {
	if policy.normalize() != nil || !slices.Contains(teamModelModes, mode) || !ValidID(requestID) {
		return teamSupervisor{}, false, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisor{}, false, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisor{}, false, err
	}
	receipt := adminTeamRequest(actor, "", "create_supervisor", requestID)
	id, digest, err := receipt.lookup(ctx, tx, struct {
		teamSupervisorPolicy
		Mode string
	}{policy, mode})
	if err != nil {
		return teamSupervisor{}, false, err
	}
	if id != "" {
		s, err := p.commitTeamSupervisorView(ctx, tx, id)
		return s, false, err
	}
	states, err := lockTeamPolicyWorkspaces(ctx, tx, policy.WorkspaceIDs)
	if err != nil {
		return teamSupervisor{}, false, err
	}
	for _, id := range policy.WorkspaceIDs {
		if err = states[id].workError(); err != nil {
			return teamSupervisor{}, false, err
		}
	}
	id = NewID()
	_, err = tx.ExecContext(ctx, `INSERT INTO team_supervisors(id,name,enabled,operations,max_workers,max_launches,model_source)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, id, policy.Name, policy.Enabled, pq.Array(policy.Operations), policy.Limits.Workers, policy.Limits.Launches, mode)
	if err != nil {
		return teamSupervisor{}, false, err
	}
	if err = setTeamSupervisorGrants(ctx, tx, id, policy); err != nil {
		return teamSupervisor{}, false, err
	}
	if err = receipt.save(ctx, tx, digest, id); err != nil {
		return teamSupervisor{}, false, err
	}
	if err = recordManagementAction(ctx, tx, actor, "create_supervisor", "supervisor", id, nil, &requestID); err != nil {
		return teamSupervisor{}, false, err
	}
	s, err := p.commitTeamSupervisorView(ctx, tx, id)
	return s, true, err
}

func (p *Postgres) setTeamSupervisor(ctx context.Context, actor platformActor, id string, revision int, policy teamSupervisorPolicy) (teamSupervisor, error) {
	if !ValidID(id) || !validTeamVersion(revision) || policy.normalize() != nil {
		return teamSupervisor{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return teamSupervisor{}, err
	}
	defer tx.Rollback()
	if err = lockManagementSuperAdmin(ctx, tx, actor); err != nil {
		return teamSupervisor{}, err
	}
	states, err := lockTeamPolicyWorkspaces(ctx, tx, policy.WorkspaceIDs)
	if err != nil {
		return teamSupervisor{}, err
	}
	current, err := readTeamSupervisor(ctx, tx, id, true)
	if err != nil {
		return teamSupervisor{}, err
	}
	if current.Revision != revision {
		return teamSupervisor{}, errManagementStale
	}
	current, err = p.teamSupervisorView(ctx, tx, current)
	if err != nil {
		return teamSupervisor{}, err
	}
	for _, workspace := range policy.WorkspaceIDs {
		if !slices.Contains(current.WorkspaceIDs, workspace) {
			if err = states[workspace].workError(); err != nil {
				return teamSupervisor{}, err
			}
		}
	}
	if current.Name == policy.Name && current.Enabled == policy.Enabled && current.Limits == policy.Limits &&
		slices.Equal(current.Operations, policy.Operations) && slices.Equal(current.WorkspaceIDs, policy.WorkspaceIDs) {
		return current, tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `UPDATE team_supervisors SET name=$2,enabled=$3,operations=$4,max_workers=$5,max_launches=$6,
 revision=revision+1 WHERE id=$1`, id, policy.Name, policy.Enabled, pq.Array(policy.Operations), policy.Limits.Workers, policy.Limits.Launches)
	if err != nil {
		return teamSupervisor{}, err
	}
	if err = setTeamSupervisorGrants(ctx, tx, id, policy); err != nil {
		return teamSupervisor{}, err
	}
	if err = recordManagementAction(ctx, tx, actor, "set_supervisor", "supervisor", id, nil, nil); err != nil {
		return teamSupervisor{}, err
	}
	return p.commitTeamSupervisorView(ctx, tx, id)
}
