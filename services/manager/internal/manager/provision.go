package manager

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type provisionRequest struct {
	OperationID   string          `json:"operationId"`
	AgentID       string          `json:"agentId"`
	WorkspaceID   string          `json:"workspaceId"`
	SecretVersion int64           `json:"secretVersion"`
	Runtime       runtimeSnapshot `json:"runtime"`
	DeadlineAt    time.Time       `json:"deadlineAt"`
}

func (p *provisionRequest) UnmarshalJSON(raw []byte) error {
	fields, ok := uniqueBudgetFields(raw)
	type wire provisionRequest
	if !ok || len(fields) != 6 || fields["operationId"] == nil || fields["agentId"] == nil || fields["workspaceId"] == nil || fields["secretVersion"] == nil || fields["deadlineAt"] == nil ||
		!validRuntimeSnapshot(fields["runtime"]) || json.Unmarshal(raw, (*wire)(p)) != nil ||
		!uuidPattern.MatchString(p.OperationID) || !uuidPattern.MatchString(p.WorkspaceID) || !p.credential().valid() || p.DeadlineAt.IsZero() {
		return errProvision
	}
	p.DeadlineAt = p.DeadlineAt.UTC()
	return nil
}

func (p provisionRequest) credential() modelCredential {
	return modelCredential{AgentID: p.AgentID, SecretVersion: p.SecretVersion}
}

type probeOutcome struct {
	Status string  `json:"status"`
	Code   *string `json:"code"`
}

func (p probeOutcome) valid() bool {
	switch p.Status {
	case "succeeded", "cancelled":
		return p.Code == nil
	case "timed_out":
		return p.Code != nil && *p.Code == "probe_timed_out"
	case "failed":
		return p.Code != nil && slices.Contains([]string{"provider_auth_failed", "provider_unavailable", "probe_failed", "key_missing"}, *p.Code)
	}
	return false
}

func failedProbe(code string) probeOutcome { return probeOutcome{Status: "failed", Code: &code} }

func timedOutProbe() probeOutcome {
	code := "probe_timed_out"
	return probeOutcome{Status: "timed_out", Code: &code}
}

type provisionResult struct {
	OperationID string `json:"operationId"`
	probeOutcome
	Reclaimed bool `json:"reclaimed"`
}

type provisionRecord struct {
	OperationID     string            `json:"operationId"`
	Request         *provisionRequest `json:"request,omitempty"`
	Supervisor      bool              `json:"-"`
	ConfigVersion   int64             `json:"configVersion,omitempty"`
	CancelRequested bool              `json:"cancelRequested,omitempty"`
	Result          *provisionResult  `json:"result,omitempty"`
}

func (r provisionRecord) storageID() string {
	if r.Supervisor {
		return "supervisor-" + r.OperationID
	}
	return r.OperationID
}

func (r provisionRecord) validConfigVersion() bool {
	if r.Supervisor && r.Request != nil {
		return validTeamVersion(r.ConfigVersion) && validTeamVersion(r.Request.SecretVersion)
	}
	return r.ConfigVersion == 0
}

func (r provisionRecord) holdsSlot() bool {
	// A cancel delivered before provision has no local admission reservation.
	return r.Request != nil && (r.Result == nil || !r.Result.Reclaimed)
}

type provisionRuntime interface {
	Probe(context.Context, provisionRecord, string, func(context.Context) (string, error)) probeOutcome
	RemoveProbe(context.Context, string) error
}

var errProvision = errors.New("invalid agent provision")

func provisionJournal(workDir string, supervisor bool) string {
	if supervisor {
		return filepath.Join(workDir, "journal", "supervisor-probes")
	}
	return filepath.Join(workDir, "journal", "provisions")
}

func loadProvisions(workDir string) (map[string]provisionRecord, error) {
	records := make(map[string]provisionRecord)
	for _, supervisor := range []bool{false, true} {
		if err := loadProvisionJournal(provisionJournal(workDir, supervisor), supervisor, records); err != nil {
			return nil, err
		}
	}
	return records, nil
}

