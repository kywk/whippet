package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/core"
)

func (d *Dispatcher) send(ctx context.Context, a attemptRow) (AttemptView, error) {
	p := a.P
	acquire, stop := context.WithTimeout(ctx, a.Deadline.Sub(d.now()))
	lease, err := d.Runtime.Acquire(acquire, a.Workspace, p)
	stop()
	if err != nil {
		return d.cannotSend(ctx, a, err)
	}
	view, ok, err := d.markSending(ctx, a)
	if err != nil || !ok {
		return view, err
	}
	p = view.Progress
	var in map[string]any
	if err = json.Unmarshal(p.Input, &in); err != nil {
		return d.settle(ctx, a.ID, "failed", ReasonOutputInvalid, func(q *Progress) { q.Phase, q.Reason = PhaseFailed, ReasonOutputInvalid })
	}
	timeout := d.SendTimeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, min(timeout, a.Deadline.Sub(d.now())))
	defer cancel()
	if err = d.claim.check(ctx, d.DB); err != nil {
		return view, err
	}
	task, err := lease.SendMessage(callCtx, p.Alias, dispatchMessage(p.MessageID, in))
	if err != nil {
		return d.sendFailed(ctx, a, classifySend(err))
	}
	return d.accepted(ctx, a, task)
}

func dispatchMessage(messageID string, input map[string]any) corgisdk.Object {
	return corgisdk.Object{
		// Get the task ID before the SDK timeout and poll for the signed result.
		"configuration": corgisdk.Object{"returnImmediately": true},
		"message": corgisdk.Object{
			"messageId": messageID, "role": "ROLE_USER", "parts": []corgisdk.Object{{"data": input}},
		},
	}
}

// cannotSend handles a failure before any request was made.
func (d *Dispatcher) cannotSend(ctx context.Context, a attemptRow, err error) (AttemptView, error) {
	reason, ok := refusalReason(err)
	if !ok {
		return a.view(), err // transport trouble: the next tick tries again
	}
	if a.P.Exposed {
		return d.settleUnknown(ctx, a, reason, GapG1, 0, "")
	}
	f := classifySend(err)
	return d.settle(ctx, a.ID, "failed", reason, func(p *Progress) {
		p.Phase, p.Reason, p.TraceID, p.HTTPStatus = PhaseRefused, reason, f.TraceID, f.HTTPStatus
	})
}

// markSending stores the intent to send before the request
// leaves. A cancel recorded earlier stops the send here.
func (d *Dispatcher) markSending(ctx context.Context, a attemptRow) (AttemptView, bool, error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, false, err
	}
	defer tx.Rollback()
	cur, err := d.lockClaim(ctx, tx, a.ID)
	if err != nil {
		return AttemptView{}, false, err
	}
	var run string
	var expired bool
	if err = tx.QueryRowContext(ctx, `SELECT CASE WHEN cancel_requested THEN 'cancelling' ELSE status END,$2::timestamptz<=clock_timestamp() FROM runs WHERE id=$1 FOR UPDATE`, cur.RunID, cur.Deadline).Scan(&run, &expired); err != nil {
		return AttemptView{}, false, err
	}
	if expired {
		return cur.view(), false, nil
	}
	if cur.State == "closed" || cur.P.Exposed || cur.P.CancelIntent != "" || run != "running" {
		tx.Rollback()
		if cur.State != "closed" && cur.P.CancelIntent != "" && !cur.P.Exposed {
			v, err := d.settle(ctx, cur.ID, "cancelled", cur.P.CancelIntent, nil)
			return v, false, err
		}
		return cur.view(), false, nil
	}
	why, err := d.authority(ctx, tx, cur.Workspace, cur.Role, cur.P.SourceID, &cur.P)
	if err != nil {
		return AttemptView{}, false, err
	}
	if why != nil {
		tx.Rollback()
		v, err := d.cannotSend(ctx, cur, errPrincipal)
		return v, false, err
	}
	cur.P.Phase, cur.P.Exposed, cur.P.RetryAt = PhaseSending, true, nil
	cur.P.Sends++
	if err = saveProgress(ctx, tx, cur.ID, cur.P); err != nil {
		return AttemptView{}, false, err
	}
	if err = d.commitClaim(ctx, tx); err != nil {
		return AttemptView{}, false, err
	}
	return cur.view(), true, nil
}

func (d *Dispatcher) sendFailed(ctx context.Context, a attemptRow, f sendFailure) (AttemptView, error) {
	switch f.Kind {
	case sendRejected:
		// Corgi (or the SDK) refused it: the request was not accepted. Never resend.
		return d.settle(ctx, a.ID, "failed", f.Reason, func(p *Progress) {
			p.Phase, p.Reason, p.TraceID, p.HTTPStatus, p.Exposed = PhaseRejected, f.Reason, f.TraceID, f.HTTPStatus, false
		})
	case sendRetry:
		return d.update(ctx, a.ID, func(p *Progress) {
			at := d.now().Add(max(f.RetryAfter, time.Second))
			p.Phase, p.Reason, p.TraceID, p.HTTPStatus, p.RetryAt, p.Exposed = PhaseRetryWait, f.Reason, f.TraceID, f.HTTPStatus, &at, false
		})
	default:
		return d.settleUnknown(ctx, a, f.Reason, "", f.HTTPStatus, f.TraceID)
	}
}

// refusalReason says whether an agent lookup failure is a definite refusal
// (the principal cannot see the subproject, the alias is not available)
// rather than trouble that a later attempt may overcome.
func refusalReason(err error) (string, bool) {
	var u *UnavailableError
	switch {
	case errors.Is(err, errPrincipal):
		return ReasonPrincipal, true
	case errors.As(err, &u):
		return ReasonUnavailable + ":" + u.Reason, true
	case errors.Is(err, ErrSubprojectUnavailable), errors.Is(err, ErrNoCorgiAssignment), errors.Is(err, core.ErrNotFound):
		return ReasonUnavailable, true
	}
	switch classify(err).status {
	case 401, 403, 404:
		return ReasonNoAccess, true
	}
	return "", false
}
