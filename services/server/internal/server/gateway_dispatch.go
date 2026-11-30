package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

const gatewayBrowserVerifyCapability = "whippet.browser.verify"

type gatewayDispatch struct {
	run, workspace, project, actor string
	engine, kind                   string
	agentID, modelID               string
	allowedTools                   []string
	actorToken                     *string
	test, manager, hostAttempt     *string
	task, attempt, node            *string
	version                        *int64
	status                         string
	rejectedCapability             string
	started                        bool
	remoteCancelling               bool
	result                         *string
	submission                     []byte
	budget                         *AuthorBudget
}

const gatewayDispatchSelect = `SELECT g.run_id,g.workspace_id,g.project_id,COALESCE(g.actor_id,'whippet-mcp:'||g.actor_token_id::text),r.author_engine,r.kind,g.actor_token_id,r.test_id,r.manager_id,r.attempt_id,
	g.task_id,g.gateway_attempt_id,g.node_id,g.lease_version,r.status,COALESCE(g.rejected_capability,''),g.submit_started,g.remote_cancelling,g.worker_result,g.submission,COALESCE(g.submission->>'agent_id',''),COALESCE(g.assignment_model_id,g.submission->>'model_id','')
	FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id AND r.workspace_id=g.workspace_id`

func scanGatewayDispatch(row scanner) (gatewayDispatch, error) {
	var d gatewayDispatch
	err := row.Scan(&d.run, &d.workspace, &d.project, &d.actor, &d.engine, &d.kind, &d.actorToken, &d.test, &d.manager, &d.hostAttempt,
		&d.task, &d.attempt, &d.node, &d.version, &d.status, &d.rejectedCapability, &d.started, &d.remoteCancelling, &d.result, &d.submission, &d.agentID, &d.modelID)
	return d, dbError(err)
}

func (d gatewayDispatch) owns(task agentgateway.Task) bool {
	return d.matchesTask(task) && task.Capability == d.capability()
}

func (d gatewayDispatch) matchesTask(task agentgateway.Task) bool {
	if d.task == nil || task.ID != *d.task || task.ProjectID != d.project || task.WorkspaceID != d.workspace ||
		task.UserID != d.actor || task.AgentID != d.agentID {
		return false
	}
	if task.Attempt == nil {
		return d.attempt == nil
	}
	a := task.Attempt
	return agentgateway.ValidID(a.ID) && agentgateway.ValidID(a.NodeID) && a.Version > 0 &&
		(d.attempt == nil || d.matchesLease(a.ID, a.NodeID, a.Version))
}

func (d gatewayDispatch) matchesLease(attempt, node string, version int64) bool {
	return d.attempt != nil && *d.attempt == attempt && stringValue(d.node) == node && d.version != nil && *d.version == version
}

func (d gatewayDispatch) capability() string {
	if d.kind == "validation" {
		return gatewayBrowserVerifyCapability
	}
	if d.engine == "external" {
		return gatewayExternalCapability
	}
	return gatewayAuthorCapability
}

func (d gatewayDispatch) lease() agentgateway.Lease {
	return agentgateway.Lease{AttemptID: stringValue(d.attempt), Version: *d.version}
}

func (d gatewayDispatch) resultRef() string {
	return "whippet:" + d.run + ":" + stringValue(d.hostAttempt)
}

