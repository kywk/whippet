package corgi

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/core"
)

type Controller struct {
	service  *Service
	runtime  Runtime
	external bool
	ready    bool
	claimID  string
}

func (c *Controller) node() (*agentgateway.Node, string) {
	g := c.service.gateway
	if c.external {
		return g.external, g.config.ExternalNodeID
	}
	return g.node, g.config.NodeID
}

func (c *Controller) registration() agentgateway.SessionOptions {
	options := agentgateway.SessionOptions{
		Kind: "manager", ModelRoute: "gateway",
		Capabilities:  []string{AuthorCapability, BrowserVerifyCapability},
		ReadyModelIDs: c.service.gateway.config.ModelIDs,
		AgentResources: &agentgateway.ResourceCapabilities{
			ManifestVersions: []int{2}, ContentFormats: []string{"text/plain"},
			MaxResolvedTextBytes: agentgateway.MaxInlineResourceTextBytes, RuntimeCapabilities: []string{"layered_load"},
		},
	}
	if c.external {
		options.Kind, options.ModelRoute = "worker", "external"
		options.Capabilities, options.ReadyModelIDs = []string{ExternalCapability}, nil
		config := c.service.gateway.config
		options.WorkerPools = []agentgateway.WorkerPool{{
			PoolID: "default", Capacity: 1, ProviderID: config.ExternalProviderID, Model: config.ExternalModelID,
		}}
	}
	return options
}

func (c *Controller) heartbeatInput(ctx context.Context) (leases []agentgateway.Lease, draining bool, err error) {
	p := c.service
	if !c.external {
		conn := p.nodes.Connection(p.gateway.config.ManagerID)
		draining = !conn.GatewayAuthor || !conn.Online(time.Now())
	}
	_, nodeID := c.node()
	rows, err := sessionLeaseRows(ctx, p.db, nodeID, c.external)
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

func (c *Controller) run(ctx context.Context, log *slog.Logger) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		err := c.RunSession(ctx, log, tick.C)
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

func (c *Controller) RunSession(ctx context.Context, log *slog.Logger, tick <-chan time.Time) error {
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
			c.service.gateway.externalSession.observe(nil)
		}
	}()
	var refresh <-chan struct{}
	if c.external {
		refresh = c.service.gateway.externalSession.changed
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
			report(c.Step(ctx))
		case <-refresh:
		case event, open := <-session.Events():
			if !open {
				return session.Wait()
			}
			if state := event.State; state != nil {
				c.ready = state.Agent.ID == nodeID && state.Agent.Kind == options.Kind && state.Agent.Route == options.ModelRoute
				if !c.ready {
					return ErrUnavailable
				}
				if c.external {
					c.service.gateway.externalSession.observe(state)
				}
				for _, assignment := range state.Assignments {
					report(c.Bind(ctx, assignment))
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

func (c *Controller) claimManaged(ctx context.Context) error {
	if c.external || !c.ready {
		return nil
	}
	p := c.service
	g := p.gateway
	conn := p.nodes.Connection(g.config.ManagerID)
	if !conn.GatewayAuthor || !conn.Online(time.Now()) {
		return nil
	}
	manager, err := p.nodes.DispatchState(ctx, p.db, g.config.ManagerID, false)
	if err != nil {
		return err
	}
	occupied, err := p.nodes.Occupancy(ctx, p.db, manager.ID)
	if err != nil || conn.Available(manager.Capacity, occupied) == 0 || manager.Control != "enabled" {
		return err
	}
	if c.claimID == "" {
		c.claimID = core.NewID()
	}
	callCtx, cancel := CallContext(ctx)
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
		return c.Bind(ctx, *assignment)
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

func (s *gatewayExternalSession) renew(d Dispatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready {
		return ErrUnavailable
	}
	a, ok := s.assignments[d.lease()]
	if !ok || a.CancelRequested || !a.ExpiresAt.After(time.Now()) || !d.matchesAssignmentWork(a) || !d.matchesAuthorSource(a) {
		return core.ErrConflict
	}
	return nil
}

func gatewayAPICode(err error, code string) bool {
	var response *agentgateway.APIError
	return errors.As(err, &response) && response.Code == code
}

func CallContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 3*time.Second)
}

func (p *Service) Controller(external bool, runtime Runtime) *Controller {
	return &Controller{service: p, external: external, runtime: runtime}
}

// ExternalReady reports whether the outbound external Session can accept work.
func (p *Service) ExternalReady() bool {
	session := &p.gateway.externalSession
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.ready
}
