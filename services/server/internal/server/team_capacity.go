package server

import (
	"context"
	"slices"
)

func (p *Postgres) fillTeamSupervisorCapacity(ctx context.Context, q queryDB, s teamSupervisor, w *teamSupervisorWorkspace, assigned, retained int) error {
	capacity := &w.Capacity
	capacity.AssignedWorkers, capacity.RetainedLaunches = assigned, retained
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM team_dispatches d JOIN runs r ON r.id=d.run_id
 WHERE d.supervisor_id=$1 AND d.workspace_id=$2 AND d.state='active' AND r.status IN ('dispatched','running','collecting','cancelling')`,
		s.ID, w.WorkspaceID).Scan(&capacity.Running)
	if err != nil || w.Connection != "online" || w.RegistrationID == nil || w.Capabilities == nil {
		return err
	}
	var launches, dispatches int
	err = q.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM team_workers t JOIN team_supervisor_registrations r
  ON t.launch_registration_id=r.connection_id AND t.launch_sequence=r.heartbeat_sequence WHERE r.connection_id=$1),
 (SELECT count(*) FROM team_dispatches d JOIN team_supervisor_registrations r
  ON d.registration_id=r.connection_id AND d.heartbeat_sequence=r.heartbeat_sequence WHERE r.connection_id=$1)`, *w.RegistrationID).Scan(&launches, &dispatches)
	if err != nil {
		return err
	}
	zero := 0
	if !slices.Contains(w.AllowedOperations, "launch") {
		capacity.Launchable = &zero
	} else if capacity.ReportedFreeLaunches != nil {
		limit := max(0, min(s.Limits.Workers-assigned, w.Capabilities.MaxWorkers-assigned, s.Limits.Launches-retained,
			w.Capabilities.MaxLaunches-retained, *capacity.ReportedFreeLaunches-launches))
		if limit == 0 {
			capacity.Launchable = &zero
		} else {
			available, known, err := p.teamWorkspaceLaunchSlots(ctx, q, w.WorkspaceID, w.Capabilities.Engines)
			if err != nil {
				return err
			}
			if known {
				value := min(limit, available)
				capacity.Launchable = &value
			}
		}
	}
	if !slices.Contains(w.AllowedOperations, "dispatch") {
		capacity.Dispatchable = &zero
		return nil
	}
	if capacity.ReportedFreeDispatches != nil {
		limit := max(0, *capacity.ReportedFreeDispatches-dispatches)
		if limit == 0 {
			capacity.Dispatchable = &zero
			return nil
		}
		available, unknown, err := p.teamWorkspaceDispatchSlots(ctx, q, s.ID, w)
		if err != nil {
			return err
		}
		if available > 0 || !unknown {
			value := min(limit, available)
			capacity.Dispatchable = &value
		}
	}
	return nil
}

func (p *Postgres) teamWorkspaceLaunchSlots(ctx context.Context, q queryDB, workspace string, engines []string) (available int, known bool, err error) {
	for _, conn := range p.activeNodeConnections() {
		matches := slices.ContainsFunc(engines, conn.acceptsTeamLaunch)
		if !matches {
			continue
		}
		node, err := readSiteAIManager(ctx, q, conn.ManagerID, false)
		if err != nil {
			return 0, false, err
		}
		if node.allows(workspace) {
			occupied, err := siteAIManagerOccupancy(ctx, q, node.ID)
			if err != nil {
				return 0, false, err
			}
			available += conn.available(node.Capacity, occupied)
			known = true
		}
	}
	return available, known, nil
}

func (p *Postgres) teamWorkspaceDispatchSlots(ctx context.Context, q queryDB, supervisor string, w *teamSupervisorWorkspace) (available int, unknown bool, err error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM team_workers WHERE workspace_id=$1 AND supervisor_id=$2 AND NOT process_reclaimed`, w.WorkspaceID, supervisor)
	if err != nil {
		return 0, false, err
	}
	ids, err := scanTeamIDs(rows)
	if err != nil {
		return 0, false, err
	}
	for _, id := range ids {
		worker, err := readTeamWorker(ctx, q, id, false)
		if err == nil {
			worker, err = p.teamWorkerView(ctx, q, worker, false)
		}
		if err != nil {
			return 0, false, err
		}
		if worker.Capacity.Available == nil {
			unknown = true
			continue
		}
		caps := worker.Capabilities
		if *worker.Capacity.Available == 0 || caps == nil || !slices.Contains(w.Capabilities.Engines, caps.Engine) {
			continue
		}
		for _, kind := range w.Capabilities.RunKinds {
			if !slices.Contains(caps.RunKinds, kind) {
				continue
			}
			if kind != "author" || (w.Readiness == "ready" && slices.ContainsFunc(caps.SkillIDs, func(skill string) bool {
				return slices.Contains(w.Capabilities.SkillIDs, skill)
			})) {
				available++
				break
			}
		}
	}
	return available, unknown, nil
}