func gatewayActorAllowed(ctx context.Context, q queryDB, d gatewayDispatch) (bool, error) {
	if d.actorToken != nil {
		var allowed bool
		err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM agent_tokens t JOIN workspaces w ON w.id=t.workspace_id
			WHERE t.id=$1 AND w.id=$2 AND t.revoked_at IS NULL AND t.team_worker_id IS NULL AND w.archive_status='active')`, *d.actorToken, d.workspace).Scan(&allowed)
		return allowed, err
	}
	var site siteRole
	var member memberRole
	var workspace workspaceArchiveStatus
	err := q.QueryRowContext(ctx, `SELECT u.site_role,COALESCE(m.role,'none'),w.archive_status
		FROM platform_users u JOIN workspaces w ON w.id=$2
		LEFT JOIN workspace_memberships m ON m.user_id=u.id AND m.workspace_id=w.id
		WHERE u.id=$1`, d.actor, d.workspace).Scan(&site, &member, &workspace)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	permissions := permissionsForWorkspace(site, member)
	return workspace == workspaceActive && (d.test != nil && permissions.ManageTests || d.test == nil && permissions.ManageSettings), err
}

type gatewayController struct {
	store        *Postgres
	engine       *Engine
	heartbeatDue time.Time
	draining     bool
	claimID      string
	external     bool
}

func (c *gatewayController) node() (*agentgateway.Node, string) {
	g := c.store.gateway
	if c.external {
		return g.external, g.config.ExternalNodeID
	}
	return g.node, g.config.NodeID
}

func gatewayAPICode(err error, code string) bool {
	var response *agentgateway.APIError
	return errors.As(err, &response) && response.Code == code
}

func gatewayCallContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 3*time.Second)
}

func (c *gatewayController) step(ctx context.Context) error {
	p := c.store
	integration := p.gateway
	conn := p.nodeConnection(integration.config.ManagerID)
	draining := !conn.GatewayAuthor || !conn.online(time.Now())
	engine := "builtin"
	if c.external {
		draining, engine = false, "external"
	}
	var controlErr error
	if c.heartbeatDue.IsZero() || time.Now().After(c.heartbeatDue) || c.draining != draining || c.claimID != "" {
		controlErr = c.heartbeat(ctx, draining)
	}
	// Process different runs independently. One invalid or unavailable task
	// must not prevent cleanup of unrelated work or renewal of active leases.
	// Queued runs still need polling after receipt, since remote cancellation
	// can settle a task before the node ever sees an assignment for it.
	rows, err := p.DB.QueryContext(ctx, `SELECT g.run_id FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id
		WHERE g.settled_at IS NULL AND r.author_engine=$1 AND (g.task_id IS NULL OR g.worker_result IS NOT NULL
		  OR r.status IN ('queued','cancelling','cancelled','failed','timed_out','interrupted')
		  OR NOT EXISTS(SELECT FROM workspaces w LEFT JOIN platform_users u ON u.id=g.actor_id
		    LEFT JOIN workspace_memberships m ON m.workspace_id=w.id AND m.user_id=u.id
		    LEFT JOIN agent_tokens t ON t.id=g.actor_token_id AND t.workspace_id=w.id AND t.revoked_at IS NULL
		    WHERE w.id=g.workspace_id AND w.archive_status='active'
		    AND (t.id IS NOT NULL OR u.site_role IN ('superadmin','site_admin') OR m.role='workspace_admin' OR (r.test_id IS NOT NULL AND m.role='qa'))))
		ORDER BY g.checked_at,g.run_id LIMIT 8`, engine)
	if err != nil {
		return errors.Join(controlErr, err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return errors.Join(controlErr, err)
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return errors.Join(controlErr, err)
	}
	for _, id := range ids {
		callCtx, cancel := gatewayCallContext(ctx)
		controlErr = errors.Join(controlErr, c.reconcile(callCtx, id))
		cancel()
		if time.Now().After(c.heartbeatDue) {
			break
		}
	}
	if c.external || draining || c.heartbeatDue.IsZero() || time.Now().After(c.heartbeatDue) || c.claimID != "" {
		return controlErr
	}
	manager, err := readSiteAIManager(ctx, p.DB, integration.config.ManagerID, false)
	if err != nil {
		return errors.Join(controlErr, err)
	}
	occupied, err := siteAIManagerOccupancy(ctx, p.DB, manager.ID)
	if err != nil || conn.available(manager.Capacity, occupied) == 0 || manager.Control != "enabled" {
		return errors.Join(controlErr, err)
	}
	c.claimID = NewID()
	callCtx, cancel := gatewayCallContext(ctx)
	assignment, err := integration.node.Claim(callCtx, c.claimID)
	cancel()
	if err != nil {
		return errors.Join(controlErr, err)
	}
	c.claimID = ""
	if assignment != nil {
		controlErr = errors.Join(controlErr, c.bind(ctx, *assignment))
	}
	return controlErr
}

func (c *gatewayController) heartbeat(ctx context.Context, draining bool) error {
	p := c.store
	g := p.gateway
	node, nodeID := c.node()
	callCtx, cancel := gatewayCallContext(ctx)
	defer cancel()
	var heartbeat agentgateway.Heartbeat
	var err error
	if c.heartbeatDue.IsZero() {
		capabilities, models := []string{gatewayAuthorCapability, gatewayBrowserVerifyCapability}, g.config.ModelIDs
		if c.external {
			capabilities, models = []string{gatewayExternalCapability}, []string{}
		}
		if !c.external && g.direct != nil {
			heartbeat, err = node.RegisterDirect(callCtx, capabilities, g.config.ProjectID, g.direct.ReadyIDs(), draining)
		} else {
			heartbeat, err = node.Register(callCtx, capabilities, models, draining)
		}
	} else {
		leases := []agentgateway.Lease{}
		if !draining {
			rows, err := p.DB.QueryContext(callCtx, `SELECT g.gateway_attempt_id,g.lease_version FROM gateway_author_dispatches g
				WHERE g.settled_at IS NULL AND g.rejected_capability IS NULL AND g.node_id=$1 AND (NOT $2 OR EXISTS(
				 SELECT FROM external_author_claims a JOIN agent_tokens t ON t.id=a.token_id
				 WHERE a.run_id=g.run_id AND a.state='active' AND t.revoked_at IS NULL
				 AND (a.expires_at>now() OR g.worker_result IS NOT NULL)))`, nodeID, c.external)
			if err != nil {
				return err
			}
			for rows.Next() {
				var lease agentgateway.Lease
				if err := rows.Scan(&lease.AttemptID, &lease.Version); err != nil {
					rows.Close()
					return err
				}
				leases = append(leases, lease)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		heartbeat, err = node.Heartbeat(callCtx, leases, draining)
	}
	if err == nil && !c.external && g.direct != nil && (heartbeat.Agent.ID != nodeID || heartbeat.Agent.Kind != "manager" || heartbeat.Agent.Route != "node_direct") {
		err = errGatewayUnavailable
	}
	if err != nil {
		// Re-register if the service lost its node session. Retry an uncertain
		// claim only after inventory has been read successfully.
		c.heartbeatDue = time.Time{}
		return err
	}
	c.heartbeatDue = time.Now().Add(time.Duration(max(1, heartbeat.IntervalSeconds/2)) * time.Second)
	c.draining = draining
	c.claimID = ""
	var errs error
	for _, assignment := range heartbeat.Assignments {
		errs = errors.Join(errs, c.bind(ctx, assignment))
	}
	return errs
}

func (c *gatewayController) bind(ctx context.Context, assignment agentgateway.Assignment) error {
	p := c.store
	g := p.gateway
	node, nodeID := c.node()
	if !agentgateway.ValidID(assignment.AttemptID) || assignment.Version <= 0 || !agentgateway.ValidID(assignment.TaskID) {
		return ErrInvalid
	}
	d, err := scanGatewayDispatch(p.DB.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.task_id=$1 AND g.settled_at IS NULL`, assignment.TaskID))
	if errors.Is(err, ErrNotFound) {
		// The dedicated node accepts only Whippet author tasks. No matching
		// durable receipt means no domain process was started for this attempt.
		callCtx, cancel := gatewayCallContext(ctx)
		defer cancel()
		status := "failed"
		if assignment.CancelRequested {
			status = "cancelled"
		}
		_, err := node.Finish(callCtx, assignment.Lease, status, "")
		return err
	}
	if err != nil {
		return err
	}
	if d.project != g.config.ProjectID || d.attempt != nil && !d.matchesLease(assignment.AttemptID, nodeID, assignment.Version) {
		return ErrNotFound
	}
	if !assignment.CancelRequested {
		var input gatewayAuthorInput
		if assignment.ProjectID != d.project || assignment.WorkspaceID != d.workspace || assignment.UserID != d.actor ||
			assignment.AgentID != d.agentID || assignment.Capability != d.capability() || json.Unmarshal(assignment.Input, &input) != nil || input.RunID != d.run {
			return ErrNotFound
		}
	}
	if d.rejectedCapability != "" {
		return ErrNotFound
	}
	if assignment.CancelRequested && d.attempt == nil {
		// Cancellation envelopes omit the task scope. Verify a previously
		// unseen attempt against the consumer view before recording its lease.
		callCtx, cancel := gatewayCallContext(ctx)
		defer cancel()
		task, err := g.project.Lookup(callCtx, d.actor, *d.task)
		if err != nil {
			return err
		}
		if !d.matchesTask(task) || task.Attempt == nil || task.Attempt.ID != assignment.AttemptID ||
			task.Attempt.NodeID != nodeID || task.Attempt.Version != assignment.Version {
			return ErrNotFound
		}
		if task.Capability != d.capability() {
			return p.reconcileGatewayCapabilityMismatch(callCtx, d, task)
		}
		if task.Status != "cancelling" {
			return nil
		}
	}
	if (d.engine == "external") != c.external {
		return ErrNotFound
	}
	if !c.external && d.kind != "validation" && !assignment.CancelRequested {
		if g.direct != nil {
			if assignment.ModelRoute != "node_direct" || !assignment.ExpiresAt.After(time.Now()) ||
				!slices.Contains(g.direct.ReadyIDs(), assignment.ModelID) {
				return ErrInvalid
			}
		} else if assignment.ModelRoute != "" && assignment.ModelRoute != "gateway" {
			return ErrInvalid
		}
	}
	if c.external {
		return p.bindExternalGatewayAssignment(ctx, d, assignment)
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = lockWorkspaceWorkStatus(ctx, tx, d.workspace); err != nil {
		return err
	}
	manager, err := readSiteAIManager(ctx, tx, g.config.ManagerID, true)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	d, err = scanGatewayDispatch(tx.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL FOR UPDATE OF r,g`, d.run))
	if err != nil {
		return err
	}
	if d.rejectedCapability != "" || d.attempt != nil && !d.matchesLease(assignment.AttemptID, nodeID, assignment.Version) {
		return ErrConflict
	}
	if d.attempt == nil {
		if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET gateway_attempt_id=$2,lease_version=$3,node_id=$4,assignment_model_id=$5 WHERE run_id=$1`,
			d.run, assignment.AttemptID, assignment.Version, g.config.NodeID, assignment.ModelID); err != nil {
			return err
		}
	}
	allowed, err := gatewayActorAllowed(ctx, tx, d)
	if err != nil {
		return err
	}
	if d.kind != "validation" && g.direct != nil {
		if assignment.CancelRequested || !allowed || d.remoteCancelling || d.status == "cancelling" || Terminal(d.status) {
			g.leases.stop(assignment.Lease)
		} else {
			g.leases.renew(assignment.Lease, assignment.ExpiresAt)
		}
	}
	if assignment.CancelRequested || !allowed {
		if assignment.CancelRequested {
			if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET remote_cancelling=true WHERE run_id=$1`, d.run); err != nil {
				return err
			}
		}
		if err = cancelGatewayRun(ctx, tx, d.run); err != nil {
			return err
		}
		return tx.Commit()
	}
	if d.hostAttempt != nil || d.status != "queued" || manager.ID == "" {
		return tx.Commit()
	}
	if !manager.allows(d.workspace) {
		if err = cancelGatewayRun(ctx, tx, d.run); err != nil {
			return err
		}
		return tx.Commit()
	}
	conn := p.nodeConnection(manager.ID)
	occupied, err := siteAIManagerOccupancy(ctx, tx, manager.ID)
	if err != nil {
		return err
	}
	if !conn.GatewayAuthor || !conn.online(time.Now()) || conn.available(manager.Capacity, occupied) == 0 {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET manager_id=$2,attempt_id=$3,status='dispatched',slot_released=false WHERE id=$1`,
		d.run, manager.ID, NewID()); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if c.engine != nil {
		c.engine.Wake()
	}
	return nil
}

