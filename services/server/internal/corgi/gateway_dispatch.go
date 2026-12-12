package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

const BrowserVerifyCapability = "whippet.browser.verify"

type Dispatch struct {
	RunID, workspace, CorgiWorkspaceID, CorgiProjectID, ActorID string
	engine, kind                                                string
	Target                                                      agentgateway.Target
	AssignedAgent, ModelID                                      string
	authorSource                                                string
	policy                                                      ToolPolicy
	actorToken                                                  *string
	test, manager, HostAttempt                                  *string
	TaskID, attempt, node                                       *string
	version                                                     *int64
	status                                                      string
	rejectedCapability                                          string
	started                                                     bool
	remoteCancelling                                            bool
	result                                                      *string
	submission                                                  []byte
	retryAfter                                                  *time.Time
}

func (d Dispatch) owns(task agentgateway.Task) bool {
	return d.matchesTask(task) && task.Capability == d.Capability()
}

func (d Dispatch) matchesTaskScope(task agentgateway.Task) bool {
	return d.TaskID != nil && task.ID == *d.TaskID && task.ProjectID == d.CorgiProjectID &&
		task.WorkspaceID == d.CorgiWorkspaceID && task.UserID == d.ActorID
}

func (d Dispatch) matchesAgent(agentID string) bool {
	switch d.Target.Type {
	case "agent":
		return agentgateway.ValidID(agentID) && agentID == d.Target.ID
	case "group":
		return agentgateway.ValidID(agentID) && (d.AssignedAgent == "" || d.AssignedAgent == agentID)
	default:
		return false
	}
}

func (d Dispatch) matchesTask(task agentgateway.Task) bool {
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

func (d Dispatch) matchesLease(attempt, node string, version int64) bool {
	return d.attempt != nil && *d.attempt == attempt && core.StringValue(d.node) == node && d.version != nil && *d.version == version
}

func (d Dispatch) matchesAssignmentWork(a agentgateway.Assignment) bool {
	var input AuthorDispatchInput
	return a.TaskID == core.StringValue(d.TaskID) && a.ProjectID == d.CorgiProjectID && a.WorkspaceID == d.CorgiWorkspaceID &&
		a.UserID == d.ActorID && d.matchesAgent(a.AgentID) && a.Capability == d.Capability() &&
		json.Unmarshal(a.Input, &input) == nil && input.RunID == d.RunID
}

func (d Dispatch) client(ctx context.Context, p *Service, q core.QueryDB) (*agentgateway.Client, GatewayWorkspaceConfig, error) {
	return p.gateway.workspaceClient(ctx, q, d.workspace, d.CorgiWorkspaceID, d.CorgiProjectID)
}

func (d Dispatch) verifyScope(ctx context.Context, q core.QueryDB) error {
	matched, err := dispatchScopeMatches(ctx, q, d.workspace, d.CorgiWorkspaceID, d.CorgiProjectID)
	if err == nil && !matched {
		return core.ErrNotFound
	}
	return err
}

func (d Dispatch) Capability() string {
	if d.kind == "validation" {
		return BrowserVerifyCapability
	}
	if d.engine == "external" {
		return ExternalCapability
	}
	return AuthorCapability
}

func (d Dispatch) lease() agentgateway.Lease {
	return agentgateway.Lease{AttemptID: core.StringValue(d.attempt), Version: *d.version}
}

func (d Dispatch) resultRef() string {
	return "whippet:" + d.RunID + ":" + core.StringValue(d.HostAttempt)
}

func gatewayActorAllowed(ctx context.Context, q core.QueryDB, d Dispatch) (bool, error) {
	// A draining workspace permits already bound attempts to finish.
	const available = "(w.archive_status='active' OR (w.archive_status='archiving' AND w.archive_mode='drain' AND $3))"
	bound := d.HostAttempt != nil
	if d.actorToken != nil {
		allowed, err := tokenActorAllowed(ctx, q, *d.actorToken, d.workspace, bound)
		return allowed, err
	}
	site, member, workspaceAvailable, err := userActorPermission(ctx, q, d.ActorID, d.workspace, bound)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	permissions := access.PermissionsForWorkspace(site, member)
	return workspaceAvailable && (d.test != nil && permissions.ManageTests || d.test == nil && permissions.ManageSettings), err
}

func (c *Controller) Step(ctx context.Context) error {
	p := c.service
	engine := "builtin"
	if c.external {
		engine = "external"
	}
	var controlErr error
	// Process different runs independently. One invalid or unavailable task
	// must not prevent cleanup of unrelated work or renewal of active leases.
	// Queued runs still need polling after receipt, since remote cancellation
	// can settle a task before the node ever sees an assignment for it.
	rows, err := pendingDispatchRows(ctx, p.db, engine)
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
		callCtx, cancel := CallContext(ctx)
		controlErr = errors.Join(controlErr, c.Reconcile(callCtx, id))
		cancel()
	}
	return errors.Join(controlErr, c.claimManaged(ctx))
}

