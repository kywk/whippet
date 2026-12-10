package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

func (c *gatewayController) submitGatewayDispatch(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d gatewayDispatch) error {
	p := c.store
	reject := func(code string) error {
		if _, err := p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET last_reason_code=$2,retry_after=NULL
			WHERE run_id=$1 AND settled_at IS NULL`, d.run, code); err != nil {
			return err
		}
		return p.settleGatewayDispatch(ctx, d, "failed")
	}
	var request agentgateway.Submission
	if err := json.Unmarshal(d.submission, &request); err != nil || request.Target != d.target || request.IdempotencyKey != d.run {
		return ErrInvalid
	}
	if !d.started {
		targets, err := client.Targets(ctx, d.actor)
		if err != nil {
			failure := classifyGatewayConsumerFailure(err)
			if failure.permanent {
				return reject(failure.code)
			}
			return errors.Join(err, p.deferGatewayDispatch(ctx, d, config, failure))
		}
		if !gatewayTargetPublished(targets, request.Target) {
			return reject("not_found")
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
	taskID, err := client.Submit(ctx, d.actor, request)
	if err == nil && !agentgateway.ValidID(taskID) {
		err = ErrInvalid
	}
	if err != nil {
		failure := classifyGatewayConsumerFailure(err)
		// A rejection on the first delivery proves the Run was not accepted.
		// A retry after an ambiguous reply must retain the original receipt.
		if !d.started && failure.permanent {
			d.started = true
			return reject(failure.code)
		}
		return errors.Join(err, p.deferGatewayDispatch(ctx, d, config, failure))
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET task_id=$2,
		last_gateway_status='queued',last_reason_code=NULL,retry_after=NULL,checked_at=now()
		WHERE run_id=$1 AND task_id IS NULL`, d.run, taskID)
	if err != nil {
		return err
	}
	return p.gatewayConsumerSucceeded(ctx, config, true)
}

func (p *Postgres) lookupGatewayTask(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d gatewayDispatch) (gatewayDispatch, agentgateway.Task, error) {
	lookup, err := client.Lookup(ctx, d.actor, *d.task)
	if err != nil {
		return d, lookup.Task, errors.Join(err, p.deferGatewayDispatch(ctx, d, config, classifyGatewayConsumerFailure(err)))
	}
	d, err = p.observeGatewayTask(ctx, d.run, lookup)
	if err == nil {
		err = p.gatewayConsumerSucceeded(ctx, config, false)
	}
	return d, lookup.Task, err
}

func (p *Postgres) cancelGatewayTask(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d gatewayDispatch) (gatewayDispatch, agentgateway.Task, error) {
	// A flat cancellation response cannot prove a Group's replacement. Refresh
	// the selected member first if a stale pin could obstruct reconciliation.
	if d.target.Type == "group" {
		var err error
		d, _, err = p.lookupGatewayTask(ctx, client, config, d)
		if err != nil {
			return d, agentgateway.Task{}, err
		}
	}
	task, err := client.Cancel(ctx, d.actor, *d.task)
	if err != nil {
		return d, task, errors.Join(err, p.deferGatewayDispatch(ctx, d, config, classifyGatewayConsumerFailure(err)))
	}
	if !d.matchesTask(task) {
		return d, task, ErrNotFound
	}
	_, err = p.DB.ExecContext(ctx, `UPDATE gateway_author_dispatches SET last_gateway_status=$2,
		last_reason_code=CASE WHEN rejected_capability IS NULL THEN NULLIF($3,'') ELSE last_reason_code END,retry_after=NULL,checked_at=now() WHERE run_id=$1 AND settled_at IS NULL`,
		d.run, task.Status, task.Reason)
	return d, task, err
}

func (d gatewayDispatch) canRebindGroup(lookup agentgateway.TaskLookup) bool {
	if d.hostAttempt != nil || d.result != nil || d.rejectedCapability != "" ||
		d.status != "queued" && d.status != "cancelling" {
		return false
	}
	trace := lookup.Dispatch
	task := lookup.Task
	// The old attempt remains in Corgi's queued task view until a new lease
	// is claimed. A not_sent receipt must explicitly cover that old attempt.
	prior := slices.ContainsFunc(trace.Attempts, func(a agentgateway.DispatchAttempt) bool {
		return a.AgentID == d.assignedAgent && a.Outcome == "not_sent" && !a.PendingReconciliation &&
			(d.attempt == nil || a.AttemptID == *d.attempt)
	})
	if !prior || task.Attempt == nil {
		return prior && (task.Status == "queued" || task.Status == "cancelled")
	}
	if !agentgateway.ValidID(task.Attempt.ID) || !agentgateway.ValidID(task.Attempt.NodeID) || task.Attempt.Version <= 0 {
		return false
	}
	if task.Status == "queued" || task.Status == "cancelled" {
		return d.version == nil || task.Attempt.Version >= *d.version
	}
	return (d.version == nil || task.Attempt.Version > *d.version) && groupAttemptMatches(lookup)
}

func groupAttemptMatches(lookup agentgateway.TaskLookup) bool {
	return lookup.Task.Attempt != nil && slices.ContainsFunc(lookup.Dispatch.Attempts, func(a agentgateway.DispatchAttempt) bool {
		return a.AttemptID == lookup.Task.Attempt.ID && a.AgentID == lookup.Task.AgentID
	})
}

func (p *Postgres) observeGatewayTask(ctx context.Context, run string, lookup agentgateway.TaskLookup) (gatewayDispatch, error) {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return gatewayDispatch{}, err
	}
	defer tx.Rollback()
	d, err := scanGatewayDispatch(tx.QueryRowContext(ctx, gatewayDispatchSelect+
		` WHERE g.run_id=$1 AND g.settled_at IS NULL FOR UPDATE OF r,g`, run))
	if err != nil {
		return d, err
	}
	task := lookup.Task
	if !d.matchesTaskScope(task) || !agentgateway.ValidID(task.AgentID) {
		return d, ErrNotFound
	}
	if trace := lookup.Dispatch; trace != nil && trace.Target != d.target {
		return d, ErrNotFound
	}
	group := d.target.Type == "group"
	if group && (lookup.Dispatch == nil || !slices.Contains(lookup.Dispatch.CandidateAgentIDs, task.AgentID)) {
		return d, ErrNotFound
	}
	if !d.matchesTask(task) {
		if !group || !d.canRebindGroup(lookup) {
			return d, ErrNotFound
		}
		if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET gateway_attempt_id=NULL,lease_version=NULL,node_id=NULL,
			assignment_model_id=NULL,author_snapshot=NULL,assigned_agent_id=NULL,remote_cancelling=false WHERE run_id=$1`, run); err != nil {
			return d, err
		}
		d.attempt, d.version, d.node, d.modelID, d.authorSource, d.assignedAgent, d.remoteCancelling = nil, nil, nil, "", "", "", false
	}
	if task.Attempt != nil && task.Status != "queued" && (!group || groupAttemptMatches(lookup)) {
		d.assignedAgent = task.AgentID
	}
	if _, err = tx.ExecContext(ctx, `UPDATE gateway_author_dispatches SET assigned_agent_id=NULLIF($2,''),
		last_gateway_status=$3,last_reason_code=CASE WHEN rejected_capability IS NULL THEN NULLIF($4,'') ELSE last_reason_code END,
		retry_after=NULL,checked_at=now() WHERE run_id=$1`, run, d.assignedAgent, task.Status, task.Reason); err != nil {
		return d, err
	}
	return d, tx.Commit()
}
