package manager

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

const heartbeatInterval = 10 * time.Second
const connectionReadTimeout = 35 * time.Second

type Manager struct {
	cfg                        Config
	intent                     *managerIntentProvider
	docker                     containerRuntime
	http                       *http.Client
	tlsConfig                  *tls.Config
	lock                       *os.File
	mu                         sync.Mutex // records and admission
	records                    map[string]record
	attemptSlots               slotIndex
	provisions                 map[string]provisionRecord
	provisionSlots             slotIndex
	provisionControls          map[string]context.CancelFunc
	provisionRuntime           provisionRuntime
	workers                    map[string]teamWorkerRecord
	workerSlots                slotIndex
	workerLaunches             map[string]string
	workerAttempts             map[string]string
	workerOperations           map[string]context.CancelFunc
	workerRuntime              teamWorkerRuntime
	controls                   map[string]context.CancelFunc // stops execution and any team artifact uploads
	sessions                   map[string]sessionRecord
	sessionSlots               slotIndex
	sessionControls            map[string]context.CancelFunc
	sessionsRuntime            sessionRuntime
	sessionWorking             map[string]*sessionWorkingState
	sessionIdleTimeout         time.Duration
	sessionCallTimeoutOverride time.Duration
	wg                         sync.WaitGroup
	connMu                     sync.Mutex // serializes writes and connection replacement
	conn                       *websocket.Conn
	keySession                 *modelKeySession // guarded by connMu
	team                       teamConnection   // guarded by connMu
	admin                      *adminCapabilities
	customReportSchemaVersion  int
	events                     chan Envelope
	heartbeatWake              chan struct{} // coalesces reclamation reports between periodic heartbeats
	liveMu                     sync.Mutex
	diagnosticsMu              sync.Mutex
	transport                  *managerTransportDiagnostic
	live                       map[string]*liveSession
	secrets                    map[string][]string // attempt-local memory only, never journaled
}

func New(cfg Config) (*Manager, error) {
	if cfg.MaxWorkers < 1 || cfg.MaxWorkers > 64 {
		return nil, errors.New("MAX_WORKERS must be between 1 and 64")
	}
	if cfg.TeamNode && (!strings.HasPrefix(cfg.ServerURL, "https://") || !teamNodeID.MatchString(cfg.ManagerID)) {
		return nil, errors.New("WHIPPET_TEAM_NODE requires HTTPS and a valid node ID")
	}
	if cfg.GatewayAuthor && !strings.HasPrefix(cfg.ServerURL, "https://") {
		return nil, errors.New("WHIPPET_AGENT_GATEWAY_AUTHOR requires HTTPS SERVER_URL")
	}
	tlsConfig, err := serverTLSConfig(cfg)
	if err != nil {
		return nil, err
	}
	lock, err := lockWorkDir(cfg)
	if err != nil {
		return nil, err
	}
	records, err := loadRecords(cfg.WorkDir)
	if err != nil {
		lock.Close()
		return nil, err
	}
	sessions, err := loadSessionRecords(cfg.WorkDir)
	if err != nil {
		lock.Close()
		return nil, err
	}
	provisions, err := loadProvisions(cfg.WorkDir)
	if err != nil {
		lock.Close()
		return nil, err
	}
	workers, err := loadTeamWorkers(cfg.WorkDir)
	if err != nil {
		lock.Close()
		return nil, err
	}
	m := &Manager{
		cfg: cfg, intent: loadIntentProvider(), http: newHTTPClientWithTLS(tlsConfig), tlsConfig: tlsConfig, lock: lock,
		records: records, controls: make(map[string]context.CancelFunc),
		provisions: provisions, provisionControls: make(map[string]context.CancelFunc),
		workers: workers, workerSlots: make(slotIndex), workerLaunches: make(map[string]string), workerAttempts: make(map[string]string),
		workerOperations: make(map[string]context.CancelFunc),
		sessions:         sessions, sessionControls: make(map[string]context.CancelFunc),
		sessionWorking: make(map[string]*sessionWorkingState), sessionIdleTimeout: 10 * time.Minute,
		events: make(chan Envelope, 64), heartbeatWake: make(chan struct{}, 1), secrets: make(map[string][]string),
	}
	for id, r := range workers {
		if m.workerLaunches[r.LaunchID] != "" {
			lock.Close()
			return nil, errTeamWorker
		}
		m.workerLaunches[r.LaunchID] = id
		m.workerSlots.update(id, !r.Reclaimed)
	}
	m.attemptSlots = make(slotIndex)
	for id, r := range records {
		if r.Team != nil && r.Phase != "complete" {
			worker, exists := workers[r.Team.WorkerID]
			if !exists || worker.LaunchID != r.Team.LaunchID || (worker.State != "ready" && worker.State != "stopping") ||
				worker.WorkspaceID != r.Team.WorkspaceID || m.workerAttempts[r.Team.WorkerID] != "" {
				lock.Close()
				return nil, errTeamWorker
			}
			m.workerAttempts[r.Team.WorkerID] = id
		}
		m.attemptSlots.update(id, r.holdsSlot())
	}
	m.sessionSlots = make(slotIndex)
	for id, r := range sessions {
		m.sessionSlots.update(id, !r.Reclaimed)
	}
	m.provisionSlots = make(slotIndex)
	for id, r := range provisions {
		m.provisionSlots.update(id, r.holdsSlot())
	}
	if m109Enabled() {
		m.transport = newManagerTransportDiagnostic(cfg.WorkDir)
	}
	docker := dockerCLI{cfg: cfg, client: m.http, remember: m.rememberCredentials, resolveModelKey: m.resolveModelKey,
		rememberModelKey: func(r record, key string) error { return m.rememberAttemptSecrets(r, key) }}
	m.docker, m.provisionRuntime, m.workerRuntime = docker, docker, docker
	sessionRuntime := newDockerSessionRuntime(cfg)
	sessionRuntime.client = m.http
	sessionRuntime.credential = m.handleSessionCredential
	m.sessionsRuntime = sessionRuntime
	return m, nil
}