func cancelGatewayRun(ctx context.Context, q siteAIExecer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status='cancelling' WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, run)
	return err
}

func (c *gatewayController) reconcile(ctx context.Context, runID string) error {
	p := c.store
	g := p.gateway
	if _, err := p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET checked_at=now() WHERE run_id=$1`, runID); err != nil {
		return err
	}
	d, err := scanGatewayDispatch(p.DB.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL`, runID))
	if err != nil {
		return err
	}
	if d.project != g.config.ProjectID {
		return errGatewayUnavailable
	}
	allowed, err := gatewayActorAllowed(ctx, p.DB, d)
	if err != nil {
		return err
	}
	stopping := !allowed || d.status == "cancelling" || Terminal(d.status)
	if d.task == nil {
		if stopping && !d.started {
			return p.settleGatewayDispatch(ctx, d, "cancelled")
		}
		var request agentgateway.Submission
		if err = json.Unmarshal(d.submission, &request); err != nil {
			return err
		}
		if !d.started {
			agents, err := g.project.Agents(ctx, d.actor, d.workspace)
			if err != nil {
				if gatewayAPICode(err, "policy_denied") || gatewayAPICode(err, "not_found") {
					return p.settleGatewayDispatch(ctx, d, "failed")
				}
				return err
			}
			if !slices.ContainsFunc(agents, func(agent agentgateway.Agent) bool {
				return agent.ID == request.AgentID && agentgateway.ValidID(agent.ID) &&
					(agent.Capability == "" || agent.Capability == d.capability())
			}) {
				return p.settleGatewayDispatch(ctx, d, "failed")
			}
			res, err := p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches g SET submit_started=true FROM runs r
				WHERE g.run_id=$1 AND r.id=g.run_id AND r.status='queued' AND g.settled_at IS NULL AND NOT g.submit_started`, d.run)
			if err != nil {
				return err
			}
			if changed, _ := res.RowsAffected(); changed != 1 {
				return nil // Cancellation or another reconciliation won admission.
			}
		}
		taskID, err := g.project.Submit(ctx, d.actor, request)
		if err != nil {
			// A definitive rejection is safe to settle on the first delivery.
			// After an ambiguous response a retry cannot rule out earlier acceptance.
			if !d.started && (gatewayAPICode(err, "policy_denied") || gatewayAPICode(err, "not_found") || gatewayAPICode(err, "invalid_request")) {
				d.started = true // This delivery acquired submit_started before sending.
				return p.settleGatewayDispatch(ctx, d, "failed")
			}
			return err
		}
		_, err = p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET task_id=$2 WHERE run_id=$1 AND task_id IS NULL`, d.run, taskID)
		return err
	}
	if d.rejectedCapability != "" {
		task, err := g.project.Lookup(ctx, d.actor, *d.task)
		if err != nil {
			return err
		}
		return p.reconcileGatewayCapabilityMismatch(ctx, d, task)
	}
	if d.engine == "external" {
		return p.reconcileExternalGateway(ctx, d, stopping)
	}
	if stopping {
		if d.kind != "validation" && g.direct != nil && d.attempt != nil {
			g.leases.stop(d.lease())
		}
		if err = cancelGatewayRun(ctx, p.DB, d.run); err != nil {
			return err
		}
	}
	var task agentgateway.Task
	switch {
	case d.remoteCancelling && d.attempt != nil && (d.hostAttempt == nil || d.result != nil):
		// A revoked consumer key blocks domain operations. The original node
		// can still acknowledge an observed cancellation after cleanup.
		task, err = g.finishGatewayRun(ctx, d, "cancelled", "")
	case d.remoteCancelling:
		return nil // Wait for the Manager's reclamation receipt.
	case stopping:
		task, err = g.project.Cancel(ctx, d.actor, *d.task)
	default:
		task, err = g.project.Lookup(ctx, d.actor, *d.task)
	}
	if err != nil {
		return err
	}
	if !d.owns(task) {
		return p.reconcileGatewayCapabilityMismatch(ctx, d, task)
	}
	if task.Status == "running" || task.Status == "cancelling" {
		if task.Status == "cancelling" && d.attempt != nil && task.Attempt != nil && task.Attempt.ID == *d.attempt && task.Attempt.Version == *d.version && task.Attempt.NodeID == g.config.NodeID {
			if _, err = p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET remote_cancelling=true WHERE run_id=$1`, d.run); err != nil {
				return err
			}
		}
		// A cancelled assignment may never have had a local Worker. Otherwise
		// only the Manager's terminal receipt proves container reclamation.
		if d.attempt == nil || d.hostAttempt != nil && d.result == nil ||
			task.Attempt == nil || task.Attempt.ID != *d.attempt || task.Attempt.Version != *d.version || task.Attempt.NodeID != g.config.NodeID {
			return nil
		}
		status, ref := "cancelled", ""
		if task.Status == "running" {
			if d.result == nil {
				return nil
			}
			status = *d.result
			if status == "timed_out" {
				status = "failed"
			}
			if status == "succeeded" {
				var saved bool
				query := `SELECT EXISTS(SELECT FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name='author.json')`
				if d.kind == "validation" {
					query = `SELECT count(*)=2 FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name IN ('report.html','results.json')`
				}
				if err = p.DB.QueryRowContext(ctx, query, d.run, d.hostAttempt).Scan(&saved); err != nil {
					return err
				}
				if saved {
					ref = d.resultRef()
				} else {
					status = "failed"
				}
			}
		}
		task, err = g.finishGatewayRun(ctx, d, status, ref)
		if err != nil {
			return err
		}
		if !d.owns(task) {
			return ErrNotFound
		}
	}
	switch task.Status {
	case "cancelled":
		return p.settleGatewayDispatch(ctx, d, "cancelled")
	case "failed":
		if stringValue(d.result) == "timed_out" {
			return p.settleGatewayDispatch(ctx, d, "timed_out")
		}
		return p.settleGatewayDispatch(ctx, d, "failed")
	case "succeeded":
		if d.result == nil || *d.result != "succeeded" || d.hostAttempt == nil || task.ResultRef != d.resultRef() ||
			task.Attempt == nil || task.Attempt.ID != stringValue(d.attempt) || task.Attempt.NodeID != g.config.NodeID || d.version == nil || task.Attempt.Version != *d.version {
			return ErrConflict
		}
		return p.settleGatewayDispatch(ctx, d, "succeeded")
	default:
		return nil
	}
}

func (d gatewayDispatch) matchesCapabilityMismatch(task agentgateway.Task) bool {
	return d.hostAttempt == nil && d.agentID != "" && d.matchesTask(task) && agentgateway.ValidID(task.Capability) &&
		task.Capability != d.capability() && (d.rejectedCapability == "" || task.Capability == d.rejectedCapability) &&
		(task.Attempt != nil || task.Status != "running" && task.Status != "cancelling")
}

func (p *Postgres) recordGatewayCapabilityMismatch(ctx context.Context, d gatewayDispatch, task agentgateway.Task) (gatewayDispatch, error) {
	if !d.matchesCapabilityMismatch(task) {
		return d, ErrNotFound
	}
	if d.rejectedCapability != "" && (d.attempt != nil || task.Attempt == nil) {
		return d, nil
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	// Lock against both managed dispatch and MCP claim. There can be no local
	// Worker to reclaim on this path. An admitted local attempt uses its
	// ordinary, capability-matched reconciliation.
	d, err = scanGatewayDispatch(tx.QueryRowContext(ctx, gatewayDispatchSelect+
		` WHERE g.run_id=$1 AND g.settled_at IS NULL FOR UPDATE OF r,g`, d.run))
	if err != nil {
		return d, err
	}
	if !d.matchesCapabilityMismatch(task) {
		return d, ErrNotFound
	}
	d.rejectedCapability = task.Capability
	if a := task.Attempt; a != nil {
		d.attempt, d.node, d.version = &a.ID, &a.NodeID, &a.Version
	}
	if _, err := tx.ExecContext(ctx, `UPDATE gateway_author_dispatches
		SET rejected_capability=$2,gateway_attempt_id=$3,node_id=$4,lease_version=$5 WHERE run_id=$1`,
		d.run, d.rejectedCapability, d.attempt, d.node, d.version); err != nil {
		return d, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='cancelling',error=COALESCE(NULLIF(error,''),'gateway_capability_mismatch')
		WHERE id=$1 AND status IN ('queued','cancelling')`, d.run); err != nil {
		return d, err
	}
	return d, tx.Commit()
}

