package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

// Peer serializes writes from dispatch and independent admission checks.
type Peer interface {
	Send(core.Envelope) error
	Close() error
}

// A node lock guards updates to session state. Readiness is also checked by
// the scheduler and epoch lookups without taking that lock.
type Session struct {
	managerID    string
	tokenID      string
	revoked      bool
	capacity     int
	peer         Peer
	ready        atomic.Bool
	sent         map[string]time.Time
	node         Connection
	authorIntent bool

	worker       sync.Once
	done         chan struct{}
	dispatch     chan struct{}
	liveCommands chan LiveCommand
}

type nodeLock struct {
	sync.Mutex
	users int
}

type Engine struct {
	store   Work
	service *Service
	hooks   Hooks
	log     *slog.Logger
	// mu guards the session registry and live hub reference. Node
	// operations take their node lock before accessing this shared metadata.
	mu                sync.Mutex
	sessions          map[string]*Session
	nodeLocks         map[string]*nodeLock
	wake              chan struct{}
	liveHub           LiveEvents
	browserCalls      map[string]*BrowserCall
	browserCacheBytes int
}

func NewEngine(service *Service, work Work, hooks Hooks, log *slog.Logger) *Engine {
	if hooks.Now == nil {
		hooks.Now = time.Now
	}
	return &Engine{service: service, store: work, hooks: hooks, log: log, wake: make(chan struct{}, 1),
		sessions: map[string]*Session{}, nodeLocks: map[string]*nodeLock{}, browserCalls: map[string]*BrowserCall{}}
}

// Serialize socket operations and replacement by node ID across connection epochs.
func (e *Engine) lockNode(id string) func() {
	e.mu.Lock()
	lock := e.nodeLocks[id]
	if lock == nil {
		lock = &nodeLock{}
		e.nodeLocks[id] = lock
	}
	lock.users++
	e.mu.Unlock()
	lock.Lock()
	return func() {
		lock.Unlock()
		e.mu.Lock()
		lock.users--
		if lock.users == 0 && e.sessions[id] == nil {
			delete(e.nodeLocks, id)
		}
		e.mu.Unlock()
	}
}

func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	defer e.Close()
	if e.hooks.RecoverPlans != nil {
		workers.Add(1)
		go func() {
			defer workers.Done()
			e.hooks.RecoverPlans(ctx)
		}()
	}
	// Maintenance may encounter rows held by a node's dispatch transaction.
	// Coalesce its wakeups independently of the per-node dispatch passes.
	maintenance := make(chan struct{}, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-maintenance:
				stepCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
				err := e.maintain(stepCtx)
				cancel()
				if err != nil && ctx.Err() == nil {
					e.log.Error("dispatch maintenance", "error", err)
				}
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-e.wake:
		}
		select {
		case maintenance <- struct{}{}:
		default:
		}
		for _, s := range e.orderedNodeSessions() {
			if !s.ready.Load() {
				continue
			}
			s.worker.Do(func() {
				workers.Add(1)
				go func() {
					defer workers.Done()
					e.runNode(ctx, s)
				}()
			})
			select {
			case s.dispatch <- struct{}{}:
			default:
			}
		}
	}
}

func (e *Engine) runNode(ctx context.Context, s *Session) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case command := <-s.liveCommands:
			commandCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := e.SendLiveCommand(commandCtx, command)
			cancel()
			if err != nil && command.OnError != nil {
				command.OnError(err)
			}
		case <-s.dispatch:
			stepCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := e.tickCurrentNode(stepCtx, s)
			cancel()
			if err != nil && ctx.Err() == nil {
				e.log.Error("manager dispatch", "managerId", s.managerID, "error", err)
			}
		}
	}
}

func (e *Engine) Attach(ctx context.Context, managerID string, capacity int, peer Peer) (*Session, error) {
	return e.AttachNode(ctx, managerID, capacity, peer, nil, false)
}

func (e *Engine) AttachNode(ctx context.Context, managerID string, capacity int, peer Peer, caps *Capabilities, secure bool) (*Session, error) {
	return e.AttachManager(ctx, managerID, capacity, peer, caps, secure, false)
}