func (m *Manager) Close() error {
	m.setConn(nil)
	return m.lock.Close()
}

func (m *Manager) recoverAttempts(ctx context.Context) {
	// Recovery cleans up/resumes collection only, never executes the script.
	for _, r := range m.snapshot() {
		if r.Phase != "complete" {
			m.startAttempt(ctx, r, nil)
		}
	}
}

func (m *Manager) configureWorkerCapabilities(ctx context.Context) {
	docker, ok := m.docker.(dockerCLI)
	if !ok {
		return
	}
	revision, labels := inspectWorkerImage(ctx, docker.cfg.WorkerImage)
	if strings.HasPrefix(m.cfg.ServerURL, "https://") {
		m.admin = parseAdminCapabilities(labels["org.whippet.worker.admin"], revision)
	}
	if labels[workerCustomReportLabel] == "1" {
		m.customReportSchemaVersion = customReportSchemaVersion
	}
	if m.admin == nil && m.customReportSchemaVersion == 0 {
		return
	}
	// A moved tag cannot substitute an image after its capabilities are advertised.
	docker.cfg.WorkerImage = "sha256:" + revision
	m.docker, m.provisionRuntime, m.workerRuntime = docker, docker, docker
	if runtime, ok := m.sessionsRuntime.(*dockerSessionRuntime); ok {
		runtime.cfg.WorkerImage = docker.cfg.WorkerImage
	}
}

func (m *Manager) Run(ctx context.Context) error {
	m.configureWorkerCapabilities(ctx)
	if m.cfg.TeamNode && m.admin == nil {
		return errors.New("WHIPPET_TEAM_NODE requires a local Worker image with v14 capabilities")
	}
	m.recoverAttempts(ctx)
	m.recoverSessions(ctx)
	m.recoverProvisions(ctx)
	m.recoverTeamWorkerLaunches(ctx)
	eventsDone := make(chan struct{})
	go func() {
		defer close(eventsDone)
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-m.events:
				_ = m.send(event) // logs are best effort; results live in the journal.
			}
		}
	}()
	backoff := time.Second
	for ctx.Err() == nil {
		err := m.session(ctx)
		if ctx.Err() != nil {
			break
		}
		slog.Warn("Manager WS disconnected; active Worker continues", "error", err, "retryIn", backoff)
		if !pause(ctx, backoff+time.Duration(rand.IntN(500))*time.Millisecond) {
			break
		}
		backoff = min(backoff*2, 15*time.Second)
	}
	m.setConn(nil)
	m.wg.Wait() // Each Worker attempts forced cleanup even during shutdown.
	<-eventsDone
	return nil
}

