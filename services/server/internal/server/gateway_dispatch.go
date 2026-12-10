package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const gatewayBrowserVerifyCapability = "whippet.browser.verify"

type gatewayDispatch struct {
	run, workspace, corgiWorkspace, corgiProject, actor string
	engine, kind                                        string
	target                                              agentgateway.Target
	assignedAgent, modelID                              string
	authorSource                                        string
	allowedTools                                        []string
	actorToken                                          *string
	test, manager, hostAttempt                          *string
	task, attempt, node                                 *string
	version                                             *int64
	status                                              string
	rejectedCapability                                  string
	started                                             bool
	remoteCancelling                                    bool
	result                                              *string
	submission                                          []byte
	budget                                              *AuthorBudget
	retryAfter                                          *time.Time
}

const gatewayDispatchSelect = `SELECT g.run_id,g.workspace_id,g.corgi_workspace_id,g.corgi_project_id,
	COALESCE(g.actor_id,'whippet-mcp:'||g.actor_token_id::text),CASE WHEN g.capability='whippet.author.external' THEN 'external' ELSE 'builtin' END,r.kind,g.actor_token_id,r.test_id,r.manager_id,r.attempt_id,
	g.task_id,g.gateway_attempt_id,g.node_id,g.lease_version,r.status,COALESCE(g.rejected_capability,''),g.submit_started,g.remote_cancelling,
	g.worker_result,g.submission,g.target_type,g.target_id,COALESCE(g.assigned_agent_id,''),COALESCE(g.assignment_model_id,''),
	COALESCE(g.author_snapshot->>'sourceSha256',''),g.retry_after
	FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id AND r.workspace_id=g.workspace_id`

func scanGatewayDispatch(row scanner) (gatewayDispatch, error) {
	var d gatewayDispatch
	err := row.Scan(&d.run, &d.workspace, &d.corgiWorkspace, &d.corgiProject, &d.actor, &d.engine, &d.kind,
		&d.actorToken, &d.test, &d.manager, &d.hostAttempt, &d.task, &d.attempt, &d.node, &d.version, &d.status,
		&d.rejectedCapability, &d.started, &d.remoteCancelling, &d.result, &d.submission, &d.target.Type, &d.target.ID,
		&d.assignedAgent, &d.modelID, &d.authorSource, &d.retryAfter)
	return d, dbError(err)
}

func (d gatewayDispatch) owns(task agentgateway.Task) bool {
	return d.matchesTask(task) && task.Capability == d.capability()
}

func (d gatewayDispatch) matchesTaskScope(task agentgateway.Task) bool {
	return d.task != nil && task.ID == *d.task && task.ProjectID == d.corgiProject &&
		task.WorkspaceID == d.corgiWorkspace && task.UserID == d.actor
}

func (d gatewayDispatch) matchesAgent(agentID string) bool {
	switch d.target.Type {
	case "agent":
		return agentgateway.ValidID(agentID) && agentID == d.target.ID
	case "group":
		return agentgateway.ValidID(agentID) && (d.assignedAgent == "" || d.assignedAgent == agentID)
	default:
		return false
	}
}

func (d gatewayDispatch) matchesTask(task agentgateway.Task) bool {
	if !d.matchesTaskScope(task) || !d.matchesAgent(task.AgentID) {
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

func (d gatewayDispatch) matchesAssignmentWork(a agentgateway.Assignment) bool {
	var input gatewayAuthorInput
	return a.TaskID == stringValue(d.task) && a.ProjectID == d.corgiProject && a.WorkspaceID == d.corgiWorkspace &&
		a.UserID == d.actor && d.matchesAgent(a.AgentID) && a.Capability == d.capability() &&
		json.Unmarshal(a.Input, &input) == nil && input.RunID == d.run
}

func (d gatewayDispatch) client(ctx context.Context, p *Postgres, q queryDB) (*agentgateway.Client, GatewayWorkspaceConfig, error) {
	return p.gateway.workspaceClient(ctx, q, d.workspace, d.corgiWorkspace, d.corgiProject)
}

func (d gatewayDispatch) verifyScope(ctx context.Context, q queryDB) error {
	var matched bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM workspace_gateway_configs
		WHERE workspace_id=$1 AND corgi_workspace_id=$2 AND corgi_project_id=$3)`,
		d.workspace, d.corgiWorkspace, d.corgiProject).Scan(&matched)
	if err == nil && !matched {
		return ErrNotFound
	}
	return err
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
	// A draining workspace permits already bound attempts to finish.
	const available = "(w.archive_status='active' OR (w.archive_status='archiving' AND w.archive_mode='drain' AND $3))"
	bound := d.hostAttempt != nil
	if d.actorToken != nil {
		var allowed bool
		err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM agent_tokens t JOIN workspaces w ON w.id=t.workspace_id
			WHERE t.id=$1 AND w.id=$2 AND t.revoked_at IS NULL AND `+available+`)`, *d.actorToken, d.workspace, bound).Scan(&allowed)
		return allowed, err
	}
	var site siteRole
	var member memberRole
	var workspaceAvailable bool
	err := q.QueryRowContext(ctx, `SELECT u.site_role,COALESCE(m.role,'none'),`+available+`
		FROM platform_users u JOIN workspaces w ON w.id=$2
		LEFT JOIN workspace_memberships m ON m.user_id=u.id AND m.workspace_id=w.id
		WHERE u.id=$1`, d.actor, d.workspace, bound).Scan(&site, &member, &workspaceAvailable)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	permissions := permissionsForWorkspace(site, member)
	return workspaceAvailable && (d.test != nil && permissions.ManageTests || d.test == nil && permissions.ManageSettings), err
}

