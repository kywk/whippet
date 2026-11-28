package manager

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	teamWorkerStartFrame = "team.worker_start"
	teamWorkerStopFrame  = "team.worker_stop"
	teamWorkerStateFrame = "team.worker_state"
	teamLaunchTimeout    = 60 * time.Second
)

var errTeamWorker = errors.New("invalid team Worker command")
var teamNodeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type teamAssignment struct {
	SupervisorID      string `json:"supervisorId"`
	WorkerID          string `json:"workerId"`
	WorkspaceID       string `json:"workspaceId"`
	AssignmentVersion int64  `json:"assignmentVersion"`
}

func (a teamAssignment) validWorkspace(workspaceID string) bool {
	return uuidPattern.MatchString(a.SupervisorID) && uuidPattern.MatchString(a.WorkerID) && uuidPattern.MatchString(a.WorkspaceID) &&
		validTeamVersion(a.AssignmentVersion) && (workspaceID == "" || strings.EqualFold(workspaceID, a.WorkspaceID))
}

type teamAttemptBinding struct {
	teamAssignment
	LaunchID string `json:"launchId"`
}

func sameTeamAssignment(a *teamAttemptBinding, b *teamAssignment) bool {
	return a == nil && b == nil || a != nil && b != nil && a.teamAssignment == *b
}

type teamWorkerIdentity struct {
	WorkerID string `json:"workerId"`
	LaunchID string `json:"launchId"`
}

func (id teamWorkerIdentity) valid() bool {
	return uuidPattern.MatchString(id.WorkerID) && uuidPattern.MatchString(id.LaunchID)
}

type teamWorkerLaunch struct {
	teamWorkerIdentity
	WorkspaceID           string    `json:"workspaceId"`
	CreatedBySupervisorID string    `json:"createdBySupervisorId"`
	Engine                string    `json:"engine"`
	DeadlineAt            time.Time `json:"deadlineAt"`
}

func (r teamWorkerLaunch) valid() bool {
	_, offset := r.DeadlineAt.Zone()
	return r.teamWorkerIdentity.valid() && uuidPattern.MatchString(r.WorkspaceID) &&
		uuidPattern.MatchString(r.CreatedBySupervisorID) && slices.Contains([]string{"builtin", "vercel", "pi"}, r.Engine) &&
		!r.DeadlineAt.IsZero() && offset == 0
}

type teamWorkerRecord struct {
	teamWorkerLaunch
	State     string  `json:"state"`
	Code      *string `json:"code"`
	Reclaimed bool    `json:"reclaimed"`
}

func (r teamWorkerRecord) valid() bool {
	// A stop can arrive before the launch command. Keep its two IDs even when
	// there is no local launch metadata to reload.
	stopBeforeLaunch := (r.State == "stopping" || r.State == "stopped") &&
		r.teamWorkerLaunch == (teamWorkerLaunch{teamWorkerIdentity: r.teamWorkerIdentity}) && r.teamWorkerIdentity.valid()
	if !stopBeforeLaunch && !r.teamWorkerLaunch.valid() {
		return false
	}
	switch r.State {
	case "starting", "ready":
		return r.Code == nil && !r.Reclaimed
	case "failed":
		return r.Code != nil && (*r.Code == "launch_failed" || *r.Code == "launch_timed_out")
	case "stopping":
		return !r.Reclaimed && r.Code != nil && *r.Code == "cleanup_pending"
	case "stopped":
		return r.Reclaimed && r.Code == nil
	default:
		return false
	}
}

type teamWorkerRuntime interface {
	StartTeamWorker(context.Context, teamWorkerLaunch) error
	TeamWorkerRunning(context.Context, teamWorkerLaunch) (bool, error)
	RemoveTeamWorker(context.Context, teamWorkerLaunch) error
}

func teamWorkerJournal(workDir string) string {
	return filepath.Join(workDir, "journal", "team-workers")
}

func loadTeamWorkers(workDir string) (map[string]teamWorkerRecord, error) {
	dir := teamWorkerJournal(workDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	records := make(map[string]teamWorkerRecord)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
			return nil, errTeamWorker
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		var r teamWorkerRecord
		if err != nil || json.Unmarshal(raw, &r) != nil || !r.valid() || entry.Name() != r.WorkerID+".json" {
			return nil, errTeamWorker
		}
		records[r.WorkerID] = r
	}
	return records, nil
}

func (m *Manager) saveTeamWorkerLocked(r teamWorkerRecord) error {
	if err := atomicJSON(filepath.Join(teamWorkerJournal(m.cfg.WorkDir), r.WorkerID+".json"), r); err != nil {
		return err
	}
	m.workers[r.WorkerID] = r
	m.workerLaunches[r.LaunchID] = r.WorkerID
	m.workerSlots.update(r.WorkerID, !r.Reclaimed)
	return nil
}

