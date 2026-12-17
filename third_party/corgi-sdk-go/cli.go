package corgi

import "context"

// WaitForHandshake lets a one-shot CLI read Agent.Status after the initial
// comparison, even when no requirement is available. Unlike Refresh it never
// starts a second request if the handshake has already finished.
func (p *Project) WaitForHandshake(ctx context.Context) error {
	p.c.mu.Lock()
	p = p.root()
	f := p.flight
	pending := p.result == nil && p.problem == nil && f != nil
	p.c.mu.Unlock()
	if pending {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.done:
			return f.err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, err := p.Result()
	return err
}