func (p *Postgres) reconcileGatewayCapabilityMismatch(ctx context.Context, d gatewayDispatch, task agentgateway.Task) error {
	d, err := p.recordGatewayCapabilityMismatch(ctx, d, task)
	if err != nil {
		return err
	}
	g := p.gateway
	switch task.Status {
	case "queued", "running", "waiting_input":
		task, err = g.project.Cancel(ctx, d.actor, *d.task)
		if err != nil {
			return err
		}
		// A node can claim a queued task just before the cancellation arrives.
		// Record that attempt as part of the same rejected dispatch.
		d, err = p.recordGatewayCapabilityMismatch(ctx, d, task)
		if err != nil {
			return err
		}
	}
	if task.Status == "cancelling" {
		var node *agentgateway.Node
		switch stringValue(d.node) {
		case g.config.NodeID:
			node = g.node
		case g.config.ExternalNodeID:
			node = g.external
		}
		if node == nil {
			return nil // Only the remote node can confirm its reclamation.
		}
		task, err = node.Finish(ctx, d.lease(), "cancelled", "")
		if err != nil {
			return err
		}
		if !d.matchesCapabilityMismatch(task) {
			return ErrNotFound
		}
	}
	switch task.Status {
	case "cancelled", "failed", "succeeded":
		// A terminal Corgi Task has no active attempt to reclaim. Never
		// consume its result or expose it as a successful Whippet Run.
		return p.settleGatewayDispatch(ctx, d, "cancelled")
	default:
		return nil
	}
}