func (m *Manager) acceptTeamWorkerStart(ctx context.Context, env Envelope) error {
	session, reconciled := m.teamKeySession()
	if !m.cfg.TeamNode || session == nil || m.validateSessionEnvelope(env) != nil || len(env.Payload) > 16<<10 || !utf8.Valid(env.Payload) ||
		!exactAdminFields(env.Payload, "workerId", "launchId", "workspaceId", "createdBySupervisorId", "engine", "deadlineAt") {
		return errTeamWorker
	}
	var launch teamWorkerLaunch
	if json.Unmarshal(env.Payload, &launch) != nil || !launch.valid() {
		return errTeamWorker
	}
	launch.WorkerID, launch.LaunchID = strings.ToLower(launch.WorkerID), strings.ToLower(launch.LaunchID)
	launch.WorkspaceID, launch.CreatedBySupervisorID = strings.ToLower(launch.WorkspaceID), strings.ToLower(launch.CreatedBySupervisorID)
	launch.DeadlineAt = launch.DeadlineAt.UTC()

	m.mu.Lock()
	if current, found := m.workers[launch.WorkerID]; found {
		m.mu.Unlock()
		if current.LaunchID != launch.LaunchID || (current.WorkspaceID != "" && current.teamWorkerLaunch != launch) {
			return errTeamWorker
		}
		return m.reportTeamWorker(current)
	}
	if !reconciled || m.workerLaunches[launch.LaunchID] != "" {
		m.mu.Unlock()
		return errTeamWorker
	}
	r := teamWorkerRecord{teamWorkerLaunch: launch, State: "starting"}
	code := "launch_failed"
	if !launch.DeadlineAt.After(time.Now()) {
		code = "launch_timed_out"
		r.State, r.Code, r.Reclaimed = "failed", &code, true
	} else if m.freeSlotsLocked() == 0 || !slices.Contains(m.admin.Engines, launch.Engine) {
		r.State, r.Code, r.Reclaimed = "failed", &code, true
	}
	if m.saveTeamWorkerLocked(r) != nil {
		m.mu.Unlock()
		return errTeamWorker
	}
	if r.Reclaimed {
		m.mu.Unlock()
		return m.reportTeamWorker(r)
	}
	launchCtx, cancel := context.WithDeadline(ctx, minLaunchDeadline(launch.DeadlineAt))
	m.workerOperations[r.WorkerID] = cancel
	m.mu.Unlock()
	m.requestHeartbeat()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		err := m.workerRuntime.StartTeamWorker(launchCtx, launch)
		m.mu.Lock()
		r := m.workers[launch.WorkerID]
		if err == nil && launchCtx.Err() == nil && r.State == "starting" {
			r.State = "ready"
			if m.saveTeamWorkerLocked(r) == nil {
				delete(m.workerOperations, r.WorkerID)
				m.mu.Unlock()
				_ = m.reportTeamWorker(r)
				return
			}
		}
		m.mu.Unlock()
		if errors.Is(launchCtx.Err(), context.DeadlineExceeded) {
			code = "launch_timed_out"
		}
		m.reclaimTeamWorker(ctx, r.WorkerID, code)
	}()
	return nil
}

func minLaunchDeadline(deadline time.Time) time.Time {
	if limit := time.Now().Add(teamLaunchTimeout); limit.Before(deadline) {
		return limit
	}
	return deadline
}

func (m *Manager) acceptTeamWorkerStop(ctx context.Context, env Envelope) error {
	session, _ := m.teamKeySession()
	var id teamWorkerIdentity
	if !m.cfg.TeamNode || session == nil || m.validateSessionEnvelope(env) != nil || len(env.Payload) > 16<<10 || !utf8.Valid(env.Payload) ||
		!exactAdminFields(env.Payload, "workerId", "launchId") || json.Unmarshal(env.Payload, &id) != nil || !id.valid() {
		return errTeamWorker
	}
	id.WorkerID, id.LaunchID = strings.ToLower(id.WorkerID), strings.ToLower(id.LaunchID)
	return m.stopTeamWorker(ctx, id)
}

func (m *Manager) stopTeamWorker(ctx context.Context, id teamWorkerIdentity) error {
	m.mu.Lock()
	r, found := m.workers[id.WorkerID]
	if found && r.LaunchID != id.LaunchID || !found && m.workerLaunches[id.LaunchID] != "" {
		m.mu.Unlock()
		return errTeamWorker
	}
	if r.Reclaimed {
		m.mu.Unlock()
		return m.reportTeamWorker(r)
	}
	if !found {
		r.teamWorkerIdentity = id
	}
	if r.State != "stopping" {
		code := "cleanup_pending"
		r.State, r.Code = "stopping", &code
		if err := m.saveTeamWorkerLocked(r); err != nil {
			m.mu.Unlock()
			return err
		}
	}
	if cancel, active := m.workerOperations[id.WorkerID]; active {
		if cancel != nil {
			cancel()
		}
		m.mu.Unlock()
		return m.reportTeamWorker(r)
	}
	m.startWorkerReclaimLocked(ctx, id.WorkerID, "")
	m.mu.Unlock()
	return nil
}

func (m *Manager) startWorkerReclaimLocked(ctx context.Context, workerID, failure string) {
	m.workerOperations[workerID] = nil
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.reclaimTeamWorker(ctx, workerID, failure)
	}()
}