func (m *Manager) session(ctx context.Context) error {
	if err := m.checkReadyTeamWorkers(ctx); err != nil {
		return err
	}
	if m.admin != nil {
		m.mu.Lock()
		awaitingRecovery := len(m.provisionSlots) > m.cfg.MaxWorkers || m.cfg.TeamNode && len(m.workerSlots) > m.cfg.MaxWorkers
		m.mu.Unlock()
		if awaitingRecovery {
			return errors.New("waiting for resource recovery after capacity reduction")
		}
	}
	connectionAttempt := m.transport.connection("DIAL_START")
	wsURL := "ws" + strings.TrimPrefix(m.cfg.ServerURL, "http") + "/api/manager/connect"
	cfg, err := websocket.NewConfig(wsURL, m.cfg.ServerURL)
	if err != nil {
		m.transport.connection("DIAL_FAILED", connectionAttempt)
		return err
	}
	cfg.TlsConfig = m.tlsConfig
	cfg.Header.Set("Authorization", "Bearer "+m.cfg.Token)
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, err := cfg.DialContext(dialCtx)
	cancel()
	if err != nil {
		m.transport.connection("DIAL_FAILED", connectionAttempt)
		return err
	}
	defer m.transport.connection("DISCONNECTED", connectionAttempt)
	// JSON escapes can expand each script byte to six bytes.
	conn.MaxPayloadBytes = maxWorkerInputBytes
	// Register and start reconciliation before publishing the connection for
	// concurrent Worker events and results.
	if err := writeManagerEnvelope(conn, m.hello()); err != nil {
		conn.Close()
		return err
	}
	m.transport.connection("HELLO_SENT", connectionAttempt)
	if err := writeManagerEnvelope(conn, m.heartbeatMessage()); err != nil {
		conn.Close()
		return err
	}
	m.transport.connection("HEARTBEAT_SENT", connectionAttempt)
	m.setConn(conn)
	defer m.setConn(nil)
	connectionCtx, cancelConnection := context.WithCancel(ctx)
	intentSlots := make(chan struct{}, m.cfg.MaxWorkers)
	defer cancelConnection()
	// v1 has no result receipt ACK. Stable terminal message IDs allow safe replay.
	m.transport.connection("REPLAY_START", connectionAttempt)
	for _, r := range m.snapshot() {
		if r.Phase == "complete" && r.Team == nil {
			if err := m.sendResultWithReplay(r, true); err != nil {
				return err
			}
		}
	}
	m.transport.connection("READ_LOOP", connectionAttempt)
	slog.Info("Manager connected", "managerId", m.cfg.ManagerID, "capacity", m.cfg.MaxWorkers)
	done := make(chan struct{})
	heartbeatDone := make(chan struct{})
	defer func() {
		cancelConnection()
		close(done)
		<-heartbeatDone // The old sender must finish before a reconnect publishes its connection.
	}()
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				conn.Close()
				return
			case <-ticker.C:
			case <-m.heartbeatWake:
			}
			if err := m.send(m.heartbeatMessage()); err != nil {
				conn.Close()
				return
			}
			m.transport.connection("HEARTBEAT_SENT", connectionAttempt)
		}
	}()
	for {
		var env Envelope
		if err := conn.SetReadDeadline(time.Now().Add(connectionReadTimeout)); err != nil {
			return err
		}
		if err := websocket.JSON.Receive(conn, &env); err != nil {
			return err
		}
		if env.ProtocolVersion != 1 || env.ManagerID != m.cfg.ManagerID {
			return errors.New("invalid Server envelope")
		}
		switch env.Type {
		case "heartbeat_ack":
			first := m.currentKeySession() == nil
			priorTeam, _ := m.teamKeySession()
			if err := m.acceptAdminAck(connectionCtx, conn, env.Payload); err != nil {
				return err
			}
			if first && m.currentKeySession() != nil {
				if err := m.replayProvisionResults(false); err != nil {
					return err
				}
			}
			if team, _ := m.teamKeySession(); priorTeam == nil && team != nil {
				if err := m.replayProvisionResults(true); err != nil {
					return err
				}
				if m.cfg.TeamNode {
					if err := m.replayTeamWorkers(); err != nil {
						return err
					}
					for _, r := range m.snapshot() {
						if r.Phase == "complete" && r.Team != nil {
							if err := m.sendResultWithReplay(r, true); err != nil {
								return err
							}
						}
					}
				}
			}
		case "agent.intent":
			m.handleIntent(connectionCtx, conn, intentSlots, env)
		case "agent.provision":
			if err := m.acceptProvision(ctx, connectionCtx, env); err != nil {
				slog.Warn("agent provision rejected")
			}
		case "agent.provision_cancel":
			if err := m.cancelProvision(ctx, env); err != nil {
				slog.Warn("agent provision cancellation rejected")
			}
		case supervisorProbeFrame:
			if err := m.acceptSupervisorProbe(ctx, connectionCtx, env); err != nil {
				slog.Warn("supervisor probe rejected")
			}
		case supervisorCancelFrame:
			if err := m.cancelSupervisorProbe(ctx, env); err != nil {
				slog.Warn("supervisor probe cancellation rejected")
			}
		case teamWorkerStartFrame:
			if err := m.acceptTeamWorkerStart(ctx, env); err != nil {
				slog.Warn("team Worker start rejected")
			}
		case teamWorkerStopFrame:
			if err := m.acceptTeamWorkerStop(ctx, env); err != nil {
				slog.Warn("team Worker stop rejected")
			}
		case "dispatch":
			if err := m.accept(ctx, env); err != nil {
				slog.Warn("dispatch not acknowledged", "runId", env.RunID, "error", err)
			}
		case "cancel":
			if err := m.cancelAttempt(ctx, env); err != nil {
				slog.Warn("cancel not accepted", "runId", env.RunID, "error", err)
			}
		case "live.start":
			if err := m.startLive(ctx, env); err != nil {
				slog.Warn("live start rejected", "runId", env.RunID)
			}
		case "live.stop":
			_ = m.stopLive(env)
		case "session.open":
			m.handleSessionOpen(ctx, env)
		case "session.call":
			if err := m.callSession(ctx, env); err != nil {
				var call sessionToolCall
				if json.Unmarshal(env.Payload, &call) == nil && uuidPattern.MatchString(call.SessionID) && uuidPattern.MatchString(call.LeaseID) && uuidPattern.MatchString(call.CallID) {
					code := "invalid_request"
					var sessionErr sessionWireError
					if errors.As(err, &sessionErr) {
						code = string(sessionErr)
					}
					_ = m.send(message(m.cfg.ManagerID, "session.reply", "", "", sessionToolResult{SessionID: call.SessionID, LeaseID: call.LeaseID, CallID: call.CallID, Error: code}))
				}
			}
		case "session.close":
			_ = m.closeSession(env)
		case "session.live.start":
			if err := m.startSessionLive(ctx, env); err != nil {
				slog.Warn("session live start rejected", "code", "invalid_command")
			}
		case "session.live.stop":
			_ = m.stopSessionLive(env)
		}
	}
}