func loadProvisionJournal(dir string, supervisor bool, records map[string]provisionRecord) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
			return errProvision
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		r := provisionRecord{Supervisor: supervisor}
		if err != nil || json.Unmarshal(raw, &r) != nil || !uuidPattern.MatchString(r.OperationID) || entry.Name() != r.OperationID+".json" || !r.validConfigVersion() ||
			r.Request == nil && !r.CancelRequested || r.Request != nil && r.Request.OperationID != r.OperationID ||
			r.Result != nil && (r.Result.OperationID != r.OperationID || !r.Result.valid()) {
			return errProvision
		}
		records[r.storageID()] = r
	}
	return nil
}

func (m *Manager) saveProvisionLocked(r provisionRecord) error {
	id := r.storageID()
	if err := atomicJSON(filepath.Join(provisionJournal(m.cfg.WorkDir, r.Supervisor), r.OperationID+".json"), r); err != nil {
		return err
	}
	m.provisions[id] = r
	m.provisionSlots.update(id, r.holdsSlot())
	return nil
}

func (m *Manager) acceptProvision(ctx, connectionCtx context.Context, env Envelope) error {
	var request provisionRequest
	if m.admin == nil || m.validateSessionEnvelope(env) != nil || len(env.Payload) > 16<<10 || json.Unmarshal(env.Payload, &request) != nil || m.currentKeySession() == nil {
		return errProvision
	}
	r := provisionRecord{OperationID: request.OperationID, Request: &request}
	return m.acceptProbe(ctx, connectionCtx, r, true, func(ctx context.Context) (string, error) {
		return m.resolveModelKey(ctx, modelKeyRequest{modelCredential: request.credential(), Purpose: "probe", OperationID: request.OperationID}, request.WorkspaceID)
	})
}

func (m *Manager) acceptProbe(ctx, connectionCtx context.Context, r provisionRecord, allowStart bool, resolve func(context.Context) (string, error)) error {
	id, request := r.storageID(), r.Request
	m.mu.Lock()
	if existing, exists := m.provisions[id]; exists {
		m.mu.Unlock()
		if existing.Request != nil && (*existing.Request != *request || existing.ConfigVersion != r.ConfigVersion) {
			return errProvision
		}
		return m.reportProvision(existing)
	}
	if !allowStart {
		m.mu.Unlock()
		return errProvision
	}
	if !request.DeadlineAt.After(time.Now()) {
		r.Result = &provisionResult{OperationID: r.OperationID, probeOutcome: timedOutProbe(), Reclaimed: true}
	} else if m.freeSlotsLocked() == 0 || !slices.Contains(m.admin.Engines, request.Runtime.Engine) {
		r.Result = &provisionResult{OperationID: r.OperationID, probeOutcome: failedProbe("probe_failed"), Reclaimed: true}
	}
	if err := m.saveProvisionLocked(r); err != nil {
		m.mu.Unlock()
		return errProvision
	}
	if r.Result != nil {
		m.mu.Unlock()
		return m.reportProvision(r)
	}
	deadline := time.Now().Add(30 * time.Second)
	if request.DeadlineAt.Before(deadline) {
		deadline = request.DeadlineAt
	}
	probeCtx, cancel := context.WithDeadline(connectionCtx, deadline)
	m.provisionControls[id] = cancel
	m.wg.Add(1)
	m.mu.Unlock()
	m.requestHeartbeat()
	go func() {
		defer m.wg.Done()
		defer cancel()
		outcome := failedProbe("probe_failed")
		if probeCtx.Err() == nil {
			outcome = m.provisionRuntime.Probe(probeCtx, r, m.provisionDir(id), resolve)
		}
		switch probeCtx.Err() {
		case context.DeadlineExceeded:
			outcome = timedOutProbe()
		case context.Canceled:
			outcome = probeOutcome{Status: "cancelled"}
		}
		m.finishProvision(ctx, id, outcome)
	}()
	return nil
}

func (m *Manager) cancelProvision(ctx context.Context, env Envelope) error {
	var request struct {
		OperationID string `json:"operationId"`
	}
	if m.validateSessionEnvelope(env) != nil || !exactAdminFields(env.Payload, "operationId") || json.Unmarshal(env.Payload, &request) != nil || !uuidPattern.MatchString(request.OperationID) || m.currentKeySession() == nil {
		return errProvision
	}
	return m.cancelProbe(ctx, provisionRecord{OperationID: request.OperationID})
}

