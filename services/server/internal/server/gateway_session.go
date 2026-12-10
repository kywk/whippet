package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
)

type gatewayController struct {
	store    *Postgres
	engine   *Engine
	external bool
	ready    bool
	claimID  string
}

func (c *gatewayController) node() (*agentgateway.Node, string) {
	g := c.store.gateway
	if c.external {
		return g.external, g.config.ExternalNodeID
	}
	return g.node, g.config.NodeID
}

func (c *gatewayController) registration() agentgateway.SessionOptions {
	options := agentgateway.SessionOptions{
		Kind: "manager", ModelRoute: "gateway",
		Capabilities:  []string{gatewayAuthorCapability, gatewayBrowserVerifyCapability},
		ReadyModelIDs: c.store.gateway.config.ModelIDs,
		AgentResources: &agentgateway.ResourceCapabilities{
			ManifestVersions: []int{2}, ContentFormats: []string{"text/plain"},
			MaxResolvedTextBytes: agentgateway.MaxInlineResourceTextBytes, RuntimeCapabilities: []string{"layered_load"},
		},
	}
	if c.external {
		options.Kind, options.ModelRoute = "worker", "external"
		options.Capabilities, options.ReadyModelIDs = []string{gatewayExternalCapability}, nil
		config := c.store.gateway.config
		options.WorkerPools = []agentgateway.WorkerPool{{
			PoolID: "default", Capacity: 1, ProviderID: config.ExternalProviderID, Model: config.ExternalModelID,
		}}
	}
	return options
}

func (c *gatewayController) heartbeatInput(ctx context.Context) (leases []agentgateway.Lease, draining bool, err error) {
	p := c.store
	if !c.external {
		conn := p.Nodes.Connection(p.gateway.config.ManagerID)
		draining = !conn.GatewayAuthor || !conn.Online(time.Now())
	}
	_, nodeID := c.node()
	rows, err := p.DB.QueryContext(ctx, `SELECT g.gateway_attempt_id,g.lease_version FROM gateway_author_dispatches g
		WHERE g.settled_at IS NULL AND g.rejected_capability IS NULL AND g.node_id=$1 AND (NOT $2 OR EXISTS(
			SELECT FROM external_author_claims a JOIN agent_tokens t ON t.id=a.token_id
			WHERE a.run_id=g.run_id AND a.state='active' AND t.revoked_at IS NULL
			AND (a.expires_at>now() OR g.worker_result IS NOT NULL)))
		ORDER BY g.gateway_attempt_id`, nodeID, c.external)
	if err != nil {
		return nil, draining, err
	}
	defer rows.Close()
	for rows.Next() {
		var lease agentgateway.Lease
		if err = rows.Scan(&lease.AttemptID, &lease.Version); err != nil {
			return nil, draining, err
		}
		leases = append(leases, lease)
	}
	return leases, draining, rows.Err()
}

func (c *gatewayController) run(ctx context.Context, log *slog.Logger) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		err := c.runSession(ctx, log, tick.C)
		if ctx.Err() != nil {
			return
		}
		_, nodeID := c.node()
		log.Warn("Corgi node session ended", "node", nodeID, "error", err)
		if gatewayAPICode(err, "session_superseded") {
			return
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
		}
	}
}

func (c *gatewayController) runSession(ctx context.Context, log *slog.Logger, tick <-chan time.Time) error {
	options := c.registration()
	leases, draining, err := c.heartbeatInput(ctx)
	if err != nil {
		return err
	}
	options.Leases, options.Draining = leases, draining
	node, nodeID := c.node()
	session := node.StartSession(ctx, options)
	defer session.Close()
	defer func() {
		c.ready = false
		if c.external {
			c.store.gateway.externalSession.observe(nil)
		}
	}()
	var refresh <-chan struct{}
	if c.external {
		refresh = c.store.gateway.externalSession.changed
	}
	report := func(err error) {
		if err != nil && ctx.Err() == nil {
			log.Warn("Corgi reconciliation pending", "node", nodeID, "error", err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return session.Close()
		case <-tick:
			report(c.step(ctx))
		case <-refresh:
		case event, open := <-session.Events():
			if !open {
				return session.Wait()
			}
			if state := event.State; state != nil {
				c.ready = state.Agent.ID == nodeID && state.Agent.Kind == options.Kind && state.Agent.Route == options.ModelRoute
				if !c.ready {
					return errGatewayUnavailable
				}
				if c.external {
					c.store.gateway.externalSession.observe(state)
				}
				for _, assignment := range state.Assignments {
					report(c.bind(ctx, assignment))
				}
			}
			if event.Wake {
				report(c.claimManaged(ctx))
			}
		}
		leases, draining, err = c.heartbeatInput(ctx)
		if err != nil {
			report(err)
		} else {
			session.UpdateHeartbeat(leases, draining)
		}
	}
}

func (c *gatewayController) claimManaged(ctx context.Context) error {
	if c.external || !c.ready {
		return nil
	}
	p := c.store
	g := p.gateway
	conn := p.Nodes.Connection(g.config.ManagerID)
	if !conn.GatewayAuthor || !conn.Online(time.Now()) {
		return nil
	}
	manager, err := p.Nodes.DispatchState(ctx, p.DB, g.config.ManagerID, false)
	if err != nil {
		return err
	}
	occupied, err := p.Nodes.Occupancy(ctx, p.DB, manager.ID)
	if err != nil || conn.Available(manager.Capacity, occupied) == 0 || manager.Control != "enabled" {
		return err
	}
	if c.claimID == "" {
		c.claimID = NewID()
	}
	callCtx, cancel := gatewayCallContext(ctx)
	assignment, err := g.node.Claim(callCtx, c.claimID)
	cancel()
	if err != nil {
		// An uncertain claim replays with the same ID until inventory or a
		// definitive response accounts for the attempt.
		if gatewayAPICode(err, "stale_lease") || gatewayAPICode(err, "invalid_state") ||
			gatewayAPICode(err, "policy_denied") || gatewayAPICode(err, "not_found") {
			c.claimID = ""
		}
		return err
	}
	c.claimID = ""
	if assignment != nil {
		return c.bind(ctx, *assignment)
	}
	return nil
}

type gatewayExternalSession struct {
	mu          sync.Mutex
	ready       bool
	assignments map[agentgateway.Lease]agentgateway.Assignment
	changed     chan struct{}
}

func (s *gatewayExternalSession) observe(state *agentgateway.SessionState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ready = state != nil
	s.assignments = nil
	if state == nil {
		return
	}
	s.assignments = make(map[agentgateway.Lease]agentgateway.Assignment, len(state.Assignments))
	for _, assignment := range state.Assignments {
		s.assignments[assignment.Lease] = assignment
	}
}

func (s *gatewayExternalSession) acceptClaim(assignment agentgateway.Assignment) {
	s.mu.Lock()
	if latest, present := s.assignments[assignment.Lease]; s.ready &&
		(!present || !latest.CancelRequested && latest.ExpiresAt.Before(assignment.ExpiresAt)) {
		s.assignments[assignment.Lease] = assignment
	}
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *gatewayExternalSession) renew(d gatewayDispatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready {
		return errGatewayUnavailable
	}
	a, ok := s.assignments[d.lease()]
	if !ok || a.CancelRequested || !a.ExpiresAt.After(time.Now()) || !d.matchesAssignmentWork(a) || !d.matchesAuthorSource(a) {
		return ErrConflict
	}
	return nil
}

func gatewayAPICode(err error, code string) bool {
	var response *agentgateway.APIError
	return errors.As(err, &response) && response.Code == code
}

func gatewayCallContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 3*time.Second)
}