func (g *gatewayIntegration) finishGatewayRun(ctx context.Context, d gatewayDispatch, status, ref string) (agentgateway.Task, error) {
	lease := d.lease()
	if d.kind != "validation" && g.direct != nil {
		g.leases.stop(lease)
		if err := g.direct.Reconcile(ctx, g.node, lease); err != nil {
			return agentgateway.Task{}, err
		}
	}
	return g.node.Finish(ctx, lease, status, ref)
}

func (p *Postgres) stageGatewayWorkerResult(ctx context.Context, manager, run, attempt string, result Result) (bool, error) {
	var kind string
	err := p.DB.QueryRowContext(ctx, `SELECT r.kind FROM runs r JOIN gateway_author_dispatches g ON g.run_id=r.id WHERE r.id=$1`, run).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if kind == "validation" && len(result.LoginVerification) > 0 {
		return true, ErrInvalid
	}
	// A normal Manager reports only after its journal confirms Docker cleanup.
	// Once this receipt is durable, reconciling a lost Gateway response cannot
	// re-run the Worker or apply the candidate twice.
	res, err := p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches g SET worker_result=COALESCE(worker_result,$4),
        worker_result_payload=CASE WHEN r.kind='validation' THEN COALESCE(g.worker_result_payload,$5::jsonb) END
		FROM runs r WHERE r.id=g.run_id AND r.id=$1 AND r.manager_id=$2 AND r.attempt_id=$3
		AND g.gateway_attempt_id IS NOT NULL AND (g.worker_result IS NULL OR g.worker_result=$4 OR g.settled_at IS NOT NULL)`,
		run, manager, attempt, result.Status, jsonText(result))
	return true, affected(res, err)
}

func (p *Postgres) settleGatewayDispatch(ctx context.Context, d gatewayDispatch, status string) error {
	if d.rejectedCapability == "" && d.kind != "validation" && p.gateway.direct != nil && d.engine != "external" && d.attempt != nil {
		p.gateway.leases.stop(d.lease())
		if err := p.gateway.direct.Reconcile(ctx, p.gateway.node, d.lease()); err != nil {
			return err
		}
	}
	finish := func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET slot_released=true WHERE id=$1`, d.run); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET settled_at=now() WHERE run_id=$1 AND settled_at IS NULL`, d.run)
		return err
	}
	if d.hostAttempt == nil {
		tx, err := p.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var currentAttempt *string
		if err = tx.QueryRowContext(ctx, `SELECT attempt_id FROM runs WHERE id=$1 FOR UPDATE`, d.run).Scan(&currentAttempt); err != nil {
			return err
		}
		if currentAttempt != nil {
			return ErrConflict
		}
		if d.task == nil && !d.started {
			// A concurrent controller might have submitted while we were
			// checking access. Preserve the pending receipt in that case.
			var started bool
			if err = tx.QueryRowContext(ctx, `SELECT submit_started FROM gateway_author_dispatches WHERE run_id=$1 FOR UPDATE`, d.run).Scan(&started); err != nil {
				return err
			}
			if started {
				return nil
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=$2,finished_at=now() WHERE id=$1 AND attempt_id IS NULL
			AND status IN ('queued','cancelling')`, d.run, status); err != nil {
			return err
		}
		if err = finish(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	if d.result == nil {
		return ErrConflict
	}
	if d.kind == "validation" {
		return p.completeGatewayValidation(ctx, d, status, finish)
	}
	lock := func(tx *sql.Tx) (string, error) {
		current, err := lockAttempt(ctx, tx, stringValue(d.manager), d.run, *d.hostAttempt)
		if err == nil && status == "succeeded" && !Terminal(current) {
			var allowed bool
			allowed, err = gatewayActorAllowed(ctx, tx, d)
			if err == nil && !allowed {
				current = "cancelling"
			}
		}
		return current, err
	}
	if d.test == nil {
		return p.completeWorkspaceAuthorWith(ctx, d.workspace, d.run, *d.hostAttempt, Result{Status: status}, lock, nil, finish)
	}
	return p.completeAuthorWith(ctx, *d.test, d.run, *d.hostAttempt, Result{Status: status}, lock, nil, finish)
}