func (e *Engine) AttachManager(ctx context.Context, managerID string, capacity int, peer Peer, caps *Capabilities, secure, authorIntent bool) (*Session, error) {
	return e.attachPrincipal(ctx, Principal{DeploymentToken: true}, managerID, peer, core.ManagerHello{Capacity: capacity, AuthorIntent: authorIntent}, caps, secure)
}

func (e *Engine) AttachAuthenticatedManager(ctx context.Context, managerID string, peer Peer, hello core.ManagerHello, caps *Capabilities, secure bool) (*Session, error) {
	principal := PrincipalFromContext(ctx)
	if e.service == nil && principal.ID == "" && principal.TokenID == "" {
		principal.DeploymentToken = true
	}
	return e.attachPrincipal(ctx, principal, managerID, peer, hello, caps, secure)
}

func (e *Engine) attachPrincipal(ctx context.Context, principal Principal, managerID string, peer Peer, hello core.ManagerHello, caps *Capabilities, secure bool) (*Session, error) {
	capacity := hello.Capacity
	if len(managerID) == 0 || len(managerID) > 128 || capacity < 1 || capacity > 64 {
		return nil, fmt.Errorf("%w: hello requires managerId and positive capacity", core.ErrInvalid)
	}
	unlock := e.lockNode(managerID)
	var previous *Session
	defer func() {
		unlock()
		if previous != nil {
			e.managerLost(previous)
		}
	}()
	var err error
	if e.service != nil {
		var revision *string
		if caps != nil {
			revision = &caps.WorkerRevision
		}
		err = e.service.store.register(ctx, principal, managerID, capacity, revision)
	} else {
		err = e.store.RegisterManager(ctx, managerID, capacity)
	}
	if err != nil {
		return nil, err
	}
	if previous = e.nodeSession(managerID); previous != nil {
		e.invalidateNodeSession(previous)
	}
	conn, err := newNodeConnection(managerID, caps, secure)
	if err != nil {
		return nil, err
	}
	conn.DeploymentToken = principal.DeploymentToken
	conn.GatewayAuthor = secure && hello.GatewayAuthor
	conn.ManagedAuthor = secure && hello.ManagedAuthor
	conn.CustomReportSchemaVersion = hello.CustomReportSchemaVersion
	if e.service != nil && previous == nil {
		e.service.connections.Delete(managerID)
	}
	if e.hooks.Browser != nil {
		if err := e.hooks.Browser.MarkBrowserLeaseReclaimPending(ctx, managerID); err != nil {
			return nil, err
		}
		e.failBrowserCalls(managerID, "unknown_result")
	}
	// Even a fresh DB must reconcile the Manager's active journal before dispatch.
	s := &Session{authorIntent: hello.AuthorIntent, managerID: managerID, tokenID: principal.TokenID, capacity: capacity,
		peer: peer, sent: map[string]time.Time{}, node: conn, done: make(chan struct{}), dispatch: make(chan struct{}, 1), liveCommands: make(chan LiveCommand, 32)}
	e.mu.Lock()
	if previous != nil && previous.done != nil {
		close(previous.done)
	}
	e.sessions[managerID] = s
	e.mu.Unlock()
	e.Wake()
	return s, nil
}

func (e *Engine) Detach(s *Session) {
	unlock := e.lockNode(s.managerID)
	e.mu.Lock()
	current := e.sessions[s.managerID] == s
	if current {
		s.ready.Store(false)
		delete(e.sessions, s.managerID)
		if s.done != nil {
			close(s.done)
		}
	}
	e.mu.Unlock()
	if current {
		e.hooks.Intent.Clear(s)
		if e.service != nil {
			e.service.connections.Delete(s.managerID)
		}
		if e.hooks.Browser != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = e.hooks.Browser.MarkBrowserLeaseReclaimPending(ctx, s.managerID)
			cancel()
			e.failBrowserCalls(s.managerID, "unknown_result")
		}
	}
	_ = s.peer.Close()
	unlock()
	e.managerLost(s)
}

func (e *Engine) Close() {
	for _, session := range e.orderedNodeSessions() {
		e.Detach(session)
	}
}

// The caller holds the node lock and s is still the registered session.
func (e *Engine) invalidateNodeSession(s *Session) {
	s.ready.Store(false)
	s.revoked = true
	if e.service != nil {
		e.service.connections.Delete(s.managerID)
	}
	e.hooks.Intent.Clear(s)
	_ = s.peer.Close()
}