func (c *gatewayController) step(ctx context.Context) error {
	p := c.store
	engine := "builtin"
	if c.external {
		engine = "external"
	}
	var controlErr error
	// Process different runs independently. One invalid or unavailable task
	// must not prevent cleanup of unrelated work or renewal of active leases.
	// Queued runs still need polling after receipt, since remote cancellation
	// can settle a task before the node ever sees an assignment for it.
	rows, err := p.DB.QueryContext(ctx, `SELECT g.run_id FROM gateway_author_dispatches g JOIN runs r ON r.id=g.run_id
		WHERE g.settled_at IS NULL AND (g.capability='whippet.author.external')=($1='external')
		AND (g.retry_after IS NULL OR g.retry_after<=now() OR g.remote_cancelling
		  OR (NOT g.submit_started AND r.status IN ('cancelling','cancelled','failed','timed_out','interrupted')))
		AND (g.task_id IS NULL OR g.worker_result IS NOT NULL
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
	}
	return errors.Join(controlErr, c.claimManaged(ctx))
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
		// A timed-out submission may have been accepted before its receipt
		// was saved. Let the same idempotency key recover it before binding.
		var input gatewayAuthorInput
		if json.Unmarshal(assignment.Input, &input) == nil && ValidID(input.RunID) {
			var pending bool
			err := p.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM gateway_author_dispatches
				WHERE run_id=$1 AND task_id IS NULL AND submit_started AND settled_at IS NULL
				AND corgi_workspace_id=$2 AND corgi_project_id=$3
				AND COALESCE(actor_id,'whippet-mcp:'||actor_token_id::text)=$4)`,
				input.RunID, assignment.WorkspaceID, assignment.ProjectID, assignment.UserID).Scan(&pending)
			if err != nil || pending {
				return err
			}
		}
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
	if (d.engine == "external") != c.external || d.rejectedCapability != "" {
		return ErrNotFound
	}
	// Cancellation envelopes omit the scope. A previously unseen lease or
	// Group replacement must be verified against the consumer lookup.
	if assignment.CancelRequested && d.attempt == nil ||
		!assignment.CancelRequested && assignment.Capability != d.capability() ||
		d.target.Type == "group" && (d.attempt == nil || !assignment.CancelRequested && !d.matchesAgent(assignment.AgentID) ||
			d.attempt != nil && !d.matchesLease(assignment.AttemptID, nodeID, assignment.Version)) {
		callCtx, cancel := gatewayCallContext(ctx)
		defer cancel()
		client, config, err := d.client(callCtx, p, p.DB)
		if err != nil {
			return err
		}
		var task agentgateway.Task
		d, task, err = p.lookupGatewayTask(callCtx, client, config, d)
		if err != nil {
			return err
		}
		if task.Attempt == nil || task.Attempt.ID != assignment.AttemptID ||
			task.Attempt.NodeID != nodeID || task.Attempt.Version != assignment.Version {
			return ErrNotFound
		}
		if task.Capability != d.capability() {
			return p.reconcileGatewayCapabilityMismatch(callCtx, client, config, d, task)
		}
		if assignment.CancelRequested {
			if task.Status != "cancelling" {
				return nil
			}
			assignment.AgentID = task.AgentID
		} else if task.Status != "running" || task.AgentID != assignment.AgentID {
			return ErrNotFound
		}
	}
	if d.attempt != nil && !d.matchesLease(assignment.AttemptID, nodeID, assignment.Version) {
		return ErrNotFound
	}
	if !assignment.CancelRequested {
		route := "gateway"
		if c.external {
			route = "external"
		}
		if !d.matchesAssignmentWork(assignment) || assignment.ModelRoute != "" && assignment.ModelRoute != route {
			return ErrNotFound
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
	if _, err = workspacedomain.LockWorkStatus(ctx, tx, d.workspace); err != nil {
		return err
	}
	manager, err := p.Nodes.DispatchState(ctx, tx, g.config.ManagerID, true)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	d, err = scanGatewayDispatch(tx.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL FOR UPDATE OF r,g`, d.run))
	if err != nil {
		return err
	}
	rejected, err := pinGatewayAssignment(ctx, tx, d, assignment, nodeID, node)
	if err != nil {
		return err
	}
	if rejected != nil {
		if err := tx.Commit(); err != nil {
			return err
		}
		return rejected
	}
	allowed, err := gatewayActorAllowed(ctx, tx, d)
	if err != nil {
		return err
	}
	if assignment.CancelRequested || !allowed {
		if err = cancelGatewayRun(ctx, tx, d.run); err != nil {
			return err
		}
		return tx.Commit()
	}
	if d.hostAttempt != nil || d.status != "queued" || manager.ID == "" {
		return tx.Commit()
	}
	if !manager.Allows(d.workspace) {
		if err = cancelGatewayRun(ctx, tx, d.run); err != nil {
			return err
		}
		return tx.Commit()
	}
	conn := p.Nodes.Connection(manager.ID)
	occupied, err := p.Nodes.Occupancy(ctx, tx, manager.ID)
	if err != nil {
		return err
	}
	if !conn.GatewayAuthor || !conn.Online(time.Now()) || conn.Available(manager.Capacity, occupied) == 0 {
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

func cancelGatewayRun(ctx context.Context, q managementExecer, run string) error {
	_, err := q.ExecContext(ctx, `UPDATE runs SET status='cancelling' WHERE id=$1 AND status IN ('queued','dispatched','running','collecting')`, run)
	return err
}

func (c *gatewayController) reconcile(ctx context.Context, runID string) error {
	p := c.store
	g := p.gateway
	d, err := scanGatewayDispatch(p.DB.QueryRowContext(ctx, gatewayDispatchSelect+` WHERE g.run_id=$1 AND g.settled_at IS NULL`, runID))
	if err != nil {
		return err
	}
	allowed, err := gatewayActorAllowed(ctx, p.DB, d)
	if err != nil {
		return err
	}
	stopping := !allowed || d.status == "cancelling" || Terminal(d.status)
	if d.task == nil && stopping && !d.started {
		return p.settleGatewayDispatch(ctx, d, "cancelled")
	}
	if d.retryAfter != nil && d.retryAfter.After(time.Now()) && !d.remoteCancelling {
		return nil
	}
	// Keep the scheduler fair even when a different Run from this Workspace
	// encountered a shared cooldown. Preserve checked_at for backoff doubling.
	if _, err = p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET checked_at=now()
		WHERE run_id=$1 AND retry_after IS NULL`, d.run); err != nil {
		return err
	}
	var client *agentgateway.Client
	var config GatewayWorkspaceConfig
	if !d.remoteCancelling || d.rejectedCapability != "" {
		client, config, err = d.client(ctx, p, p.DB)
		if err != nil {
			return err
		}
		if g.consumerBlocked(config, d.task == nil) {
			return nil
		}
	}
	if d.task == nil {
		return c.submitGatewayDispatch(ctx, client, config, d)
	}
	if d.rejectedCapability != "" {
		d, task, err := p.lookupGatewayTask(ctx, client, config, d)
		if err != nil {
			return err
		}
		return p.reconcileGatewayCapabilityMismatch(ctx, client, config, d, task)
	}
	if d.engine == "external" {
		return p.reconcileExternalGateway(ctx, client, config, d, stopping)
	}
	if stopping {
		if err = cancelGatewayRun(ctx, p.DB, d.run); err != nil {
			return err
		}
	}
	var task agentgateway.Task
	switch {
	case d.remoteCancelling && d.attempt != nil && (d.hostAttempt == nil || d.result != nil):
		task, err = g.node.Finish(ctx, d.lease(), "cancelled", "")
	case d.remoteCancelling:
		return nil // Wait for the Manager's reclamation receipt.
	case stopping:
		d, task, err = p.cancelGatewayTask(ctx, client, config, d)
	default:
		d, task, err = p.lookupGatewayTask(ctx, client, config, d)
	}
	if err != nil {
		return err
	}
	if !d.owns(task) {
		return p.reconcileGatewayCapabilityMismatch(ctx, client, config, d, task)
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
		task, err = g.node.Finish(ctx, d.lease(), status, ref)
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
	return d.hostAttempt == nil && d.matchesTask(task) && agentgateway.ValidID(task.Capability) &&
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
		SET last_reason_code='gateway_capability_mismatch',rejected_capability=$2,gateway_attempt_id=$3,node_id=$4,lease_version=$5,assigned_agent_id=$6 WHERE run_id=$1`,
		d.run, d.rejectedCapability, d.attempt, d.node, d.version, task.AgentID); err != nil {
		return d, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status='cancelling',error=COALESCE(NULLIF(error,''),'gateway_capability_mismatch')
		WHERE id=$1 AND status IN ('queued','cancelling')`, d.run); err != nil {
		return d, err
	}
	return d, tx.Commit()
}

func (p *Postgres) reconcileGatewayCapabilityMismatch(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d gatewayDispatch, task agentgateway.Task) error {
	d, err := p.recordGatewayCapabilityMismatch(ctx, d, task)
	if err != nil {
		return err
	}
	g := p.gateway
	switch task.Status {
	case "queued", "running", "waiting_input":
		d, task, err = p.cancelGatewayTask(ctx, client, config, d)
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
	if err := p.finishGatewayDispatch(ctx, d, status); err != nil {
		return err
	}
	return p.progressPlanWork(ctx, []string{d.run}, nil)
}

func (p *Postgres) finishGatewayDispatch(ctx context.Context, d gatewayDispatch, status string) error {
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