func (m *Manager) setConn(conn *websocket.Conn) {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.conn != nil && m.conn != conn {
		m.conn.Close()
	}
	if m.conn != conn {
		m.keySession = nil
		m.team = teamConnection{}
	}
	m.conn = conn
}

func (m *Manager) send(env Envelope) error {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if m.conn == nil {
		return errors.New("Manager is offline")
	}
	team := env.teamOnly || env.Type == teamWorkerStateFrame || env.Type == supervisorResultFrame
	if (env.Type == "agent.provision_result" || team) && (m.keySession == nil || m.keySession.ctx.Err() != nil) {
		return errors.New("Manager admin session unavailable")
	}
	if team && (m.team.id == "" || env.Type != supervisorResultFrame && !m.cfg.TeamNode) {
		return errors.New("Manager team session unavailable")
	}
	err := writeManagerEnvelope(m.conn, env)
	if err != nil {
		m.conn.Close()
	}
	return err
}

func writeManagerEnvelope(conn *websocket.Conn, env Envelope) error {
	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	return websocket.JSON.Send(conn, env)
}

func (m *Manager) requestHeartbeat() {
	select {
	case m.heartbeatWake <- struct{}{}:
	default:
	}
}

func (m *Manager) hello() Envelope {
	var team *teamNodeCapabilities
	if m.supportsSupervisorProbes() {
		team = &teamNodeCapabilities{Version: teamProtocolVersion, Operations: []string{"supervisor_probe"}}
		if m.cfg.TeamNode {
			team.Operations = append(team.Operations, "launch", "stop")
		}
	}
	return message(m.cfg.ManagerID, "hello", "", "", struct {
		GatewayAuthor             bool                  `json:"agentGateway,omitempty"`
		Capacity                  int                   `json:"capacity"`
		Admin                     *adminCapabilities    `json:"admin,omitempty"`
		AuthorIntent              bool                  `json:"authorIntent,omitempty"`
		Team                      *teamNodeCapabilities `json:"team,omitempty"`
		CustomReportSchemaVersion int                   `json:"customReportSchemaVersion,omitempty"`
	}{m.cfg.GatewayAuthor, m.cfg.MaxWorkers, m.admin, m.intent != nil, team, m.customReportSchemaVersion})
}