func (m *Manager) cancelProbe(ctx context.Context, target provisionRecord) error {
	id := target.storageID()
	m.mu.Lock()
	r, exists := m.provisions[id]
	if !exists {
		r = target
	}
	if r.Result != nil || r.CancelRequested {
		m.mu.Unlock()
		return m.reportProvision(r)
	}
	r.CancelRequested = true
	if err := m.saveProvisionLocked(r); err != nil {
		m.mu.Unlock()
		return errProvision
	}
	if cancel := m.provisionControls[id]; cancel != nil {
		cancel()
	}
	m.mu.Unlock()
	if !exists {
		// Reconcile an unknown delivery before acknowledging reclaimed=true.
		m.recoverProvision(ctx, id)
	}
	return nil
}

func (m *Manager) provisionDir(id string) string {
	return filepath.Join(m.cfg.WorkDir, "runs", "provision-"+id)
}

func (m *Manager) finishProvision(ctx context.Context, id string, outcome probeOutcome) {
	m.mu.Lock()
	delete(m.provisionControls, id)
	r := m.provisions[id]
	if r.Result != nil {
		outcome = r.Result.probeOutcome
	} else if r.CancelRequested && outcome.Status != "timed_out" {
		outcome = probeOutcome{Status: "cancelled"}
	}
	if !outcome.valid() {
		outcome = failedProbe("probe_failed")
	}
	pending := provisionResult{OperationID: r.OperationID, probeOutcome: outcome}
	r.Result = &pending
	err := m.saveProvisionLocked(r)
	m.mu.Unlock()
	if err == nil {
		_ = m.reportProvision(r)
	}
	// Removal uses the service lifetime, even if the probe or WSS session ended.
	for {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err = m.provisionRuntime.RemoveProbe(cleanupCtx, id)
		cancel()
		if err == nil {
			err = os.RemoveAll(m.provisionDir(id))
		}
		if err == nil {
			break
		}
		if !pause(ctx, 3*time.Second) {
			return
		}
	}
	final := pending
	final.Reclaimed = true
	for {
		m.mu.Lock()
		r = m.provisions[id]
		r.Result = &final
		err = m.saveProvisionLocked(r)
		m.mu.Unlock()
		if err == nil {
			_ = m.reportProvision(r)
			return
		}
		if !pause(ctx, 3*time.Second) {
			return
		}
	}
}

func (m *Manager) reportProvision(r provisionRecord) error {
	if r.Result == nil {
		m.requestHeartbeat()
		return nil
	}
	kind := "agent.provision_result"
	var payload any = r.Result
	if r.Supervisor {
		kind = "team.supervisor_probe_result"
		payload = supervisorProbeResult{ProbeID: r.OperationID, probeOutcome: r.Result.probeOutcome, Reclaimed: r.Result.Reclaimed}
	}
	err := m.send(message(m.cfg.ManagerID, kind, "", "", payload))
	if err == nil && r.Result.Reclaimed {
		m.requestHeartbeat()
	}
	return err
}

func (m *Manager) recoverProvisions(ctx context.Context) {
	m.mu.Lock()
	ids := make([]string, 0, len(m.provisions))
	for id, r := range m.provisions {
		if r.Result == nil || !r.Result.Reclaimed {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.recoverProvision(ctx, id)
	}
}

func (m *Manager) recoverProvision(ctx context.Context, id string) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.finishProvision(ctx, id, probeOutcome{Status: "cancelled"})
	}()
}

func (m *Manager) replayProvisionResults(supervisor bool) error {
	m.mu.Lock()
	results := make([]provisionRecord, 0, len(m.provisions))
	for _, r := range m.provisions {
		if r.Supervisor == supervisor && r.Result != nil && (supervisor || r.Result.Reclaimed) {
			results = append(results, r)
		}
	}
	m.mu.Unlock()
	for _, result := range results {
		if err := m.reportProvision(result); err != nil {
			return err
		}
	}
	return nil
}
