package corgi

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

var (
	ErrLeaseLost = errors.New("corgi: dispatch lease lost")
	errCapacity  = errors.New("corgi: project occupied")
)

// Only the per-call copy of Dispatcher carries a claim. Never reconstruct
// authority from a row read after a remote call.
type dispatchClaim struct {
	id, owner      string
	epoch, version int64
}

const fence = `attempt_id=$1 AND corgi_owner=$2 AND corgi_epoch=$3 AND lease_expires_at>clock_timestamp()`

func (c *dispatchClaim) check(ctx context.Context, q core.QueryDB) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM dispatch_attempts WHERE `+fence+` AND corgi_version=$4)`, c.id, c.owner, c.epoch, c.version).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrLeaseLost
	}
	return nil
}

// Match Cancel's lock order for all operations that can update a Run.
func (d *Dispatcher) lockClaim(ctx context.Context, tx *sql.Tx, id string) (attemptRow, error) {
	if d.claim == nil || d.claim.id != id {
		return attemptRow{}, ErrLeaseLost
	}
	var stopping bool
	if err := tx.QueryRowContext(ctx, `SELECT r.cancel_requested OR r.status IN ('cancelling','cancelled') FROM runs r JOIN dispatch_attempts a ON a.run_id=r.id WHERE a.attempt_id=$1 FOR UPDATE OF r`, id).Scan(&stopping); err != nil {
		return attemptRow{}, err
	}
	a, err := scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 FOR UPDATE OF a`, id))
	if err != nil {
		return a, err
	}
	// A Run cancellation can commit before the scheduler sees it.
	if stopping && a.P.Exposed && a.P.CancelIntent == "" {
		a.P.CancelIntent = "run_cancelled"
	}
	return a, d.claim.check(ctx, tx)
}

// Check again after the applier, so even a long local transaction rolls back
// its domain writes if it outlives the lease.
func (d *Dispatcher) commitClaim(ctx context.Context, tx *sql.Tx) error {
	c := d.claim
	var hint sql.NullString
	err := tx.QueryRowContext(ctx, `UPDATE dispatch_attempts SET corgi_version=corgi_version+1,
 corgi_due=COALESCE((progress#>>'{corgi,retryAt}')::timestamptz,clock_timestamp())
 WHERE `+fence+` AND corgi_version=$4 RETURNING corgi_version,
 CASE WHEN state='closed' THEN pg_notify('whippet_corgi','')::text END`, c.id, c.owner, c.epoch, c.version).Scan(&c.version, &hint)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (d *Dispatcher) keepAlive(ctx context.Context, cancel context.CancelFunc, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(d.resumeAfter() / 3)
	defer ticker.Stop()
	c := d.claim
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renew, stop := context.WithTimeout(ctx, d.resumeAfter()/3)
			res, err := d.DB.ExecContext(renew, `UPDATE dispatch_attempts SET lease_expires_at=clock_timestamp()+make_interval(secs=>$4)
 WHERE `+fence+` AND state<>'closed'`, c.id, c.owner, c.epoch, d.resumeAfter().Seconds())
			stop()
			if err == nil {
				if n, e := res.RowsAffected(); e == nil && n == 1 {
					continue
				}
			}
			cancel()
			return
		}
	}
}

// advance claims one due operation and decides from its locked current state.
// No row lock or transaction crosses an RPC.
func (d Dispatcher) advance(ctx context.Context, id string) (AttemptView, error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	a, err := scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 FOR UPDATE OF a SKIP LOCKED`, id))
	if errors.Is(err, sql.ErrNoRows) {
		a, err = scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1`, id))
		return a.view(), err
	}
	if err != nil {
		return AttemptView{}, err
	}
	if a.P.Phase == PhaseReconciling {
		return a.view(), nil
	}
	c := &dispatchClaim{id: id, owner: core.NewID()}
	var expired bool
	err = tx.QueryRowContext(ctx, `UPDATE dispatch_attempts SET corgi_owner=$2,corgi_epoch=corgi_epoch+1,
 lease_expires_at=clock_timestamp()+make_interval(secs=>$3)
 WHERE attempt_id=$1 AND corgi_operation_key IS NOT NULL AND state NOT IN ('closed','collecting','reconciling')
 AND lease_expires_at<=clock_timestamp() AND (corgi_due<=clock_timestamp() OR (state<>'cancelling' AND deadline_at<=clock_timestamp()))
 RETURNING corgi_epoch,corgi_version,deadline_at<=clock_timestamp()`, id, c.owner, d.resumeAfter().Seconds()).Scan(&c.epoch, &c.version, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return a.view(), nil
	}
	if err != nil {
		return AttemptView{}, err
	}
	if err = tx.Commit(); err != nil {
		return AttemptView{}, err
	}
	d.claim = c
	call, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go d.keepAlive(call, cancel, done)
	defer func() {
		cancel()
		<-done
		release, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		// Failure to yield is safe: peers will wait for expiry.
		_, _ = d.DB.ExecContext(release, `UPDATE dispatch_attempts SET corgi_owner=NULL,lease_expires_at=clock_timestamp() WHERE `+fence+` AND corgi_version=$4`, id, c.owner, c.epoch, c.version)
	}()
	switch {
	case a.P.CancelIntent != "" && !a.P.Exposed:
		return d.settle(call, id, "cancelled", a.P.CancelIntent, nil)
	case expired && !a.P.Exposed:
		return d.settle(call, id, "timed_out", ReasonTimedOut, func(p *Progress) { p.Phase, p.Reason = PhaseFailed, ReasonTimedOut })
	case a.P.TaskID != "" && expired && a.P.CancelIntent == "":
		// A deadline requests cancellation. Release still requires reconciliation.
		v, err := d.update(call, id, func(p *Progress) { p.CancelIntent = ReasonTimedOut })
		if err != nil {
			return v, err
		}
		a.P = v.Progress
		return d.observe(call, a)
	case a.P.TaskID != "":
		return d.observe(call, a)
	case a.P.Exposed || a.P.Phase == PhaseSending || a.P.Phase == PhaseUnknown:
		return d.recoverSend(call, a, expired)
	case a.P.Phase == PhasePrepared || a.P.Phase == PhaseRetryWait:
		return d.send(call, a)
	default:
		return a.view(), nil
	}
}