func (c *Controller) Bind(ctx context.Context, assignment agentgateway.Assignment) error {
	p := c.service
	g := p.gateway
	node, nodeID := c.node()
	if !agentgateway.ValidID(assignment.AttemptID) || assignment.Version <= 0 || !agentgateway.ValidID(assignment.TaskID) {
		return core.ErrInvalid
	}
	d, err := dispatchByRemoteTask(ctx, p.db, assignment.TaskID)
	if errors.Is(err, core.ErrNotFound) {
		// A timed-out submission may have been accepted before its receipt
		// was saved. Let the same idempotency key recover it before binding.
		var input AuthorDispatchInput
		if json.Unmarshal(assignment.Input, &input) == nil && core.ValidID(input.RunID) {
			pending, err := dispatchSubmissionPending(ctx, p.db, input.RunID, assignment.WorkspaceID, assignment.ProjectID, assignment.UserID)
			if err != nil || pending {
				return err
			}
		}
		callCtx, cancel := CallContext(ctx)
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
		return core.ErrNotFound
	}
	// Cancellation envelopes omit the scope. A previously unseen lease or
	// Group replacement must be verified against the consumer lookup.
	if assignment.CancelRequested && d.attempt == nil ||
		!assignment.CancelRequested && assignment.Capability != d.Capability() ||
		d.Target.Type == "group" && (d.attempt == nil || !assignment.CancelRequested && !d.matchesAgent(assignment.AgentID) ||
			d.attempt != nil && !d.matchesLease(assignment.AttemptID, nodeID, assignment.Version)) {
		callCtx, cancel := CallContext(ctx)
		defer cancel()
		client, config, err := d.client(callCtx, p, p.db)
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
			return core.ErrNotFound
		}
		if task.Capability != d.Capability() {
			return p.reconcileGatewayCapabilityMismatch(callCtx, client, config, d, task)
		}
		if assignment.CancelRequested {
			if task.Status != "cancelling" {
				return nil
			}
			assignment.AgentID = task.AgentID
		} else if task.Status != "running" || task.AgentID != assignment.AgentID {
			return core.ErrNotFound
		}
	}
	if d.attempt != nil && !d.matchesLease(assignment.AttemptID, nodeID, assignment.Version) {
		return core.ErrNotFound
	}
	if !assignment.CancelRequested {
		route := "gateway"
		if c.external {
			route = "external"
		}
		if !d.matchesAssignmentWork(assignment) || assignment.ModelRoute != "" && assignment.ModelRoute != route {
			return core.ErrNotFound
		}
	}
	if c.external {
		return p.bindExternalGatewayAssignment(ctx, d, assignment)
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = p.lockWorkspace(ctx, tx, d.workspace); err != nil {
		return err
	}
	manager, err := p.nodes.DispatchState(ctx, tx, g.config.ManagerID, true)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	d, err = lockDispatch(ctx, tx, d.RunID)
	if err != nil {
		return err
	}
	rejected, err := p.pinGatewayAssignment(ctx, tx, d, assignment, nodeID, node)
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
	if assignment.CancelRequested && allowed && assignment.Reason == "lease_expired" {
		if err = recordExpiry(ctx, tx, d.RunID); err != nil {
			return err
		}
	}
	if assignment.CancelRequested || !allowed {
		if err = cancelGatewayRun(ctx, tx, d.RunID); err != nil {
			return err
		}
		return tx.Commit()
	}
	if d.HostAttempt != nil || d.status != "queued" || manager.ID == "" {
		return tx.Commit()
	}
	if !manager.Allows(d.workspace) {
		if err = cancelGatewayRun(ctx, tx, d.RunID); err != nil {
			return err
		}
		return tx.Commit()
	}
	conn := p.nodes.Connection(manager.ID)
	occupied, err := p.nodes.Occupancy(ctx, tx, manager.ID)
	if err != nil {
		return err
	}
	if !conn.GatewayAuthor || !conn.Online(time.Now()) || conn.Available(manager.Capacity, occupied) == 0 {
		return tx.Commit()
	}
	if err = assignManagerAttempt(ctx, tx, d.RunID, manager.ID, core.NewID()); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if c.runtime.Wake != nil {
		c.runtime.Wake()
	}
	return nil
}

