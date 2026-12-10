package agentgateway

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	sessionRequestTimeout = 10 * time.Second
	socketRetryInterval   = 30 * time.Minute
	socketFailureWindow   = 5 * time.Minute
	minPollGap            = 250 * time.Millisecond
)

var (
	errInvalidSession   = errors.New("invalid agent gateway session response")
	errUseLongPoll      = errors.New("agent gateway WebSocket unavailable")
	errSocketProtocol   = errors.New("agent gateway rejected a WebSocket heartbeat")
	errHeartbeatChanged = errors.New("agent gateway heartbeat changed")
)

type SessionOptions struct {
	Kind, ModelRoute string
	AgentResources   *ResourceCapabilities
	WorkerPools      []WorkerPool
	Capabilities     []string
	ReadyModelIDs    []string
	Leases           []Lease
	Draining         bool
}

// SessionState is a full snapshot of the node's assignments and eligibility.
type SessionState struct {
	Heartbeat
	Type          string `json:"type,omitempty"`
	Ack           *int64 `json:"ack,omitempty"`
	WorkAvailable bool   `json:"work_available"`
	Session       struct {
		ID         string `json:"session_id"`
		Epoch      int64  `json:"epoch"`
		Transport  string `json:"transport"`
		WakeReason string `json:"wake_reason"`
	} `json:"session"`
}

// SessionEvent carries the latest snapshot and any pending hint to call Claim.
// A standalone wake may arrive before a new snapshot.
type SessionEvent struct {
	State *SessionState
	Wake  bool
}

type sessionHeartbeat struct {
	Leases        []Lease  `json:"leases"`
	Draining      bool     `json:"draining"`
	ReadyModelIDs []string `json:"ready_model_ids"`
}

// NodeSession is the running outbound session for a node identity.
type NodeSession struct {
	events  chan SessionEvent
	done    chan struct{}
	cancel  context.CancelFunc
	err     error
	changed chan struct{}
	mu      sync.Mutex
	beat    sessionHeartbeat
}

// StartSession registers the node, then opens and maintains an outbound
// session until ctx is canceled or Gateway rejects the session. Use Events to
// reconcile assignments and handle work hints. Wait reports terminal errors.
func (n *Node) StartSession(ctx context.Context, options SessionOptions) *NodeSession {
	ctx, cancel := context.WithCancel(ctx)
	session := &NodeSession{
		events: make(chan SessionEvent, 1), done: make(chan struct{}), cancel: cancel,
		changed: make(chan struct{}, 1),
		beat: sessionHeartbeat{
			Leases:        append([]Lease{}, options.Leases...),
			Draining:      options.Draining,
			ReadyModelIDs: append([]string{}, options.ReadyModelIDs...),
		},
	}
	options.Capabilities = slices.Clone(options.Capabilities)
	options.WorkerPools = slices.Clone(options.WorkerPools)
	link := sessionLink{
		NodeSession: session, node: n, options: options,
	}
	go func() {
		defer close(session.done)
		defer close(session.events)
		defer cancel()
		session.err = link.run(ctx)
	}()
	return session
}

// Events coalesces snapshots when the caller is busy. It closes when the
// session stops, including when another process supersedes this session.
func (s *NodeSession) Events() <-chan SessionEvent { return s.events }

// Wait returns after the transport and any session cleanup have completed.
func (s *NodeSession) Wait() error {
	<-s.done
	return s.err
}

// Close stops the transport and deletes the session without releasing leases.
func (s *NodeSession) Close() error {
	s.cancel()
	return s.Wait()
}

// UpdateHeartbeat publishes the active leases and draining flag immediately
// and includes the latest values in future heartbeats.
func (s *NodeSession) UpdateHeartbeat(leases []Lease, draining bool) {
	s.mu.Lock()
	if s.beat.Draining == draining && slices.Equal(s.beat.Leases, leases) {
		s.mu.Unlock()
		return
	}
	s.beat.Leases = append([]Lease{}, leases...)
	s.beat.Draining = draining
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *NodeSession) snapshot() sessionHeartbeat {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.beat
}

func (s *NodeSession) emit(event SessionEvent) {
	select {
	case pending := <-s.events:
		if event.State == nil {
			event.State = pending.State
		}
		event.Wake = event.Wake || pending.Wake
	default:
	}
	s.events <- event
}

type sessionOpened struct {
	ID         string `json:"session_id"`
	Epoch      int64  `json:"epoch"`
	Transports struct {
		WebSocket string `json:"websocket"`
		LongPoll  string `json:"long_poll"`
	} `json:"transports"`
	IntervalSeconds int `json:"heartbeat_interval_seconds"`
	LeaseTTLSeconds int `json:"lease_ttl_seconds"`
	PollWaitMax     int `json:"poll_wait_max_seconds"`
}

