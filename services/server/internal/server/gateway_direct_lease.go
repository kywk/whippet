package server

import (
	"context"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

// Keep provider calls inside the lifetime confirmed by the node's latest
// assignment or heartbeat. A Server restart needs a fresh node inventory.
type directAuthorLeases struct {
	mu     sync.Mutex
	active map[agentgateway.Lease]*directAuthorLease
}

type directAuthorLease struct {
	ctx    context.Context
	cancel context.CancelFunc
	expiry time.Time
	timer  *time.Timer
}

func (l *directAuthorLeases) renew(key agentgateway.Lease, expiry time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil {
		l.active = make(map[agentgateway.Lease]*directAuthorLease)
	}
	entry := l.active[key]
	if entry != nil {
		// An acknowledgement received after the old deadline cannot revive this attempt.
		if entry.ctx.Err() != nil || !time.Now().Before(entry.expiry) {
			entry.cancel()
			return
		}
		entry.expiry = expiry
		entry.timer.Reset(time.Until(expiry))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry = &directAuthorLease{ctx: ctx, cancel: cancel, expiry: expiry}
	l.active[key] = entry
	entry.timer = time.AfterFunc(time.Until(expiry), func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.active[key] == entry && !time.Now().Before(entry.expiry) {
			entry.cancel()
		}
	})
}

func (l *directAuthorLeases) stop(key agentgateway.Lease) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry := l.active[key]; entry != nil {
		entry.cancel()
		entry.timer.Stop()
		delete(l.active, key)
	}
}

func (l *directAuthorLeases) modelContext(parent context.Context, key agentgateway.Lease) (context.Context, context.CancelFunc, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.active[key]
	if entry == nil || entry.ctx.Err() != nil || !time.Now().Before(entry.expiry) {
		return nil, nil, ErrNotFound
	}
	if err := parent.Err(); err != nil {
		return nil, nil, err
	}
	// Revoking the node lease synchronously cancels its provider contexts.
	ctx, cancel := context.WithCancel(entry.ctx)
	stop := context.AfterFunc(parent, cancel)
	return ctx, func() { stop(); cancel() }, nil
}