func (c *Controller) Reconcile(ctx context.Context, runID string) error {
	p := c.service
	g := p.gateway
	d, err := readActiveDispatch(ctx, p.db, runID)
	if err != nil {
		return err
	}
	allowed, err := gatewayActorAllowed(ctx, p.db, d)
	if err != nil {
		return err
	}
	stopping := !allowed || d.status == "cancelling" || core.Terminal(d.status)
	if d.TaskID == nil && stopping && !d.started {
		return p.SettleDispatch(ctx, d, "cancelled")
	}
	if d.retryAfter != nil && d.retryAfter.After(time.Now()) && !d.remoteCancelling {
		return nil
	}
	// Keep the scheduler fair even when a different Run from this Workspace
	// encountered a shared cooldown. Preserve checked_at for backoff doubling.
	if err = touchDispatch(ctx, p.db, d.RunID); err != nil {
		return err
	}
	var client *agentgateway.Client
	var config GatewayWorkspaceConfig
	if !d.remoteCancelling || d.rejectedCapability != "" {
		client, config, err = d.client(ctx, p, p.db)
		if err != nil {
			return err
		}
		if g.consumerBlocked(config, d.TaskID == nil) {
			return nil
		}
	}
	if d.TaskID == nil {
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
		if err = cancelGatewayRun(ctx, p.db, d.RunID); err != nil {
			return err
		}
	}
	var task agentgateway.Task
	switch {
	case d.remoteCancelling && d.attempt != nil && (d.HostAttempt == nil || d.result != nil):
		task, err = g.node.Finish(ctx, d.lease(), "cancelled", "")
		// A lost Finish response can leave an already terminal lease.
		// Recover its receipt by task ID, never by a fresh submission.
		if err != nil && ctx.Err() == nil {
			client, config, err = d.client(ctx, p, p.db)
			if err == nil {
				d, task, err = p.lookupGatewayTask(ctx, client, config, d)
			}
			if err == nil && task.Status != "cancelled" && task.Status != "failed" {
				return core.ErrConflict
			}
		}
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
			if task.Reason == "lease_expired" && !stopping {
				if err = recordExpiry(ctx, p.db, d.RunID); err != nil {
					return err
				}
			}
			if err = markRemoteCancelling(ctx, p.db, d.RunID); err != nil {
				return err
			}
		}
		// A cancelled assignment may never have had a local Worker. Otherwise
		// only the Manager's terminal receipt proves container reclamation.
		if d.attempt == nil || d.HostAttempt != nil && d.result == nil ||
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
				saved, err := gatewayResultArtifactsExist(ctx, p.db, d.RunID, d.HostAttempt, d.kind)
				if err != nil {
					return err
				}
				if saved {
					ref = d.resultRef()
				} else if d.kind != "validation" {
					status = "failed"
				} else {
					return core.ErrConflict // Collect the same attempt's missing artifacts.
				}
			}
		}
		task, err = g.node.Finish(ctx, d.lease(), status, ref)
		if err != nil {
			return err
		}
		if !d.owns(task) {
			return core.ErrNotFound
		}
	}
	switch task.Status {
	case "cancelled":
		if !stopping && task.Reason == "lease_expired" && task.Attempt != nil && d.matchesLease(task.Attempt.ID, task.Attempt.NodeID, task.Attempt.Version) {
			if err = recordExpiry(ctx, p.db, d.RunID); err != nil {
				return err
			}
		}
		return p.SettleDispatch(ctx, d, "cancelled")
	case "failed":
		if core.StringValue(d.result) == "timed_out" {
			return p.SettleDispatch(ctx, d, "timed_out")
		}
		return p.SettleDispatch(ctx, d, "failed")
	case "succeeded":
		if d.result == nil || *d.result != "succeeded" || d.HostAttempt == nil || task.ResultRef != d.resultRef() ||
			task.Attempt == nil || task.Attempt.ID != core.StringValue(d.attempt) || task.Attempt.NodeID != g.config.NodeID || d.version == nil || task.Attempt.Version != *d.version {
			return core.ErrConflict
		}
		return p.SettleDispatch(ctx, d, "succeeded")
	default:
		return nil
	}
}