func (m *Manager) heartbeatMessage() Envelope {
	m.mu.Lock()
	active := make([]map[string]string, 0, len(m.attemptSlots))
	for id := range m.attemptSlots {
		r := m.records[id]
		active = append(active, map[string]string{"runId": r.RunID, "attemptId": r.AttemptID})
	}
	sessions := make([]map[string]string, 0, len(m.sessionSlots))
	for id := range m.sessionSlots {
		r := m.sessions[id]
		sessions = append(sessions, map[string]string{"sessionId": r.SessionID, "leaseId": r.LeaseID, "state": r.State})
	}
	payload := map[string]any{"active": active, "sessions": sessions}
	if m.admin != nil {
		ids := make([]string, 0, len(m.provisionSlots))
		probes := make([]string, 0, len(m.provisionSlots))
		for id := range m.provisionSlots {
			r := m.provisions[id]
			if r.Supervisor {
				probes = append(probes, r.OperationID)
			} else {
				ids = append(ids, r.OperationID)
			}
		}
		slices.Sort(ids)
		payload["admin"] = struct {
			FreeSlots          int      `json:"freeSlots"`
			ActiveProvisionIDs []string `json:"activeProvisionIds"`
		}{m.freeSlotsLocked(), ids}
		if m.supportsSupervisorProbes() {
			slices.Sort(probes)
			payload["team"] = struct {
				Workers        []teamWorkerInventory `json:"workers"`
				ActiveProbeIDs []string              `json:"activeProbeIds"`
			}{m.teamWorkersLocked(), probes}
		}
	}
	m.mu.Unlock()
	return message(m.cfg.ManagerID, "heartbeat", "", "", payload)
}

func (m *Manager) validateCommand(env Envelope) error {
	if env.ProtocolVersion != 1 || env.ManagerID != m.cfg.ManagerID || !uuidPattern.MatchString(env.MessageID) || !uuidPattern.MatchString(env.RunID) || !uuidPattern.MatchString(env.AttemptID) {
		return errors.New("invalid manager command envelope")
	}
	return nil
}

func (m *Manager) accept(ctx context.Context, env Envelope) error {
	if err := m.validateCommand(env); err != nil {
		return err
	}
	var dispatch Dispatch
	if err := json.Unmarshal(env.Payload, &dispatch); err != nil {
		return fmt.Errorf("invalid dispatch: %w", err)
	}
	if err := validDispatch(dispatch); err != nil {
		return err
	}
	if dispatch.Gateway && !m.cfg.GatewayAuthor {
		return errCapability
	}
	if dispatch.ModelCredential != nil && !m.supportsManagedDispatch(dispatch) {
		return errModelKey
	}
	teamReconciled := false
	if dispatch.Team != nil {
		session, reconciled := m.teamKeySession()
		if !m.cfg.TeamNode || session == nil || dispatch.Kind == workspaceLoginVerificationKind {
			return errTeamWorker
		}
		teamReconciled = reconciled
	}
	m.mu.Lock()
	customReport := len(dispatch.CustomReport) != 0
	if existing, found := m.records[env.AttemptID]; found {
		m.mu.Unlock()
		if existing.RunID != env.RunID {
			return errors.New("attemptId belongs to a different dispatch")
		}
		if dispatch.Team != nil && existing.Kind == "" && existing.CancelRequested {
			if existing.Phase == "complete" {
				return m.sendResult(existing)
			}
			return errTeamWorker
		}
		if existing.Gateway != dispatch.Gateway || !sameModelCredential(existing.ModelCredential, dispatch.ModelCredential) ||
			!sameTeamAssignment(existing.Team, dispatch.Team) || !sameCompanyAuthor(existing.Author, dispatch.Author) ||
			(existing.Kind != "" && existing.CustomReport != customReport) {
			return errors.New("attemptId belongs to a different dispatch")
		}
		if err := m.ackAttempt(existing); err != nil {
			return err
		}
		if existing.Phase == "complete" {
			return m.sendResult(existing)
		}
		return nil
	}
	if customReport && m.customReportSchemaVersion != customReportSchemaVersion {
		m.mu.Unlock()
		return errors.New("Worker image does not support custom reports")
	}
	var team *teamAttemptBinding
	if dispatch.Team != nil {
		if teamReconciled {
			team = m.bindTeamAttemptLocked(dispatch)
		}
		if team == nil {
			m.mu.Unlock()
			return errTeamWorker
		}
	} else if m.freeSlotsLocked() == 0 {
		m.mu.Unlock()
		return errors.New("Worker slot is occupied; MAX_WORKERS reached, including cleanup")
	}
	r := record{Gateway: dispatch.Gateway, RunID: env.RunID, AttemptID: env.AttemptID, Phase: "accepted", TimeoutMS: dispatch.TimeoutMS, ResultMessageID: newID(), Kind: dispatch.Kind, Author: dispatch.Author, ScriptOrigin: normalizedScriptOrigin(dispatch.ScriptOrigin),
		WorkspaceID: dispatch.WorkspaceID, TestID: dispatch.TestID, WorkspaceContext: dispatch.WorkspaceContext, ModelCredential: dispatch.ModelCredential, LoginVerification: dispatch.LoginVerification, CustomReport: customReport, Team: team}
	// Recovery tracks this attempt by its pins; only its Worker needs inline content.
	if r.Author != nil && r.Author.SkillFiles != nil {
		journalAuthor := *r.Author
		journalAuthor.SkillFiles = nil
		r.Author = &journalAuthor
	}
	err := m.saveRecordLocked(r)
	m.mu.Unlock()
	if err != nil {
		return fmt.Errorf("persist dispatch before ACK: %w", err)
	}
	// A lost ACK must not prevent execution or cause a second execution on retry.
	ackErr := m.ackAttempt(r)
	if ackErr == nil && m.currentKeySession() != nil {
		m.requestHeartbeat()
	}
	m.startAttempt(ctx, r, &dispatch)
	return ackErr
}

