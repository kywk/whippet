package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var resultReference = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,511}$`)

type Status string

const (
	Succeeded    Status = "succeeded"
	Failed       Status = "failed"
	WaitingInput Status = "waiting_input"
	Cancelled    Status = "cancelled"
)

type Outcome struct {
	Status    Status
	ResultRef string
}

// Worker must honor cancellation and stop its resources before returning.
// The Manager considers an attempt reclaimed only after the Worker returns.
type Worker func(context.Context, Assignment) (Outcome, error)

type ManagerConfig struct {
	Capacity        int
	Capabilities    []string
	ReadyModelIDs   []string
	PollInterval    time.Duration
	ShutdownTimeout time.Duration
	OnControlError  func(error)
}

type Manager struct {
	client  *NodeClient
	worker  Worker
	config  ManagerConfig
	running atomic.Bool
}

func NewManager(client *NodeClient, worker Worker, config ManagerConfig) (*Manager, error) {
	if client == nil || worker == nil || config.Capacity < 1 || config.PollInterval < 0 || config.ShutdownTimeout < 0 {
		return nil, errors.New("invalid node runtime configuration")
	}
	config.Capabilities = append([]string{}, config.Capabilities...)
	config.ReadyModelIDs = append([]string{}, config.ReadyModelIDs...)
	for _, id := range slices.Concat(config.Capabilities, config.ReadyModelIDs) {
		if !identifier.MatchString(id) {
			return nil, errors.New("invalid capability or model ID")
		}
	}
	if config.PollInterval == 0 {
		config.PollInterval = 500 * time.Millisecond
	}
	if config.ShutdownTimeout == 0 {
		config.ShutdownTimeout = 10 * time.Second
	}
	return &Manager{client: client, worker: worker, config: config}, nil
}

type nodeSession struct {
	manager        *Manager
	attempts       map[Lease]*localAttempt
	claimID        string
	claimUncertain bool
	heartbeatDue   time.Time
	healthy        bool
}

type localAttempt struct {
	guard   *leaseGuard
	done    <-chan Outcome
	outcome Outcome
	missing bool
}

// Run registers, reconciles, and polls for assignments. Provision one live
// runtime per node token. Recovered assignments from a prior runtime are
// reclaimed after registration and never executed a second time.
func (m *Manager) Run(ctx context.Context) error {
	if !m.running.CompareAndSwap(false, true) {
		return errors.New("node runtime is already running")
	}
	workCtx, stopWork := context.WithCancel(ctx)
	session := nodeSession{manager: m, attempts: make(map[Lease]*localAttempt)}
	defer func() {
		stopWork()
		session.collect()
		for _, attempt := range session.attempts {
			if attempt.done != nil {
				go session.releaseAfterWorkers()
				return
			}
		}
		m.running.Store(false)
	}()
	for ctx.Err() == nil {
		h, err := m.client.register(ctx, m.config.Capabilities, m.config.ReadyModelIDs)
		if err == nil {
			err = session.reconcile(h)
		}
		if err == nil {
			return session.run(workCtx, stopWork)
		}
		if nodeRejected(err) {
			return err
		}
		m.report(err)
		pause(ctx, m.config.PollInterval)
	}
	return nil
}

func (s *nodeSession) run(ctx context.Context, stopWork context.CancelFunc) error {
	var rejected error
	for ctx.Err() == nil {
		if !time.Now().Before(s.heartbeatDue) {
			if rejected = s.pulse(ctx, false); rejected != nil {
				break
			}
		}
		s.collect()
		if rejected = s.finish(ctx); rejected != nil {
			break
		}
		if s.healthy && time.Now().Before(s.heartbeatDue) && len(s.attempts) < s.manager.config.Capacity && ctx.Err() == nil {
			if rejected = s.claim(ctx); rejected != nil {
				break
			}
		}
		pause(ctx, min(s.manager.config.PollInterval, time.Until(s.heartbeatDue)))
	}
	stopWork()
	if rejected != nil {
		// An unauthenticated or disabled node can no longer confirm reclamation.
		// Wait for workers to stop before allowing this Manager to be restarted.
		return errors.Join(rejected, s.waitForWorkers(ctx))
	}
	return s.drain(ctx)
}

func (s *nodeSession) claim(ctx context.Context) error {
	if s.claimID == "" {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return err
		}
		s.claimID = hex.EncodeToString(random[:])
	}
	assignment, err := s.manager.client.claim(ctx, s.claimID)
	if err != nil {
		if nodeRejected(err) {
			return err
		}
		s.claimUncertain = !hasCode(err, "stale_lease")
		if !s.claimUncertain {
			s.claimID = ""
		} else {
			s.manager.report(err)
		}
		return nil
	}
	s.claimUncertain = false
	if assignment == nil {
		return nil
	}
	s.claimID = ""
	if _, known := s.attempts[assignment.Lease]; known {
		return nil
	}
	if assignment.CancelRequested || !assignment.ExpiresAt.After(time.Now()) || ctx.Err() != nil {
		s.attempts[assignment.Lease] = &localAttempt{outcome: Outcome{Status: Cancelled}}
		return nil
	}
	guard := newLeaseGuard(ctx, assignment.ExpiresAt)
	done := make(chan Outcome, 1)
	s.attempts[assignment.Lease] = &localAttempt{guard: guard, done: done}
	go func() {
		if guard.ctx.Err() != nil {
			done <- Outcome{Status: Cancelled}
			return
		}
		outcome, err := s.manager.worker(guard.ctx, *assignment)
		if err != nil || !validOutcome(outcome) {
			outcome = Outcome{Status: Failed}
		}
		done <- outcome
	}()
	return nil
}

func validOutcome(outcome Outcome) bool {
	if outcome.ResultRef != "" && !resultReference.MatchString(outcome.ResultRef) {
		return false
	}
	switch outcome.Status {
	case Succeeded, WaitingInput, Failed:
		return true
	case Cancelled:
		return outcome.ResultRef == ""
	default:
		return false
	}
}

func (s *nodeSession) pulse(ctx context.Context, draining bool) error {
	leases := make([]Lease, 0, len(s.attempts))
	for lease, attempt := range s.attempts {
		if attempt.missing || attempt.outcome.Status == Cancelled || attempt.done != nil && attempt.guard.ctx.Err() != nil {
			continue
		}
		leases = append(leases, lease)
	}
	h, err := s.manager.client.heartbeat(ctx, draining, s.manager.config.ReadyModelIDs, leases)
	if !draining && hasCode(err, "invalid_state") {
		h, err = s.manager.client.register(ctx, s.manager.config.Capabilities, s.manager.config.ReadyModelIDs)
	}
	if err == nil {
		err = s.reconcile(h)
	}
	if err == nil {
		return nil
	}
	s.healthy = false
	s.heartbeatDue = time.Now().Add(s.manager.config.PollInterval)
	if nodeRejected(err) {
		return err
	}
	s.manager.report(err)
	return nil
}

func (s *nodeSession) reconcile(h heartbeat) error {
	if h.HeartbeatIntervalSeconds <= 0 || h.HeartbeatIntervalSeconds > int64((1<<63-1)/time.Second) {
		return errors.New("Gateway returned an invalid heartbeat interval")
	}
	s.heartbeatDue = time.Now().Add(time.Duration(h.HeartbeatIntervalSeconds) * time.Second)
	s.healthy = true
	remote := make(map[Lease]leaseStatus, len(h.Assignments))
	for _, a := range h.Assignments {
		remote[a.Lease] = a
	}
	for lease, attempt := range s.attempts {
		a, tracked := remote[lease]
		attempt.missing = !tracked
		if !tracked || a.CancelRequested {
			attempt.cancel()
		} else if attempt.done != nil {
			attempt.guard.renew(a.ExpiresAt)
		}
		delete(remote, lease)
	}
	if s.claimUncertain {
		// Retrying the same claim distinguishes a lost response in this session
		// from an orphaned lease left behind by an earlier session.
		return nil
	}
	for lease := range remote {
		s.attempts[lease] = &localAttempt{outcome: Outcome{Status: Cancelled}}
	}
	return nil
}

func (a *localAttempt) cancel() {
	if a.done != nil {
		a.guard.cancel()
	} else {
		a.outcome = Outcome{Status: Cancelled}
	}
}

func (s *nodeSession) collect() {
	for lease, attempt := range s.attempts {
		select {
		case outcome := <-attempt.done:
			if attempt.guard.stop() {
				outcome = Outcome{Status: Cancelled}
			}
			attempt.done = nil
			attempt.outcome = outcome
		default:
		}
		if attempt.done == nil && attempt.missing {
			delete(s.attempts, lease)
		}
	}
}

func (s *nodeSession) finish(ctx context.Context) error {
	for lease, attempt := range s.attempts {
		if attempt.done != nil || (attempt.outcome.Status == Cancelled && s.workerStillRunning(lease.AttemptID)) {
			continue
		}
		if s.healthy && !time.Now().Before(s.heartbeatDue) {
			break
		}
		err := s.manager.client.finish(ctx, lease, attempt.outcome)
		if err == nil {
			delete(s.attempts, lease)
			continue
		}
		if hasCode(err, "stale_lease") || hasCode(err, "invalid_state") || hasCode(err, "policy_denied") {
			attempt.cancel()
		} else if nodeRejected(err) {
			return err
		} else {
			s.manager.report(err)
		}
		// Back off finishing until the next pass so a lost connection cannot
		// starve the heartbeats of other still-running attempts.
		break
	}
	return nil
}

func (s *nodeSession) workerStillRunning(attemptID string) bool {
	for lease, attempt := range s.attempts {
		if lease.AttemptID == attemptID && attempt.done != nil {
			return true
		}
	}
	return false
}

func (s *nodeSession) drain(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.manager.config.ShutdownTimeout)
	defer cancel()
	s.claimUncertain = false
	for {
		if err := s.pulse(ctx, true); err != nil {
			return errors.Join(err, s.waitForWorkers(ctx))
		}
		s.collect()
		if err := s.finish(ctx); err != nil {
			return err
		}
		if len(s.attempts) == 0 && s.healthy {
			return nil
		}
		if ctx.Err() != nil {
			return errors.New("timed out draining the node")
		}
		pause(ctx, s.manager.config.PollInterval)
	}
}

func (s *nodeSession) waitForWorkers(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.manager.config.ShutdownTimeout)
	defer cancel()
	for _, attempt := range s.attempts {
		if attempt.done != nil {
			select {
			case <-attempt.done:
				attempt.guard.stop()
				attempt.done = nil
			case <-ctx.Done():
				return errors.New("timed out stopping the worker")
			}
		}
	}
	return nil
}

func (s *nodeSession) releaseAfterWorkers() {
	for _, attempt := range s.attempts {
		if attempt.done != nil {
			<-attempt.done
			attempt.guard.stop()
		}
	}
	s.manager.running.Store(false)
}

func nodeRejected(err error) bool {
	var apiError *APIError
	return errors.As(err, &apiError) && (apiError.Status == 400 || apiError.Status == 401 || apiError.Status == 403)
}

func (m *Manager) report(err error) {
	if m.config.OnControlError != nil {
		m.config.OnControlError(err)
	}
}

func pause(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// The timer keeps local cancellation independent of control-plane requests.
// An acknowledgement received after the old deadline cannot revive a worker.
type leaseGuard struct {
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	expiresAt time.Time
	timer     *time.Timer
}

func newLeaseGuard(ctx context.Context, expiresAt time.Time) *leaseGuard {
	ctx, cancel := context.WithCancel(ctx)
	guard := &leaseGuard{ctx: ctx, cancel: cancel}
	guard.renew(expiresAt)
	return guard
}

func (g *leaseGuard) renew(expiresAt time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.ctx.Err() != nil || !expiresAt.After(now) || !g.expiresAt.IsZero() && !g.expiresAt.After(now) {
		g.cancel()
		return
	}
	if g.timer != nil {
		g.timer.Stop()
	}
	g.expiresAt = expiresAt
	g.timer = time.AfterFunc(time.Until(expiresAt), func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.expiresAt.After(time.Now()) {
			g.cancel()
		}
	})
}

func (g *leaseGuard) stop() (cancelled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.timer != nil {
		g.timer.Stop()
	}
	cancelled = g.ctx.Err() != nil || !g.expiresAt.After(time.Now())
	g.cancel()
	return cancelled
}