func (d Dispatch) matchesCapabilityMismatch(task agentgateway.Task) bool {
	return d.HostAttempt == nil && d.matchesTask(task) && agentgateway.ValidID(task.Capability) &&
		task.Capability != d.Capability() && (d.rejectedCapability == "" || task.Capability == d.rejectedCapability) &&
		(task.Attempt != nil || task.Status != "running" && task.Status != "cancelling")
}

func (p *Service) recordGatewayCapabilityMismatch(ctx context.Context, d Dispatch, task agentgateway.Task) (Dispatch, error) {
	if !d.matchesCapabilityMismatch(task) {
		return d, core.ErrNotFound
	}
	if d.rejectedCapability != "" && (d.attempt != nil || task.Attempt == nil) {
		return d, nil
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	// Lock against both managed dispatch and MCP claim. There can be no local
	// Worker to reclaim on this path. An admitted local attempt uses its
	// ordinary, capability-matched reconciliation.
	d, err = lockDispatch(ctx, tx, d.RunID)
	if err != nil {
		return d, err
	}
	if !d.matchesCapabilityMismatch(task) {
		return d, core.ErrNotFound
	}
	d.rejectedCapability = task.Capability
	if a := task.Attempt; a != nil {
		d.attempt, d.node, d.version = &a.ID, &a.NodeID, &a.Version
	}
	if err := writeCapabilityMismatch(ctx, tx, d.RunID, d.rejectedCapability, d.attempt, d.node, d.version, task.AgentID); err != nil {
		return d, err
	}
	if err := cancelCapabilityMismatchRun(ctx, tx, d.RunID); err != nil {
		return d, err
	}
	return d, tx.Commit()
}

func (p *Service) reconcileGatewayCapabilityMismatch(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d Dispatch, task agentgateway.Task) error {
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
		switch core.StringValue(d.node) {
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
			return core.ErrNotFound
		}
	}
	switch task.Status {
	case "cancelled", "failed", "succeeded":
		// A terminal Corgi Task has no active attempt to reclaim. Never
		// consume its result or expose it as a successful Whippet Run.
		return p.SettleDispatch(ctx, d, "cancelled")
	default:
		return nil
	}
}

func (p *Service) StageWorkerResult(ctx context.Context, manager, run, attempt string, status string, hasLoginVerification bool, payload string) (bool, error) {
	kind, err := dispatchRunKind(ctx, p.db, run)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if kind == "validation" && hasLoginVerification {
		return true, core.ErrInvalid
	}
	// A normal Manager reports only after its journal confirms Docker cleanup.
	// Once this receipt is durable, reconciling a lost Gateway response cannot
	// re-run the Worker or apply the candidate twice.
	return true, writeWorkerResult(ctx, p.db, run, manager, attempt, status, payload)
}

func (p *Service) SettleDispatch(ctx context.Context, d Dispatch, status string) error {
	if err := p.FinishDispatch(ctx, d, status); err != nil {
		return err
	}
	return p.runs.ProgressPlan(ctx, d.RunID)
}