func (m *Manager) ackAttempt(r record) error {
	env := message(m.cfg.ManagerID, "ack", r.RunID, r.AttemptID, struct{}{})
	env.teamOnly = r.Team != nil
	return m.send(env)
}

func (m *Manager) startAttempt(ctx context.Context, r record, dispatch *Dispatch) {
	executionCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.controls[r.AttemptID] = cancel
	if m.records[r.AttemptID].CancelRequested {
		cancel()
	}
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		defer func() {
			m.mu.Lock()
			delete(m.controls, r.AttemptID)
			m.mu.Unlock()
		}()
		m.runAttempt(ctx, executionCtx, r, dispatch)
	}()
}

func (m *Manager) runAttempt(ctx, executionCtx context.Context, r record, dispatch *Dispatch) {
	var diagnostic *m109Diagnostic
	if m109Enabled() && r.Kind == "author" {
		diagnostic = newM109Diagnostic()
		defer func() { _ = writeM109(m.cfg.WorkDir, r.AttemptID, diagnostic) }()
	}
	outcome := execution{ExitCode: -1}
	if dispatch != nil && executionCtx.Err() == nil {
		if err := m.prepare(r, *dispatch); err != nil {
			outcome.Error = "prepare Worker input: " + err.Error()
		} else {
			r.Phase = "running"
			if err := m.store(r); err != nil {
				outcome.Error = "persist running state: " + err.Error()
			} else {
				outcome = m.docker.Execute(executionCtx, r, m.taskDir(r), func(kind, text string) {
					if diagnostic != nil && diagnostic.consume(text) {
						return
					}
					m.emit(r, kind, text)
				})
			}
		}
	}
	// Do this before reading outputs and releasing the slot, including when
	// docker start was killed but the container itself is still running.
	m.stopAttemptLive(r.AttemptID)
	for !r.Reclaimed {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := m.docker.Remove(cleanupCtx, r)
		cancel()
		if err == nil {
			r.Reclaimed = true
			break
		}
		slog.Error("container cleanup failed; slot retained", "attemptId", r.AttemptID, "error", err)
		if !pause(ctx, 3*time.Second) {
			return // The journal remains active for next startup's cleanup.
		}
	}
	m.mu.Lock()
	r.CredentialsUsed = r.CredentialsUsed || m.records[r.AttemptID].CredentialsUsed
	r.CancelRequested = r.CancelRequested || m.records[r.AttemptID].CancelRequested
	values := append([]string{}, m.secrets[r.AttemptID]...)
	m.mu.Unlock()
	lostTeamResult := r.Result == nil && (dispatch == nil || ctx.Err() != nil)
	if (r.Team != nil || r.Gateway) && r.CancelRequested || r.Team != nil && lostTeamResult {
		r.Artifacts = nil
		if r.CancelRequested {
			setCancelledAttempt(&r)
		} else {
			r.OutcomeUnknown = true
		}
		m.finishAttempt(ctx, r)
		return
	}
	if r.CredentialsUsed && !r.CredentialsSanitized && r.Kind != workspaceLoginVerificationKind {
		if err := sanitizeCredentialOutputs(m.taskDir(r), values, r.Author); err != nil {
			r.Result = &Result{Status: "failed", Error: "Credential evidence could not be safely retained"}
			r.Artifacts = nil
			dispatch = nil
		} else {
			r.CredentialsSanitized = true
		}
	}
	if dispatch != nil {
		result, artifacts := collectAttemptResult(r, m.taskDir(r), outcome, diagnostic)
		if ctx.Err() != nil {
			result = Result{Status: "cancelled", Error: "Manager shutdown interrupted the Worker"}
			if r.Kind == workspaceLoginVerificationKind {
				result.Error = ""
			}
		}
		r.Result, r.Artifacts = &result, artifacts
	} else if r.Result == nil {
		result := Result{Status: "failed", Error: "Manager restarted before terminal state was saved; previous attempt was stopped and will not be rerun"}
		if r.Kind == workspaceLoginVerificationKind {
			result = failedVerification("invalid_evidence")
		}
		_, r.Artifacts = collectAttemptResult(r, m.taskDir(r), outcome, diagnostic)
		r.Result = &result
	}
	if dispatch == nil {
		r.Artifacts = filterFailureEvidence(m.taskDir(r), r.Artifacts)
	}
	r.Phase = "collecting"
	if !m.storeUntil(ctx, r) {
		return
	}
	m.mu.Lock()
	delete(m.secrets, r.AttemptID)
	m.mu.Unlock()
	uploadCtx := ctx
	if r.Team != nil || r.Gateway {
		uploadCtx = executionCtx
	}
uploads:
	for _, name := range r.Artifacts {
		for {
			if diagnostic != nil && name == "author.json" {
				diagnostic.Manager.UploadAttempted = true
			}
			if err := m.upload(uploadCtx, r, name); err == nil {
				if diagnostic != nil && name == "author.json" {
					diagnostic.Manager.UploadAccepted = true
					diagnostic.Manager.Disposition = "ACCEPTED"
				}
				break
			} else {
				if diagnostic != nil && name == "author.json" {
					diagnostic.Manager.Disposition = "UPLOAD_FAILED"
				}
				var skipped *skippedArtifactError
				if errors.As(err, &skipped) {
					slog.Warn("optional artifact upload skipped", "attemptId", r.AttemptID, "artifact", name, "reason", skipped.reason)
					kept := make([]string, 0, len(r.Artifacts))
					for _, saved := range r.Artifacts {
						if saved != name {
							kept = append(kept, saved)
						}
					}
					r.Artifacts = kept
					if !m.storeUntil(ctx, r) {
						return
					}
					break
				}
				slog.Warn("artifact upload pending; will retry without rerunning", "attemptId", r.AttemptID, "artifact", name, "error", err)
			}
			if !pause(uploadCtx, 3*time.Second) {
				if ctx.Err() == nil {
					break uploads // A team cancellation also ends this attempt's uploads.
				}
				return
			}
		}
	}
	m.finishAttempt(ctx, r)
}