// sessionLink is owned by the transport loop. The caller shares only the
// heartbeat input and receives snapshots through the NodeSession handle.
type sessionLink struct {
	*NodeSession
	node               *Node
	options            SessionOptions
	interval           time.Duration
	failures           int
	transportFallbacks int
}

func (s *sessionLink) run(ctx context.Context) (result error) {
	var opened sessionOpened
	defer func() {
		if opened.ID != "" && !sessionClosed(result) {
			result = errors.Join(result, s.deleteSession(ctx, opened.ID))
		}
	}()
	registered := false
	for ctx.Err() == nil {
		if !registered {
			if err := s.register(ctx); err != nil {
				if !retrySession(err) {
					return err
				}
				s.waitRetry(ctx, err)
				continue
			}
			registered = true
		}

		next, err := s.open(ctx)
		if err != nil {
			var fault *APIError
			switch {
			case errors.As(err, &fault) && fault.Code == "invalid_state":
				// A restarted Gateway may need the node to register again.
				registered = false
			case !retrySession(err):
				return err
			}
			s.waitRetry(ctx, err)
			continue
		}
		opened = next
		s.interval = heartbeatInterval(opened.IntervalSeconds)
		err = s.serve(ctx, opened)
		// Discard pending work hints and snapshots from the old session.
		select {
		case <-s.events:
		default:
		}
		if ctx.Err() != nil {
			return nil
		}
		var fault *APIError
		switch {
		case errors.As(err, &fault) && (fault.Code == "session_expired" || fault.Status == http.StatusNotFound):
			opened = sessionOpened{}
		case errors.Is(err, errSocketProtocol):
			// Opening a new session replaces the one whose frame was rejected.
		default:
			return err
		}
		s.waitRetry(ctx, err)
	}
	return nil
}

func (s *sessionLink) register(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, sessionRequestTimeout)
	defer cancel()
	beat := s.snapshot()
	options := s.options
	options.ReadyModelIDs, options.Draining = beat.ReadyModelIDs, beat.Draining
	_, err := s.node.Register(ctx, options)
	return err
}

func (s *sessionLink) sessionPath(id string) string {
	return s.node.prefix + "/sessions/" + id
}

func (s *sessionLink) open(ctx context.Context) (sessionOpened, error) {
	ctx, cancel := context.WithTimeout(ctx, sessionRequestTimeout)
	defer cancel()
	var opened sessionOpened
	_, err := s.node.client.request(ctx, "", http.MethodPost, s.node.prefix+"/sessions", struct {
		ProtocolVersion    int    `json:"protocol_version"`
		ClientName         string `json:"client_name"`
		ClientVersion      string `json:"client_version"`
		TransportFallbacks int    `json:"transport_fallbacks"`
	}{
		ProtocolVersion: 1, ClientName: "whippet", ClientVersion: "1", TransportFallbacks: s.transportFallbacks,
	}, &opened)
	if err != nil {
		return sessionOpened{}, err
	}
	path := "/v1" + s.sessionPath(opened.ID)
	if !ValidID(opened.ID) || opened.Transports.WebSocket != path+"/stream" ||
		opened.Transports.LongPoll != path+"/poll" || heartbeatInterval(opened.IntervalSeconds) == 0 {
		return sessionOpened{}, errInvalidSession
	}
	s.transportFallbacks = 0
	return opened, nil
}

func (s *sessionLink) deleteSession(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, err := s.node.client.request(ctx, "", http.MethodDelete, s.sessionPath(id), nil, nil)
	if sessionClosed(err) {
		return nil
	}
	return err
}

func sessionClosed(err error) bool {
	var fault *APIError
	if !errors.As(err, &fault) {
		return false
	}
	switch fault.Code {
	case "session_superseded", "session_expired", "transport_replaced":
		return true
	}
	return fault.Status == http.StatusNotFound || fault.IsAuthFailure()
}

func (s *sessionLink) serve(ctx context.Context, opened sessionOpened) error {
	var trySocketAt time.Time
	var earlyBreaks []time.Time
	for ctx.Err() == nil {
		var err error
		if trySocketAt.IsZero() {
			var receivedState bool
			receivedState, err = s.socket(ctx, opened)
			var fault *APIError
			switch {
			case receivedState:
				earlyBreaks = nil
			case ctx.Err() == nil && retrySession(err) && !errors.As(err, &fault):
				now := time.Now()
				earlyBreaks = slices.DeleteFunc(earlyBreaks, func(t time.Time) bool {
					return now.Sub(t) >= socketFailureWindow
				})
				earlyBreaks = append(earlyBreaks, now)
				if len(earlyBreaks) >= 3 {
					err = errUseLongPoll
					earlyBreaks = nil
				}
			}
			if errors.Is(err, errUseLongPoll) {
				trySocketAt = time.Now().Add(socketRetryInterval + rand.N(socketRetryInterval/6))
				s.transportFallbacks++
				continue
			}
		} else {
			err = s.poll(ctx, opened, trySocketAt)
			if err == nil {
				trySocketAt = time.Time{}
				s.transportFallbacks++
				continue
			}
		}
		if !retrySession(err) {
			return err
		}
		s.waitRetry(ctx, err)
	}
	return ctx.Err()
}