func (p *Service) FinishDispatch(ctx context.Context, d Dispatch, status string) error {
	finish := func(tx *sql.Tx) error {
		if err := releaseRunSlot(ctx, tx, d.RunID); err != nil {
			return err
		}
		err := markDispatchSettled(ctx, tx, d.RunID)
		return err
	}
	if d.HostAttempt == nil {
		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		currentAttempt, err := lockRunAttemptID(ctx, tx, d.RunID)
		if err != nil {
			return err
		}
		if currentAttempt != nil {
			return core.ErrConflict
		}
		if d.TaskID == nil && !d.started {
			// A concurrent controller might have submitted while we were
			// checking access. Preserve the pending receipt in that case.
			started, err := lockSubmissionStarted(ctx, tx, d.RunID)
			if err != nil {
				return err
			}
			if started {
				return nil
			}
		}
		if err = completeUnassignedRun(ctx, tx, d.RunID, status); err != nil {
			return err
		}
		if err = finish(tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	if d.result == nil {
		return core.ErrConflict
	}
	completion := Completion{RunID: d.RunID, WorkspaceID: d.workspace, ManagerID: core.StringValue(d.manager), AttemptID: *d.HostAttempt, TestID: d.test}
	if d.kind == "validation" {
		if *d.result == "succeeded" {
			ready, err := gatewayResultArtifactsExist(ctx, p.db, d.RunID, d.HostAttempt, d.kind)
			if err != nil {
				return err
			}
			if !ready {
				return core.ErrConflict
			}
		}
		payload := func(tx *sql.Tx) ([]byte, error) {
			raw, err := lockWorkerResult(ctx, tx, d.RunID)
			return raw, err
		}
		allowed := func(tx *sql.Tx) (bool, error) { return gatewayActorAllowed(ctx, tx, d) }
		return p.runs.CompleteValidation(ctx, completion, status, payload, allowed, finish)
	}
	lock := func(tx *sql.Tx) (string, error) {
		current, err := p.runs.LockAttempt(ctx, tx, completion.ManagerID, completion.RunID, completion.AttemptID)
		if err == nil && status == "succeeded" && !core.Terminal(current) {
			var allowed bool
			allowed, err = gatewayActorAllowed(ctx, tx, d)
			if err == nil && !allowed {
				current = "cancelling"
			}
		}
		return current, err
	}
	return p.author.CompleteManaged(ctx, completion, status, lock, finish)
}

func CheckDispatchActor(ctx context.Context, q core.QueryDB, run string) error {
	d, err := readActiveDispatch(ctx, q, run)
	if err != nil {
		return err
	}
	if allowed, err := gatewayActorAllowed(ctx, q, d); err != nil {
		return err
	} else if !allowed {
		return core.ErrNotFound
	}
	return nil
}

func ReadDispatch(ctx context.Context, q core.QueryDB, run string, active bool) (Dispatch, error) {
	if active {
		return readActiveDispatch(ctx, q, run)
	}
	return readDispatch(ctx, q, run)
}

// Recheck the original principal and route before offering a new validation.
// Never use a recovery request to change Project or browser Agent.
func CheckRevalidationScope(ctx context.Context, tx *sql.Tx, id, workspace string) error {
	d, err := readDispatch(ctx, tx, id)
	if err != nil || d.workspace != workspace || d.kind != "validation" || d.rejectedCapability != "" {
		return core.ErrConflict
	}
	allowed, err := gatewayActorAllowed(ctx, tx, d)
	if err != nil {
		return err
	}
	if !allowed {
		return core.ErrConflict
	}
	cfg, err := readWorkspaceConfig(ctx, tx, workspace, nil)
	if err != nil || cfg.BrowserTarget == nil || agentgateway.Target(*cfg.BrowserTarget) != d.Target || cfg.CorgiProjectID != d.CorgiProjectID || cfg.CorgiWorkspaceID != d.CorgiWorkspaceID {
		return core.ErrConflict
	}
	return nil
}