func (m *Manager) finishAttempt(ctx context.Context, r record) {
	r.Phase = "complete"
	if !m.storeUntil(ctx, r) {
		return
	}
	// A cancel may have arrived during collection. store merges it under the
	// same lock used to make the terminal state immutable.
	m.mu.Lock()
	r = m.records[r.AttemptID]
	delete(m.secrets, r.AttemptID)
	m.mu.Unlock()
	if err := m.sendResult(r); err != nil {
		slog.Info("terminal result retained for reconnect", "attemptId", r.AttemptID)
	}
	if err := os.RemoveAll(m.taskDir(r)); err != nil {
		slog.Warn("uploaded task directory could not be removed", "attemptId", r.AttemptID, "error", err)
	}
}

func (m *Manager) prepare(r record, dispatch Dispatch) error {
	if err := normalizeBundle(&dispatch); err != nil {
		return err
	}
	if err := os.Mkdir(m.taskDir(r), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(m.taskDir(r), "live"), 0700); err != nil {
		return err
	}
	input := WorkerInput{
		Gateway:           r.Gateway,
		LoginVerification: dispatch.LoginVerification,
		Retest:            dispatch.Retest,
		CustomReport:      dispatch.CustomReport,
		Files:             dispatch.Files,
		ModuleABI:         dispatch.ModuleABI,
		RunID:             r.RunID, AttemptID: r.AttemptID, Script: dispatch.Script, TimeoutMS: dispatch.TimeoutMS,
		Kind: dispatch.Kind, Author: dispatch.Author, ScriptOrigin: normalizedScriptOrigin(dispatch.ScriptOrigin),
		WorkspaceSettings: dispatch.WorkspaceSettings,
		ModelCredential:   r.ModelCredential,
		WorkspaceID:       dispatch.WorkspaceID, TestID: dispatch.TestID, VersionID: dispatch.VersionID, Revision: dispatch.Revision, WorkspaceContext: dispatch.WorkspaceContext,
	}
	raw, err := json.Marshal(input)
	if err != nil || len(raw) > maxWorkerInputBytes {
		return errBundle
	}
	return atomicJSON(filepath.Join(m.taskDir(r), "input.json"), input)
}

