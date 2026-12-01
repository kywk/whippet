package server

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
)

// Peer serializes writes from dispatch and independent admission checks.
type Peer interface {
	Send(Envelope) error
	Close() error
}

// A node lock guards updates to session state. Readiness is also checked by
// the scheduler and epoch lookups without taking that lock.
type Session struct {
	managerID    string
	tokenID      string
	revoked      bool
	liveEpoch    string
	capacity     int
	peer         Peer
	ready        atomic.Bool
	sent         map[string]time.Time
	siteAI       siteAIConnectionView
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
	intents managerIntentBroker
	store   Store
	log     *slog.Logger
	// mu guards the registry, live hub reference and browser call cache. Node
	// operations take their node lock before accessing this shared metadata.
	mu                sync.Mutex
	sessions          map[string]*Session
	nodeLocks         map[string]*nodeLock
	wake              chan struct{}
	liveHub           *LiveHub
	browserCalls      map[string]*browserCallFlight
	browserCacheBytes int
}

func NewEngine(store Store, log *slog.Logger) *Engine {
	return &Engine{store: store, log: log, wake: make(chan struct{}, 1), sessions: map[string]*Session{},
		nodeLocks: map[string]*nodeLock{}, browserCalls: map[string]*browserCallFlight{}}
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
	if p, ok := e.store.(*Postgres); ok {
		workers.Add(1)
		go func() {
			defer workers.Done()
			e.runPlanRecovery(ctx, p)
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
			err := e.sendLiveCommand(commandCtx, command)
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
	return e.AttachSiteAI(ctx, managerID, capacity, peer, nil, false)
}

func (e *Engine) AttachSiteAI(ctx context.Context, managerID string, capacity int, peer Peer, caps *SiteAIManagerCapabilities, secure bool) (*Session, error) {
	return e.AttachManager(ctx, managerID, capacity, peer, caps, secure, false)
}

func (e *Engine) AttachManager(ctx context.Context, managerID string, capacity int, peer Peer, caps *SiteAIManagerCapabilities, secure, authorIntent bool) (*Session, error) {
	return e.attachNode(ctx, nodePrincipal{Legacy: true}, managerID, peer, ManagerHello{Capacity: capacity, AuthorIntent: authorIntent}, caps, secure, nil)
}

func (e *Engine) AttachAuthenticatedManager(ctx context.Context, managerID string, peer Peer, hello ManagerHello, caps *SiteAIManagerCapabilities, secure bool, operations []string) (*Session, error) {
	principal := nodeFromContext(ctx)
	if _, ok := e.store.(*Postgres); !ok && principal.ID == "" && principal.TokenID == "" {
		principal.Legacy = true
	}
	return e.attachNode(ctx, principal, managerID, peer, hello, caps, secure, operations)
}

func (e *Engine) attachNode(ctx context.Context, principal nodePrincipal, managerID string, peer Peer, hello ManagerHello, caps *SiteAIManagerCapabilities, secure bool, operations []string) (*Session, error) {
	capacity := hello.Capacity
	if len(managerID) == 0 || len(managerID) > 128 || capacity < 1 || capacity > 64 {
		return nil, fmt.Errorf("%w: hello requires managerId and positive capacity", ErrInvalid)
	}
	if len(operations) != 0 && (caps == nil || !secure) {
		return nil, errTeamNodeForbidden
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
	if p, ok := e.store.(*Postgres); ok {
		err = p.registerNode(ctx, principal, managerID, capacity)
	} else {
		err = e.store.RegisterManager(ctx, managerID, capacity)
	}
	if err != nil {
		if len(operations) != 0 && errors.Is(err, ErrConflict) {
			return nil, errTeamNodeForbidden
		}
		return nil, err
	}
	if previous = e.nodeSession(managerID); previous != nil {
		e.invalidateNodeSession(previous, errTeamNodeStale)
	}
	conn, err := newSiteAIConnection(managerID, caps, secure)
	if err != nil {
		return nil, err
	}
	conn.Legacy, conn.TeamOperations = principal.Legacy, operations
	conn.GatewayAuthor = secure && hello.GatewayAuthor
	conn.CustomReportSchemaVersion = hello.CustomReportSchemaVersion
	for _, operation := range operations {
		conn.TeamProbe = conn.TeamProbe || operation == "supervisor_probe"
	}
	if p, ok := e.store.(*Postgres); ok {
		if previous == nil {
			p.nodeConnections.Delete(managerID)
		}
		if err := p.reconcileSiteAIProvisions(ctx, managerID, conn.Epoch); err != nil {
			return nil, err
		}
		if err := cancelTeamProbes(ctx, p.DB, "verification_required", `node_id=$2 AND node_epoch<>$3`, managerID, conn.Epoch); err != nil {
			return nil, err
		}
		if err := p.MarkBrowserLeaseReclaimPending(ctx, managerID); err != nil {
			return nil, err
		}
		e.failBrowserCalls(managerID, "unknown_result")
	}
	// Even a fresh DB must reconcile the Manager's active journal before dispatch.
	s := &Session{authorIntent: hello.AuthorIntent, managerID: managerID, tokenID: principal.TokenID, liveEpoch: conn.Epoch, capacity: capacity,
		peer: peer, sent: map[string]time.Time{}, siteAI: conn, done: make(chan struct{}), dispatch: make(chan struct{}, 1), liveCommands: make(chan LiveCommand, 32)}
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
		e.intents.clear(s)
		if p, ok := e.store.(*Postgres); ok {
			p.nodeConnections.Delete(s.managerID)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = p.MarkBrowserLeaseReclaimPending(ctx, s.managerID)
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

func (e *Engine) disconnectNode(id, token string) {
	unlock := e.lockNode(id)
	defer unlock()
	s := e.nodeSession(id)
	if s != nil && s.tokenID == token && !s.revoked {
		e.invalidateNodeSession(s, errTeamNodeForbidden)
	}
}

// The caller holds the node lock and s is still the registered session.
func (e *Engine) invalidateNodeSession(s *Session, reason error) {
	s.ready.Store(false)
	s.revoked = true
	if p, ok := e.store.(*Postgres); ok {
		p.nodeConnections.Delete(s.managerID)
	}
	e.intents.clear(s)
	if policy, ok := s.peer.(interface{ ClosePolicy(string) }); ok && len(s.siteAI.TeamOperations) != 0 {
		policy.ClosePolicy(TeamManagerCloseReason(reason))
	}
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
			if s.siteAI.Legacy {
				return s
			}
			if fallback == nil {
				fallback = s
			}
		}
	}
	return fallback
}

func ValidateEnvelope(m Envelope) error {
	if m.ProtocolVersion != 1 || m.MessageID == "" || len(m.MessageID) > 128 || m.ManagerID == "" || len(m.ManagerID) > 128 {
		return fmt.Errorf("%w: invalid protocolVersion, messageId or managerId", ErrInvalid)
	}
	return nil
}

func (e *Engine) Handle(ctx context.Context, s *Session, m Envelope) error {
	if m.Type == "agent.intent_result" {
		return e.HandleIntentResult(s, m)
	}
	if err := ValidateEnvelope(m); err != nil {
		return err
	}
	unlock := e.lockNode(s.managerID)
	endedRun := ""
	var affectedRuns []string
	postgres, _ := e.store.(*Postgres)
	defer func() {
		unlock()
		if endedRun != "" {
			e.endLiveRun(endedRun)
		}
		if postgres != nil {
			if endedRun != "" {
				affectedRuns = append(affectedRuns, endedRun)
			}
			if len(affectedRuns) != 0 {
				// Reclaimed slots and results are already durable when Plan work starts.
				if err := postgres.progressPlanWork(ctx, affectedRuns, nil); err != nil && ctx.Err() == nil {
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
		if len(s.siteAI.TeamOperations) != 0 {
			if stale {
				return errTeamNodeStale
			}
			return errTeamNodeForbidden
		}
		return ErrConflict
	}
	if postgres != nil {
		allowed, err := nodeSessionAuthorized(ctx, postgres.DB, s, false)
		if err != nil {
			return err
		}
		if !allowed {
			return errTeamNodeForbidden
		}
	}
	if m.Type == "heartbeat" {
		var payload struct {
			Active   *[]ActiveAttempt `json:"active"`
			Admin    json.RawMessage  `json:"admin"`
			Team     json.RawMessage  `json:"team"`
			Sessions []struct {
				SessionID string `json:"sessionId"`
				LeaseID   string `json:"leaseId"`
				State     string `json:"state"`
			} `json:"sessions"`
		}
		decode := json.Unmarshal
		if len(s.siteAI.TeamOperations) != 0 {
			decode = decodeSiteAIJSON
		}
		if err := decode(m.Payload, &payload); err != nil || payload.Active == nil {
			return fmt.Errorf("%w: heartbeat requires active array", ErrInvalid)
		}
		var admin siteAIManagerHeartbeat
		var inventory teamNodeInventory
		var teamReconciled bool
		if s.siteAI.Capabilities != nil {
			var err error
			admin, err = parseSiteAIManagerHeartbeat(payload.Admin, s.capacity)
			if err != nil {
				return err
			}
		} else if len(payload.Admin) != 0 {
			return ErrInvalid
		}
		if len(s.siteAI.TeamOperations) != 0 {
			var err error
			inventory, err = parseTeamManagerHeartbeat(payload.Team, s.capacity)
			if err != nil {
				return err
			}
		} else if len(payload.Team) != 0 {
			return ErrInvalid
		}
		known, err := e.store.AssignmentStates(ctx, s.managerID)
		if err != nil {
			return err
		}
		index := make(map[ActiveAttempt]assignmentState, len(known))
		for _, a := range known {
			index[a.ActiveAttempt] = a
		}
		seen := map[ActiveAttempt]bool{}
		for _, a := range *payload.Active {
			if _, exists := index[a]; !exists || seen[a] {
				s.ready.Store(false)
				return fmt.Errorf("%w: unknown or repeated active attempt; dispatch paused", ErrConflict)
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
		if postgres != nil {
			affectedRuns, err = postgres.releaseSlots(ctx, s.managerID, *payload.Active)
		} else {
			err = e.store.ReleaseSlots(ctx, s.managerID, *payload.Active)
		}
		if err != nil {
			return err
		}
		reportedOccupancy := 0
		for _, active := range *payload.Active {
			if !index[active].Managed {
				reportedOccupancy++
			}
		}
		if p, ok := e.store.(*Postgres); ok {
			provisionCount, err := p.checkSiteAIProvisionHeartbeat(ctx, s, admin.ActiveProvisionIDs)
			if err != nil {
				return err
			}
			reportedOccupancy += provisionCount
			if len(s.siteAI.TeamOperations) != 0 {
				var probeCount int
				probeCount, teamReconciled, err = p.checkTeamProbeInventory(ctx, s.siteAI, inventory.ActiveProbeIDs)
				if err != nil {
					return err
				}
				workers, complete, err := p.checkTeamWorkerInventory(ctx, s, inventory.Workers)
				if err != nil {
					return err
				}
				s.siteAI.TeamWorkers = workers
				teamReconciled = teamReconciled && complete
				if s.siteAI.supportsTeamWorkers() {
					clean, err := p.teamAttemptCleanupReconciled(ctx, s.managerID)
					if err != nil {
						return err
					}
					teamReconciled = teamReconciled && clean
					for key, assignment := range index {
						if assignment.Managed && (assignment.Status == "cancelling" ||
							(assignment.Acked && !seen[key] && !Terminal(assignment.Status))) {
							teamReconciled = false
						}
					}
				}
				reportedOccupancy += probeCount + len(workers)
			}
			reportedLeases := make(map[string]bool, len(payload.Sessions))
			for _, reported := range payload.Sessions {
				if !ValidID(reported.SessionID) || !ValidID(reported.LeaseID) ||
					(reported.State != "starting" && reported.State != "ready" && reported.State != "closing" && reported.State != "reclaim_pending") {
					return ErrInvalid
				}
				lease, err := p.BrowserLeaseBySession(ctx, reported.SessionID)
				if err == nil && lease.LeaseID == reported.LeaseID && lease.ManagerID == s.managerID && !lease.Reclaimed && !reportedLeases[reported.SessionID] {
					reportedLeases[reported.SessionID] = true
					reportedOccupancy++
				}
				if err != nil || lease.LeaseID != reported.LeaseID || lease.ManagerID != s.managerID || lease.Reclaimed || lease.ManagerEpoch != s.liveEpoch || lease.State == "closing" || lease.State == "reclaim_pending" {
					if err := s.peer.Send(NewEnvelope("session.close", s.managerID, "", "", map[string]string{"sessionId": reported.SessionID, "leaseId": reported.LeaseID})); err != nil {
						s.ready.Store(false)
						return err
					}
				}
			}
			if _, err := p.DB.ExecContext(ctx, `UPDATE managers SET last_heartbeat_at=now() WHERE id=$1`, s.managerID); err != nil {
				return err
			}
		}
		s.siteAI.TeamReconciled = teamReconciled
		if err := s.peer.Send(NewEnvelope("heartbeat_ack", s.managerID, "", "", s.siteAI.acknowledgement())); err != nil {
			s.ready.Store(false)
			_ = s.peer.Close()
			return err
		}
		s.siteAI.LastHeartbeat, s.siteAI.FreeSlots = time.Now().UTC(), admin.FreeSlots
		s.siteAI.ReportedOccupancy = reportedOccupancy
		if p, ok := e.store.(*Postgres); ok {
			view := s.siteAI
			p.nodeConnections.Store(s.managerID, view)
		}
		s.ready.Store(true)
		if s.authorIntent {
			e.intents.activate(s)
		}
		e.Wake()
		return nil
	}
	if m.Type == "team.worker_state" {
		p, ok := e.store.(*Postgres)
		var report teamWorkerStateReport
		if !ok || !s.ready.Load() || m.RunID != "" || m.AttemptID != "" || decodeSiteAIJSON(m.Payload, &report) != nil ||
			!teamFrameHasFields(m.Payload, "workerId", "launchId", "state", "code", "reclaimed") {
			return ErrInvalid
		}
		if err := p.finishTeamWorkerLaunch(ctx, s, report); err != nil {
			return err
		}
		e.Wake()
		return nil
	}
	if m.Type == "team.supervisor_probe_result" {
		p, ok := e.store.(*Postgres)
		var report teamManagedProbeResult
		if !ok || !s.siteAI.TeamProbe || !s.ready.Load() || m.RunID != "" || m.AttemptID != "" ||
			decodeSiteAIJSON(m.Payload, &report) != nil || !teamFrameHasFields(m.Payload, "probeId", "status", "code", "reclaimed") {
			return ErrInvalid
		}
		if err := p.finishManagedTeamProbe(ctx, s.siteAI, report); err != nil {
			return err
		}
		e.Wake()
		return nil
	}
	if m.Type == "agent.provision_result" {
		p, ok := e.store.(*Postgres)
		var report siteAIProvisionResult
		if !ok || s.siteAI.Nonce == "" || !s.ready.Load() || m.RunID != "" || m.AttemptID != "" || decodeSiteAIJSON(m.Payload, &report) != nil {
			return ErrInvalid
		}
		if err := p.finishSiteAIProvision(ctx, s.siteAI, report); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		e.Wake()
		return nil
	}
	if strings.HasPrefix(m.Type, "session.") {
		return e.handleBrowserMessage(ctx, s, m)
	}
	if !ValidID(m.RunID) || !ValidID(m.AttemptID) {
		return fmt.Errorf("%w: runId and attemptId must be UUIDs", ErrInvalid)
	}
	var err error
	switch m.Type {
	case "ack":
		err = e.store.Acknowledge(ctx, s.managerID, m.RunID, m.AttemptID)
	case "event":
		var event Event
		if json.Unmarshal(m.Payload, &event) != nil || event.EventID == "" || event.EventID == archiveProgressEventID || len(event.EventID) > 128 ||
			(event.Kind != "started" && event.Kind != "log") || len(event.Message) > 64*1024 {
			return fmt.Errorf("%w: invalid event", ErrInvalid)
		}
		err = e.store.AddEvent(ctx, s.managerID, m.RunID, m.AttemptID, event)
	case "result":
		var result Result
		if json.Unmarshal(m.Payload, &result) != nil || !result.Valid() || len(result.Error) > 64*1024 {
			return fmt.Errorf("%w: invalid result", ErrInvalid)
		}
		_, allowedLoginFields := workspaceJSONFields(m.Payload, "status", "loginVerification")
		result.loginShapeInvalid = !allowedLoginFields || strictJSONNoDuplicates(m.Payload) != nil
		err = e.store.Complete(ctx, s.managerID, m.RunID, m.AttemptID, result)
		if err == nil {
			endedRun = m.RunID
		}
	case "team.attempt_reconciled":
		p, ok := e.store.(*Postgres)
		if !ok || !s.ready.Load() || !s.siteAI.supportsTeamWorkers() {
			return errTeamNodeForbidden
		}
		var report teamAttemptReconciliation
		if decodeSiteAIJSON(m.Payload, &report) != nil || !teamFrameHasFields(m.Payload, "state", "reclaimed") {
			return ErrInvalid
		}
		err = p.reconcileManagedTeamAttempt(ctx, s.managerID, m.RunID, m.AttemptID, report)
		if err == nil {
			endedRun = m.RunID
		}
	default:
		return fmt.Errorf("%w: unsupported manager message type", ErrInvalid)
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
	if p, ok := e.store.(*Postgres); ok {
		if err := p.ExpireBrowserLeases(ctx); err != nil {
			return err
		}
		if err := p.ExpireExternalClaims(ctx); err != nil {
			return err
		}
		if err := p.expireSiteAIProvisions(ctx); err != nil {
			return err
		}
		if err := p.expireTeamProbes(ctx); err != nil {
			return err
		}
		if err := p.sweepTeamDispatch(ctx); err != nil {
			return err
		}
		if err := p.finalizeSiteAIManager(ctx); err != nil {
			return err
		}
		if err := p.finalizeWorkspaceArchives(ctx); err != nil {
			return err
		}
	}
	if finisher, ok := e.store.(interface{ FinalizeDiscardingSessions(context.Context) error }); ok {
		if err := finisher.FinalizeDiscardingSessions(ctx); err != nil {
			return err
		}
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
	if p, ok := e.store.(*Postgres); ok {
		allowed, err := nodeSessionAuthorized(ctx, p.DB, s, false)
		if err != nil {
			return err
		}
		if !allowed {
			e.invalidateNodeSession(s, errTeamNodeForbidden)
			return nil
		}
	}
	return e.tickNode(ctx, s)
}

func (e *Engine) tickNode(ctx context.Context, s *Session) error {
	if err := e.sendBrowserCloses(ctx, s); err != nil {
		return err
	}
	assignments, err := e.store.AssignmentStates(ctx, s.managerID)
	if err != nil {
		return err
	}
	liveCommands := make(map[string]bool, len(assignments))
	for _, a := range assignments {
		if a.Status == "cancelling" {
			liveCommands["cancel:"+a.AttemptID] = true
			if !a.Managed && !a.Acked {
				liveCommands["dispatch:"+a.AttemptID] = true
			}
		} else if a.Status == "dispatched" && !a.Acked {
			liveCommands["dispatch:"+a.AttemptID] = true
		}
	}
	if p, ok := e.store.(*Postgres); ok {
		if err := p.sendSiteAIProvisions(ctx, s, liveCommands); err != nil {
			return err
		}
		if err := p.sendTeamProbes(ctx, s, liveCommands); err != nil {
			return err
		}
		if err := p.sendTeamWorkers(ctx, s, liveCommands); err != nil {
			return err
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
			if !a.Managed && !a.Acked {
				if err := e.replayDispatch(ctx, s, a); err != nil {
					return err
				}
			}
			if !a.Managed || s.siteAI.supportsTeamWorkers() {
				if err := e.send(ctx, s, Assignment{Run: Run{ID: a.RunID}, AttemptID: a.AttemptID}, "cancel"); err != nil {
					return err
				}
			}
		case a.Status == "dispatched" && !a.Acked:
			if err := e.replayDispatch(ctx, s, a); err != nil {
				return err
			}
		}
	}
	// Claim accounts for outstanding legacy and Team reservations in the shared pool.
	for i := 0; i < s.capacity; i++ {
		a, err := e.store.Claim(ctx, s.managerID, s.capacity)
		if err != nil || a == nil {
			return err
		}
		if err := e.send(ctx, s, *a, "dispatch"); err != nil {
			return err
		}
	}
	return nil
}

const dispatchRetryInterval = 5 * time.Second

func (e *Engine) replayDispatch(ctx context.Context, s *Session, state assignmentState) error {
	if time.Since(s.sent["dispatch:"+state.AttemptID]) < dispatchRetryInterval ||
		(state.Managed && (!s.siteAI.supportsTeamWorkers() || !s.siteAI.TeamReconciled)) {
		return nil
	}
	a, err := e.store.DispatchAssignment(ctx, s.managerID, state)
	if err != nil || a == nil {
		return err
	}
	if state.Status == "cancelling" {
		if policy, ok := e.store.(interface{ CanDispatch(Assignment) bool }); ok && !policy.CanDispatch(*a) {
			return nil
		}
	}
	return e.send(ctx, s, *a, "dispatch")
}

func (e *Engine) send(ctx context.Context, s *Session, a Assignment, kind string) error {
	key := kind + ":" + a.AttemptID
	if time.Since(s.sent[key]) < dispatchRetryInterval {
		return nil
	}
	if a.Team != nil && !s.siteAI.supportsTeamWorkers() {
		return nil
	}
	var payload any = struct{}{}
	if kind == "dispatch" {
		if a.CustomReport != nil && !s.siteAI.supportsCustomReport() {
			return nil
		}
		if a.Gateway && !s.siteAI.GatewayAuthor {
			return nil
		}
		if a.Team != nil && (!s.siteAI.TeamReconciled || s.siteAI.TeamWorkers[a.Team.WorkerID].State != "ready") {
			return nil
		}
		if a.modelCredential != nil && (a.Author == nil || a.Author.Runtime == nil || !s.siteAI.supports(a.Author.Runtime.Engine)) {
			return nil
		}
		taskKind := "run"
		if a.Kind == "author" || a.Kind == workspaceLoginVerificationKind {
			taskKind = a.Kind
		}
		var versionID *string
		var revision *int
		if a.CustomReport != nil {
			versionID, revision = a.VersionID, a.DraftRevision
		}
		payload = struct {
			Gateway           bool                   `json:"agentGateway,omitempty"`
			ScriptOrigin      string                 `json:"scriptOrigin"`
			WorkspaceID       string                 `json:"workspaceId"`
			TestID            *string                `json:"testId"`
			WorkspaceContext  *WorkspaceContext      `json:"workspaceContext,omitempty"`
			Kind              string                 `json:"kind"`
			Script            string                 `json:"script"`
			Files             []RunFile              `json:"files,omitempty"`
			ModuleABI         *ModuleABI             `json:"moduleAbi,omitempty"`
			Retest            *retestTarget          `json:"retest,omitempty"`
			TimeoutMS         int                    `json:"timeoutMs"`
			Author            *AuthorInput           `json:"author,omitempty"`
			WorkspaceSettings *WorkspaceSettings     `json:"workspaceSettings,omitempty"`
			ModelCredential   *siteAIModelCredential `json:"modelCredential,omitempty"`
			LoginVerification *LoginVerification     `json:"loginVerification,omitempty"`
			Team              *TeamAssignment        `json:"team,omitempty"`
			CustomReport      *customReportSettings  `json:"customReport,omitempty"`
			VersionID         *string                `json:"versionId,omitempty"`
			Revision          *int                   `json:"revision,omitempty"`
		}{a.Gateway, effectiveScriptOrigin(a.ScriptOrigin), a.WorkspaceID, a.TestID, a.WorkspaceContext, taskKind, a.Script, a.Files, a.ModuleABI, a.Retest, a.TimeoutMS, a.Author, a.WorkspaceSettings, a.modelCredential, a.LoginVerification, a.Team, a.CustomReport, versionID, revision}
	}
	frame := NewEnvelope(kind, s.managerID, a.ID, a.AttemptID, payload)
	var err error
	if p, ok := e.store.(*Postgres); ok && a.Team != nil && kind == "dispatch" {
		var sent bool
		sent, err = p.sendCurrentTeamDispatch(ctx, s, a, frame)
		if err == nil && !sent {
			return nil
		}
	} else {
		err = s.peer.Send(frame)
	}
	if err != nil {
		// The committed attempt is preserved, including when the write outcome is unknown.
		if errors.Is(err, errTeamNodeForbidden) {
			e.invalidateNodeSession(s, errTeamNodeForbidden)
			return err
		}
		s.ready.Store(false)
		if p, ok := e.store.(*Postgres); ok {
			p.nodeConnections.Delete(s.managerID)
		}
		_ = s.peer.Close()
		return err
	}
	s.sent[key] = time.Now()
	return nil
}