func (m *Manager) reclaimTeamWorker(ctx context.Context, workerID, failure string) {
	m.mu.Lock()
	r := m.workers[workerID]
	persisted := true
	if r.State == "starting" {
		r.State, r.Code = "failed", &failure
		persisted = m.saveTeamWorkerLocked(r) == nil
	}
	m.mu.Unlock()
	if persisted {
		_ = m.reportTeamWorker(r)
	}
	// A stop can arrive during collection. Wait for the original child to
	// finish and confirm reclamation before releasing the parent reservation.
	for {
		m.mu.Lock()
		busy := m.workerAttempts[workerID] != ""
		m.mu.Unlock()
		if !busy {
			cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := m.workerRuntime.RemoveTeamWorker(cleanup, r.teamWorkerLaunch)
			cancel()
			if err == nil {
				break
			}
		}
		if !pause(ctx, 3*time.Second) {
			return
		}
	}
	for {
		m.mu.Lock()
		r = m.workers[workerID]
		switch r.State {
		case "stopping":
			r.State, r.Code = "stopped", nil
		case "starting":
			r.State, r.Code = "failed", &failure
		}
		r.Reclaimed = true
		if m.saveTeamWorkerLocked(r) == nil {
			delete(m.workerOperations, workerID)
			m.mu.Unlock()
			_ = m.reportTeamWorker(r)
			return
		}
		m.mu.Unlock()
		if !pause(ctx, 3*time.Second) {
			return
		}
	}
}

func (m *Manager) reportTeamWorker(r teamWorkerRecord) error {
	if r.State == "starting" {
		m.requestHeartbeat()
		return nil
	}
	state := r.State
	if state == "stopping" {
		state = "stopped"
	}
	err := m.send(message(m.cfg.ManagerID, teamWorkerStateFrame, "", "", struct {
		teamWorkerIdentity
		State     string  `json:"state"`
		Code      *string `json:"code"`
		Reclaimed bool    `json:"reclaimed"`
	}{r.teamWorkerIdentity, state, r.Code, r.Reclaimed}))
	m.requestHeartbeat()
	return err
}

func (m *Manager) recoverTeamWorkerLaunches(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.workerSlots {
		r := m.workers[id]
		if r.State == "ready" {
			continue
		}
		code := "launch_failed"
		if r.Code != nil {
			code = *r.Code
		} else if !r.DeadlineAt.After(time.Now()) {
			code = "launch_timed_out"
		}
		m.startWorkerReclaimLocked(ctx, id, code)
	}
}

func (m *Manager) checkReadyTeamWorkers(ctx context.Context) error {
	if !m.cfg.TeamNode {
		return nil
	}
	m.mu.Lock()
	ready := make([]teamWorkerLaunch, 0, len(m.workerSlots))
	for id := range m.workerSlots {
		if r := m.workers[id]; r.State == "ready" {
			ready = append(ready, r.teamWorkerLaunch)
		}
	}
	m.mu.Unlock()
	inspectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, r := range ready {
		running, err := m.workerRuntime.TeamWorkerRunning(inspectCtx, r)
		if err != nil {
			return err
		}
		if !running {
			if err := m.stopTeamWorker(ctx, r.teamWorkerIdentity); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) replayTeamWorkers() error {
	m.mu.Lock()
	states := make([]teamWorkerRecord, 0, len(m.workers))
	for _, r := range m.workers {
		if r.State != "starting" {
			states = append(states, r)
		}
	}
	m.mu.Unlock()
	for _, r := range states {
		if err := m.reportTeamWorker(r); err != nil {
			return err
		}
	}
	return nil
}

type teamWorkerInventory struct {
	teamWorkerIdentity
	State string `json:"state"`
}

func (m *Manager) teamWorkersLocked() []teamWorkerInventory {
	inventory := make([]teamWorkerInventory, 0, len(m.workerSlots))
	if m.cfg.TeamNode {
		for id := range m.workerSlots {
			r := m.workers[id]
			state := r.State
			if state == "failed" {
				state = "stopping"
			}
			inventory = append(inventory, teamWorkerInventory{r.teamWorkerIdentity, state})
		}
		slices.SortFunc(inventory, func(a, b teamWorkerInventory) int { return strings.Compare(a.WorkerID, b.WorkerID) })
	}
	return inventory
}

func (m *Manager) bindTeamAttemptLocked(d Dispatch) *teamAttemptBinding {
	a := *d.Team
	r, exists := m.workers[a.WorkerID]
	if !exists || r.State != "ready" || r.Reclaimed || r.WorkspaceID != a.WorkspaceID || m.workerAttempts[a.WorkerID] != "" {
		return nil
	}
	if d.Kind == "author" {
		var runtime runtimeSnapshot
		if d.Author == nil || d.Author.SkillID == nil || !slices.Contains(m.admin.Skills, *d.Author.SkillID) ||
			json.Unmarshal(d.Author.Runtime, &runtime) != nil || runtime.Engine != r.Engine {
			return nil
		}
	}
	return &teamAttemptBinding{teamAssignment: a, LaunchID: r.LaunchID}
}