func (e *Engine) orderedNodeSessions() []*Session {
	e.mu.Lock()
	sessions := make([]*Session, 0, len(e.sessions))
	for _, s := range e.sessions {
		sessions = append(sessions, s)
	}
	e.mu.Unlock()
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].managerID < sessions[j].managerID })
	return sessions
}

func (e *Engine) nodeSession(id string) *Session {
	if id != "" {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.sessions[id]
	}
	var fallback *Session
	for _, s := range e.orderedNodeSessions() {
		if s.ready.Load() {
			if s.node.DeploymentToken {
				return s
			}
			if fallback == nil {
				fallback = s
			}
		}
	}
	return fallback
}

func ValidateEnvelope(m core.Envelope) error {
	if m.ProtocolVersion != 1 || m.MessageID == "" || len(m.MessageID) > 128 || m.ManagerID == "" || len(m.ManagerID) > 128 {
		return fmt.Errorf("%w: invalid protocolVersion, messageId or managerId", core.ErrInvalid)
	}
	return nil
}

func (e *Engine) Handle(ctx context.Context, s *Session, m core.Envelope) error {
	if m.Type == "agent.intent_result" {
		return e.HandleIntentResult(s, m)
	}
	if err := ValidateEnvelope(m); err != nil {
		return err
	}
	unlock := e.lockNode(s.managerID)
	endedRun := ""
	var affectedRuns []string
	defer func() {
		unlock()
		if endedRun != "" {
			e.EndLiveRun(endedRun)
		}
		if e.hooks.ProgressPlans != nil {
			if endedRun != "" {
				affectedRuns = append(affectedRuns, endedRun)
			}
			if len(affectedRuns) != 0 {
				// Reclaimed slots and results are already durable when Plan work starts.
				if err := e.hooks.ProgressPlans(ctx, affectedRuns); err != nil && ctx.Err() == nil {
					e.log.Error("progress plans for Manager attempts", "error", err)
				}
				e.Wake()
			}
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	stale := s.revoked || e.nodeSession(s.managerID) != s
	if stale || m.ManagerID != s.managerID {
		return core.ErrConflict
	}
	if e.service != nil {
		allowed, err := nodeSessionAuthorized(ctx, e.service.store.db, s, false)
		if err != nil {
			return err
		}
		if !allowed {
			return core.ErrForbidden
		}
	}
	if m.Type == "heartbeat" {
		var payload struct {
			Active   *[]core.ActiveAttempt `json:"active"`
			Admin    json.RawMessage       `json:"admin"`
			Sessions []reportedLease       `json:"sessions"`
		}
		if err := json.Unmarshal(m.Payload, &payload); err != nil || payload.Active == nil {
			return fmt.Errorf("%w: heartbeat requires active array", core.ErrInvalid)
		}
		var admin nodeHeartbeat
		if s.node.Capabilities != nil {
			var err error
			admin, err = parseNodeHeartbeat(payload.Admin, s.capacity)
			if err != nil {
				return err
			}
		} else if len(payload.Admin) != 0 {
			return core.ErrInvalid
		}
		known, err := e.store.AssignmentStates(ctx, s.managerID)
		if err != nil {
			return err
		}
		index := make(map[core.ActiveAttempt]AssignmentState, len(known))
		for _, a := range known {
			index[a.ActiveAttempt] = a
		}
		seen := map[core.ActiveAttempt]bool{}
		for _, a := range *payload.Active {
			if _, exists := index[a]; !exists || seen[a] {
				s.ready.Store(false)
				return fmt.Errorf("%w: unknown or repeated active attempt; dispatch paused", core.ErrConflict)
			}
			seen[a] = true
		}
		for _, a := range *payload.Active {
			// An active journal entry proves receipt even if the original ACK was lost.
			if !index[a].Acked {
				if err := e.store.Acknowledge(ctx, s.managerID, a.RunID, a.AttemptID); err != nil {
					s.ready.Store(false)
					return err
				}
			}
		}
		if e.service != nil {
			affectedRuns, err = e.service.ReleaseSlots(ctx, s.managerID, *payload.Active)
		} else {
			err = e.store.ReleaseSlots(ctx, s.managerID, *payload.Active)
		}
		if err != nil {
			return err
		}
		reportedOccupancy := len(*payload.Active)
		if e.hooks.Browser != nil {
			count, err := e.reconcileBrowserHeartbeat(ctx, s, payload.Sessions)
			if err != nil {
				return err
			}
			reportedOccupancy += count
		}
		if e.service != nil {
			if err := e.service.store.heartbeat(ctx, s.managerID); err != nil {
				return err
			}
		}
		if err := s.peer.Send(core.NewEnvelope("heartbeat_ack", s.managerID, "", "", s.node.acknowledgement())); err != nil {
			s.ready.Store(false)
			_ = s.peer.Close()
			return err
		}
		s.node.LastHeartbeat, s.node.FreeSlots = time.Now().UTC(), admin.FreeSlots
		s.node.ReportedOccupancy = reportedOccupancy
		if e.service != nil {
			e.service.PublishHeartbeat(s.node)
		}
		s.ready.Store(true)
		if s.authorIntent {
			e.hooks.Intent.Activate(s)
		}
		e.Wake()
		return nil
	}
	if strings.HasPrefix(m.Type, "session.") {
		if e.hooks.Browser == nil {
			return core.ErrInvalid
		}
		return e.handleBrowserMessage(ctx, s, m)
	}
	if !core.ValidID(m.RunID) || !core.ValidID(m.AttemptID) {
		return fmt.Errorf("%w: runId and attemptId must be UUIDs", core.ErrInvalid)
	}
	var err error
	switch m.Type {
	case "ack":
		err = e.store.Acknowledge(ctx, s.managerID, m.RunID, m.AttemptID)
	case "event":
		var event core.Event
		if json.Unmarshal(m.Payload, &event) != nil || event.EventID == "" || event.EventID == core.ArchiveProgressEventID || len(event.EventID) > 128 ||
			(event.Kind != "started" && event.Kind != "log") || len(event.Message) > 64*1024 {
			return fmt.Errorf("%w: invalid event", core.ErrInvalid)
		}
		err = e.store.AddEvent(ctx, s.managerID, m.RunID, m.AttemptID, event)
	case "result":
		err = e.store.Complete(ctx, s.managerID, m.RunID, m.AttemptID, m.Payload)
		if err == nil {
			endedRun = m.RunID
		}
	default:
		return fmt.Errorf("%w: unsupported manager message type", core.ErrInvalid)
	}
	if err == nil {
		e.Wake()
	}
	return err
}

func (e *Engine) Tick(ctx context.Context) error {
	if err := e.maintain(ctx); err != nil {
		return err
	}
	sessions := e.orderedNodeSessions()
	errs := make([]error, len(sessions))
	var workers sync.WaitGroup
	for i, s := range sessions {
		if s.ready.Load() {
			workers.Add(1)
			go func() {
				defer workers.Done()
				errs[i] = e.tickCurrentNode(ctx, s)
			}()
		}
	}
	workers.Wait()
	return errors.Join(errs...)
}

func (e *Engine) maintain(ctx context.Context) error {
	if e.hooks.Maintain != nil {
		return e.hooks.Maintain(ctx)
	}
	return nil
}

func (e *Engine) tickCurrentNode(ctx context.Context, s *Session) error {
	unlock := e.lockNode(s.managerID)
	defer unlock()
	if !s.ready.Load() || e.nodeSession(s.managerID) != s {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.service != nil {
		allowed, err := nodeSessionAuthorized(ctx, e.service.store.db, s, false)
		if err != nil {
			return err
		}
		if !allowed {
			e.invalidateNodeSession(s)
			return nil
		}
	}
	return e.tickNode(ctx, s)
}

func (e *Engine) tickNode(ctx context.Context, s *Session) error {
	if e.hooks.Browser != nil {
		if err := e.sendBrowserCloses(ctx, s); err != nil {
			return err
		}
	}
	assignments, err := e.store.AssignmentStates(ctx, s.managerID)
	if err != nil {
		return err
	}
	liveCommands := make(map[string]bool, len(assignments))
	for _, a := range assignments {
		if a.Status == "cancelling" {
			liveCommands["cancel:"+a.AttemptID] = true
			if !a.Acked {
				liveCommands["dispatch:"+a.AttemptID] = true
			}
		} else if a.Status == "dispatched" && !a.Acked {
			liveCommands["dispatch:"+a.AttemptID] = true
		}
	}
	for key := range s.sent {
		if !liveCommands[key] {
			delete(s.sent, key)
		}
	}
	for _, a := range assignments {
		switch {
		case a.Status == "cancelling":
			// A lost dispatch must not leave an unknown cancel permanently occupying a slot.
			if !a.Acked {
				if err := e.replayDispatch(ctx, s, a); err != nil {
					return err
				}
			}
			if err := e.SendDispatch(s, Dispatch{RunID: a.RunID, AttemptID: a.AttemptID}, "cancel"); err != nil {
				return err
			}
		case a.Status == "dispatched" && !a.Acked:
			if err := e.replayDispatch(ctx, s, a); err != nil {
				return err
			}
		}
	}
	for i := 0; i < s.capacity; i++ {
		a, err := e.store.Claim(ctx, s.managerID, s.capacity)
		if err != nil || a == nil {
			return err
		}
		if err := e.SendDispatch(s, *a, "dispatch"); err != nil {
			return err
		}
	}
	return nil
}

const dispatchRetryInterval = 5 * time.Second

func (e *Engine) replayDispatch(ctx context.Context, s *Session, state AssignmentState) error {
	if e.hooks.Now().Sub(s.sent["dispatch:"+state.AttemptID]) < dispatchRetryInterval {
		return nil
	}
	a, err := e.store.DispatchAssignment(ctx, s.managerID, state)
	if err != nil || a == nil {
		return err
	}
	return e.SendDispatch(s, *a, "dispatch")
}

func (e *Engine) SendDispatch(s *Session, a Dispatch, kind string) error {
	key := kind + ":" + a.AttemptID
	if e.hooks.Now().Sub(s.sent[key]) < dispatchRetryInterval {
		return nil
	}
	if kind == "dispatch" && ((a.CustomReport && !s.node.SupportsCustomReport()) || (a.Gateway && !s.node.GatewayAuthor) || (a.Managed && !s.node.ManagedAuthor)) {
		return nil
	}
	frame := a.Frame(kind, s.managerID)
	err := s.peer.Send(frame)
	if err != nil {
		// The committed attempt is preserved, including when the write outcome is unknown.
		s.ready.Store(false)
		if e.service != nil {
			e.service.connections.Delete(s.managerID)
		}
		_ = s.peer.Close()
		return err
	}
	s.sent[key] = e.hooks.Now()
	return nil
}

func (s *Session) ManagerID() string              { return s.managerID }
func (s *Session) Epoch() string                  { return s.node.Epoch }
func (s *Session) Send(frame core.Envelope) error { return s.peer.Send(frame) }

func (s *Session) sendBrowserHeartbeat(frame core.Envelope) error {
	if err := s.peer.Send(frame); err != nil {
		s.ready.Store(false)
		return err
	}
	return nil
}

func (s *Session) sendOrDisconnect(frame core.Envelope) error {
	if err := s.peer.Send(frame); err != nil {
		s.ready.Store(false)
		_ = s.peer.Close()
		return err
	}
	return nil
}

func (e *Engine) ReadyManager(id string) (string, string, bool) {
	s := e.nodeSession(id)
	if s == nil || !s.ready.Load() {
		return "", "", false
	}
	return s.managerID, s.node.Epoch, true
}

func (e *Engine) withReadyManager(id, epoch string, send func(func(core.Envelope) error) error) error {
	unlock := e.lockNode(id)
	defer unlock()
	s := e.nodeSession(id)
	if s == nil || !s.ready.Load() || s.managerID != id || s.node.Epoch != epoch {
		return core.ErrConflict
	}
	return send(s.sendOrDisconnect)
}

func (e *Engine) HandleIntentResult(s *Session, frame core.Envelope) error {
	if ValidateEnvelope(frame) != nil || frame.Type != "agent.intent_result" || frame.ManagerID != s.managerID || frame.RunID != "" || frame.AttemptID != "" || !s.authorIntent {
		return core.ErrInvalid
	}
	return e.hooks.Intent.Result(s, frame)
}
