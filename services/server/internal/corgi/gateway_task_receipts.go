package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

func (c *Controller) submitGatewayDispatch(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d Dispatch) error {
	p := c.service
	reject := func(code string) error {
		if err := recordDispatchFailure(ctx, p.db, d.RunID, code); err != nil {
			return err
		}
		return p.SettleDispatch(ctx, d, "failed")
	}
	var request agentgateway.Submission
	if err := json.Unmarshal(d.submission, &request); err != nil || request.Target != d.Target || request.IdempotencyKey != d.RunID {
		return core.ErrInvalid
	}
	reserved, err := reserveDelivery(ctx, p.db, d.RunID, config.KeyVersion)
	if err != nil || reserved == 0 {
		return err
	}
	if !d.started {
		targets, err := client.Targets(ctx, d.ActorID)
		if err != nil {
			failure := classifyGatewayConsumerFailure(err)
			if failure.permanent || reserved == 3 && !failure.governance {
				return reject(failure.code)
			}
			return errors.Join(err, p.deferGatewayDispatch(ctx, d, config, failure))
		}
		if !gatewayTargetPublished(targets, request.Target) {
			return reject("not_found")
		}
		res, err := markSubmissionStarted(ctx, p.db, d.RunID)
		if err != nil {
			return err
		}
		if changed, _ := res.RowsAffected(); changed != 1 {
			return nil // Cancellation or another reconciliation won admission.
		}
	}
	taskID, err := client.Submit(ctx, d.ActorID, request)
	if err == nil && !agentgateway.ValidID(taskID) {
		err = core.ErrInvalid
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
	err = recordSubmissionReceipt(ctx, p.db, d.RunID, taskID)
	if err != nil {
		return err
	}
	return p.gatewayConsumerSucceeded(ctx, config, true)
}

func (p *Service) lookupGatewayTask(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d Dispatch) (Dispatch, agentgateway.Task, error) {
	lookup, err := client.Lookup(ctx, d.ActorID, *d.TaskID)
	if err != nil {
		return d, lookup.Task, errors.Join(err, p.deferGatewayDispatch(ctx, d, config, classifyGatewayConsumerFailure(err)))
	}
	d, err = p.observeGatewayTask(ctx, d.RunID, lookup)
	if err == nil {
		err = p.gatewayConsumerSucceeded(ctx, config, false)
	}
	return d, lookup.Task, err
}

func (p *Service) cancelGatewayTask(ctx context.Context, client *agentgateway.Client, config GatewayWorkspaceConfig, d Dispatch) (Dispatch, agentgateway.Task, error) {
	// A flat cancellation response cannot prove a Group's replacement. Refresh
	// the selected member first if a stale pin could obstruct reconciliation.
	if d.Target.Type == "group" {
		var err error
		d, _, err = p.lookupGatewayTask(ctx, client, config, d)
		if err != nil {
			return d, agentgateway.Task{}, err
		}
	}
	task, err := client.Cancel(ctx, d.ActorID, *d.TaskID)
	if err != nil {
		return d, task, errors.Join(err, p.deferGatewayDispatch(ctx, d, config, classifyGatewayConsumerFailure(err)))
	}
	if !d.matchesTask(task) {
		return d, task, core.ErrNotFound
	}
	err = recordCancellationReceipt(ctx, p.db, d.RunID, task.Status, task.Reason)
	return d, task, err
}

func (d Dispatch) canRebindGroup(lookup agentgateway.TaskLookup) bool {
	if d.HostAttempt != nil || d.result != nil || d.rejectedCapability != "" ||
		d.status != "queued" && d.status != "cancelling" {
		return false
	}
	trace := lookup.Dispatch
	task := lookup.Task
	// The old attempt remains in Corgi's queued task view until a new lease
	// is claimed. A not_sent receipt must explicitly cover that old attempt.
	prior := slices.ContainsFunc(trace.Attempts, func(a agentgateway.DispatchAttempt) bool {
		return a.AgentID == d.AssignedAgent && a.Outcome == "not_sent" && !a.PendingReconciliation &&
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

func (p *Service) observeGatewayTask(ctx context.Context, run string, lookup agentgateway.TaskLookup) (Dispatch, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return Dispatch{}, err
	}
	defer tx.Rollback()
	d, err := lockDispatch(ctx, tx, run)
	if err != nil {
		return d, err
	}
	task := lookup.Task
	if !d.matchesTaskScope(task) || !agentgateway.ValidID(task.AgentID) {
		return d, core.ErrNotFound
	}
	if trace := lookup.Dispatch; trace != nil && trace.Target != d.Target {
		return d, core.ErrNotFound
	}
	group := d.Target.Type == "group"
	if group && (lookup.Dispatch == nil || !slices.Contains(lookup.Dispatch.CandidateAgentIDs, task.AgentID)) {
		return d, core.ErrNotFound
	}
	if !d.matchesTask(task) {
		if !group || !d.canRebindGroup(lookup) {
			return d, core.ErrNotFound
		}
		if err = clearAssignmentPin(ctx, tx, run); err != nil {
			return d, err
		}
		d.attempt, d.version, d.node, d.ModelID, d.authorSource, d.AssignedAgent, d.remoteCancelling = nil, nil, nil, "", "", "", false
	}
	if task.Attempt != nil && task.Status != "queued" && (!group || groupAttemptMatches(lookup)) {
		d.AssignedAgent = task.AgentID
	}
	if err = recordTaskObservation(ctx, tx, run, d.AssignedAgent, task.Status, task.Reason); err != nil {
		return d, err
	}
	return d, tx.Commit()
}