func (m *Manager) emit(r record, kind, text string) {
	if r.Kind == workspaceLoginVerificationKind {
		if kind != "started" {
			return
		}
		text = "Workspace login verification started"
	}
	text = m.redactCredentialLog(r.AttemptID, text)
	if r.Kind == "author" {
		if kind == "started" {
			text = "Author Worker started"
		} else if kind != "log" || !(authorProgressPattern.MatchString(text) || authorContextPattern.MatchString(text) || m109Enabled() && authorObservationPattern.MatchString(text)) {
			return // Never forward provider/browser stderr or model/tool content.
		}
	}
	event := message(m.cfg.ManagerID, "event", r.RunID, r.AttemptID, map[string]string{"eventId": newID(), "kind": kind, "message": clip(text, 8192)})
	event.teamOnly = r.Team != nil
	if kind == "started" {
		// A queued started event must never arrive after the terminal result.
		_ = m.send(event)
		return
	}
	select {
	case m.events <- event:
	default: // Avoid unbounded buffering or making test execution wait on logs.
	}
}

func (m *Manager) sendResult(r record) error {
	return m.sendResultWithReplay(r, false)
}

func (m *Manager) sendResultWithReplay(r record, replay bool) error {
	env := message(m.cfg.ManagerID, "result", r.RunID, r.AttemptID, r.Result)
	if r.OutcomeUnknown {
		env = message(m.cfg.ManagerID, "team.attempt_reconciled", r.RunID, r.AttemptID, struct {
			State     string `json:"state"`
			Reclaimed bool   `json:"reclaimed"`
		}{"outcome_unknown", r.Reclaimed})
	}
	env.MessageID = r.ResultMessageID
	env.teamOnly = r.Team != nil
	m.transport.result("ATTEMPTED", replay)
	err := m.send(env)
	if err != nil {
		m.transport.result("FAILED", false)
	} else {
		m.transport.result("SENT", false)
		// Server releases a Run slot on a heartbeat after its terminal result.
		m.requestHeartbeat()
	}
	return err
}

func (m *Manager) snapshot() []record {
	m.mu.Lock()
	defer m.mu.Unlock()
	values := make([]record, 0, len(m.records))
	for _, r := range m.records {
		values = append(values, r)
	}
	return values
}

func (m *Manager) store(r record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.records[r.AttemptID]; ok {
		r.CancelRequested = r.CancelRequested || existing.CancelRequested
		r.CredentialsUsed = r.CredentialsUsed || existing.CredentialsUsed
	}
	if r.CancelRequested && (r.Result != nil || r.OutcomeUnknown) {
		setCancelledAttempt(&r)
	}
	return m.saveRecordLocked(r)
}

func (m *Manager) storeUntil(ctx context.Context, r record) bool {
	for {
		if err := m.store(r); err == nil {
			return true
		} else {
			slog.Error("journal write failed; slot retained", "attemptId", r.AttemptID, "error", err)
		}
		if !pause(ctx, 3*time.Second) {
			return false
		}
	}
}

func (m *Manager) taskDir(r record) string {
	return filepath.Join(m.cfg.WorkDir, "runs", r.AttemptID)
}

func (m *Manager) journalPath(r record) string {
	return filepath.Join(m.cfg.WorkDir, "journal", r.AttemptID+".json")
}

func pause(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