func retrySession(err error) bool {
	var fault *APIError
	if errors.As(err, &fault) {
		return fault.IsRateLimited() || fault.Status >= 500
	}
	return err != nil && !errors.Is(err, errInvalidSession) && !errors.Is(err, errSocketProtocol)
}

func (s *sessionLink) waitRetry(ctx context.Context, err error) {
	holdingLeases := len(s.snapshot().Leases) > 0
	limit := time.Duration(min(30, 1<<s.failures)) * time.Second
	s.failures = min(s.failures+1, 5)
	if holdingLeases {
		limit = min(2*time.Second, limit)
	}
	delay := rand.N(limit)
	var fault *APIError
	if errors.As(err, &fault) && fault.RetryAfter > delay {
		delay = fault.RetryAfter
		if holdingLeases {
			delay = min(delay, 2*time.Second)
		}
	}
	waitSession(ctx, delay)
}

func waitSession(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func heartbeatInterval(seconds int) time.Duration {
	if seconds <= 0 || seconds > 3600 {
		return 0
	}
	return time.Duration(seconds) * time.Second / 2
}

func (s *sessionLink) receive(opened sessionOpened, state SessionState, transport string) (bool, error) {
	if state.Session.ID != "" && state.Session.ID != opened.ID ||
		state.Session.Epoch != 0 && state.Session.Epoch != opened.Epoch {
		return false, nil
	}
	switch state.Type {
	case "session_superseded", "session_expired":
		return false, &APIError{Status: http.StatusConflict, Code: state.Type}
	case "wake":
		s.emit(SessionEvent{Wake: true})
		return false, nil
	case "state":
		if state.Session.WakeReason == "replaced" {
			return false, &APIError{Status: http.StatusConflict, Code: "transport_replaced"}
		}
		if interval := heartbeatInterval(state.IntervalSeconds); interval > 0 {
			s.interval = interval
		} else {
			state.IntervalSeconds = int(s.interval * 2 / time.Second)
		}
		if state.LeaseTTLSeconds == 0 {
			state.LeaseTTLSeconds = opened.LeaseTTLSeconds
		}
		s.failures = 0
		state.Session.ID, state.Session.Epoch, state.Session.Transport = opened.ID, opened.Epoch, transport
		s.emit(SessionEvent{State: &state, Wake: state.WorkAvailable || state.Session.WakeReason == "work"})
		return true, nil
	default:
		return false, nil
	}
}

func (s *sessionLink) poll(ctx context.Context, opened sessionOpened, trySocketAt time.Time) error {
	maxWait := opened.PollWaitMax
	if maxWait <= 0 {
		maxWait = 25
	}
	for ctx.Err() == nil && time.Now().Before(trySocketAt) {
		started := time.Now()
		wait := min(maxWait, 60, max(1, int(s.interval/time.Second)))
		state, err := s.pollOnce(ctx, opened.ID, wait)
		if errors.Is(err, errHeartbeatChanged) {
			continue
		}
		if err != nil {
			return err
		}
		if state.Type == "" {
			state.Type = "state"
		}
		if _, err := s.receive(opened, state, "long_poll"); err != nil {
			return err
		}
		if gap := time.Until(started.Add(minPollGap)); gap > 0 {
			waitSession(ctx, gap)
		}
	}
	return ctx.Err()
}

func (s *sessionLink) pollOnce(ctx context.Context, id string, wait int) (SessionState, error) {
	select {
	case <-s.changed:
	default:
	}
	beat := s.snapshot()
	ctx, timeout := context.WithTimeout(ctx, time.Duration(wait)*time.Second+sessionRequestTimeout)
	defer timeout()
	pollCtx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-s.changed:
			cancel(errHeartbeatChanged)
		case <-pollCtx.Done():
		}
	}()
	var state SessionState
	_, err := s.node.client.request(pollCtx, "", http.MethodPost, s.sessionPath(id)+"/poll", struct {
		sessionHeartbeat
		WaitSeconds int `json:"wait_seconds"`
	}{sessionHeartbeat: beat, WaitSeconds: wait}, &state)
	cancel(nil)
	<-done
	if errors.Is(err, context.Canceled) && errors.Is(context.Cause(pollCtx), errHeartbeatChanged) {
		return state, errHeartbeatChanged
	}
	return state, err
}
