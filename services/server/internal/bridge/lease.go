package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/lib/pq"

	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
)

// Lease is the claim response header. leaseId, generation and attemptId form
// the triple every later call must repeat.
type Lease struct {
	WorkspaceID     string    `json:"workspaceId"`
	RunID           string    `json:"runId"`
	AttemptID       string    `json:"attemptId"`
	LeaseID         string    `json:"leaseId"`
	Generation      int       `json:"generation"`
	InstanceID      string    `json:"instanceId"`
	ExpiresAt       time.Time `json:"expiresAt"`
	DeadlineAt      time.Time `json:"deadlineAt"`
	Role            string    `json:"role"`
	Stage           string    `json:"stage"`
	Execution       string    `json:"execution"`
	PolicyRevision  int64     `json:"policyRevision"`
	ScopeRevision   int64     `json:"scopeRevision"`
	EnvironmentHash string    `json:"environmentHash,omitempty"`
	Revision        int64     `json:"revision"`
	Challenge       string    `json:"challenge,omitempty"`
	AllowedTools    []string  `json:"allowedTools"`
	AccountRefs     []string  `json:"accountRefs"`
}

// ClaimResult is nil-Lease when no work is available.
type ClaimResult struct {
	Lease      *Lease          `json:"lease"`
	Task       json.RawMessage `json:"task"`
	RetryAfter time.Duration   `json:"-"`
}

// attempt is a locked dispatch_attempts row joined with its route.
type attempt struct {
	ID, RunID, LeaseID, InstanceID, State, WorkspaceID, Role, Stage, SourceID, PolicyID string
	Outcome, CancelReason                                                               sql.NullString
	Generation                                                                          int
	PolicyRevision                                                                      int64
	Expires, Deadline                                                                   sql.NullTime
	Live, BeforeDeadline                                                                bool
	Tools                                                                               []string
	MaxTools                                                                            sql.NullInt64
	SubmitID                                                                            sql.NullString
	SubmitHash                                                                          []byte
	Result                                                                              []byte
}

const attemptSelect = `SELECT a.attempt_id,a.run_id,a.lease_id,a.instance_id,a.state,a.outcome,a.cancel_reason,a.generation,a.lease_expires_at,a.deadline_at,
 COALESCE(a.lease_expires_at>now(),false),COALESCE(a.deadline_at>now(),false),a.allowed_tools,a.max_tool_calls,a.submit_id,a.submit_hash,a.result,
 d.workspace_id,d.role,COALESCE(d.stage,''),d.source_id,COALESCE(d.policy_id::text,''),COALESCE(d.policy_revision,0)
 FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id `

func scanAttempt(row *sql.Row) (attempt, error) {
	var a attempt
	var tools []byte
	err := row.Scan(&a.ID, &a.RunID, &a.LeaseID, &a.InstanceID, &a.State, &a.Outcome, &a.CancelReason, &a.Generation, &a.Expires, &a.Deadline, &a.Live, &a.BeforeDeadline,
		&tools, &a.MaxTools, &a.SubmitID, &a.SubmitHash, &a.Result, &a.WorkspaceID, &a.Role, &a.Stage, &a.SourceID, &a.PolicyID, &a.PolicyRevision)
	if err != nil {
		return a, err
	}
	_ = json.Unmarshal(tools, &a.Tools)
	return a, nil
}

// lockAttempt locks one attempt owned by inst. Foreign or unknown ids look the same.
func lockAttempt(ctx context.Context, tx *sql.Tx, inst Instance, id string) (attempt, error) {
	if !core.ValidID(id) {
		return attempt{}, notFound("attempt")
	}
	a, err := scanAttempt(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 AND a.instance_id=$2 FOR UPDATE OF a`, id, inst.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return a, notFound("attempt")
	}
	return a, err
}

func (a attempt) triple(leaseID string, gen int) bool {
	return core.ValidID(leaseID) && a.LeaseID == leaseID && a.Generation == gen
}

func (a attempt) active() bool { return a.State == "leased" || a.State == "running" }

// authorized re-derives the instance's right to this attempt from current
// tables, so revocation, a disabled source, a removed grant or a removed stage
// stop leases without waiting for a sweeper.
func authorized(ctx context.Context, tx *sql.Tx, a attempt) (bool, error) {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM agent_instances i JOIN agent_sources s ON s.id=i.source_id AND s.id=$5::uuid
 JOIN execution_policies p ON p.id=NULLIF($6::text,'')::uuid AND p.instance_id=i.id AND p.workspace_id=$2::uuid
 WHERE i.id=$1::uuid AND i.revoked_at IS NULL AND $2::text = ANY(i.workspace_ids::text[]) AND $3::text = ANY(i.roles)
  AND s.enabled AND $3::text = ANY(s.roles) AND $4::text = ANY(p.stages)
  AND ((s.scope='workspace' AND s.owner_workspace_id=$2::uuid AND (SELECT allow_workspace_external FROM agent_policy LIMIT 1) IS NOT FALSE)
    OR (s.scope='site' AND EXISTS(SELECT 1 FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=$2::uuid AND g.role=$3::text))))`,
		a.InstanceID, a.WorkspaceID, a.Role, a.Stage, a.SourceID, a.PolicyID).Scan(&ok)
	return ok, err
}

// markCancelling turns an active/reconciling attempt into cancelling and
// records the cause. The Run follows so nothing keeps it alive.
// releaseSeat ends the mirrored claim, the hidden seat Token and any browser
// lease a Bridge attempt opened, so the Manager seat is reclaimed with the attempt.
func releaseSeat(ctx context.Context, tx *sql.Tx, runID, claimState string) error {
	if _, err := tx.ExecContext(ctx, `WITH c AS (
 UPDATE external_author_claims SET state=CASE WHEN state='active' THEN $2::text ELSE state END
 WHERE run_id=$1 RETURNING token_id)
 UPDATE agent_tokens SET revoked_at=now() WHERE id IN (SELECT token_id FROM c) AND seat AND revoked_at IS NULL`, runID, claimState); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE agent_browser_leases SET state='closing' WHERE author_run_id=$1 AND NOT reclaimed AND state IN ('opening','ready')`, runID)
	return err
}

func markCancelling(ctx context.Context, tx *sql.Tx, a attempt, reason string) error {
	if err := releaseSeat(ctx, tx, a.RunID, "cancelled"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='cancelling',cancel_reason=COALESCE(cancel_reason,$2) WHERE attempt_id=$1 AND state IN ('leased','running','reconciling')`, a.ID, reason); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='cancelling',cancellation_reason=COALESCE(cancellation_reason,$2) WHERE id=$1 AND status='running'`, a.RunID, reason)
	return err
}

// runCancelled reports a user or system cancel of the Run behind the attempt.
func runCancelled(ctx context.Context, tx *sql.Tx, a attempt) (bool, error) {
	var st string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, a.RunID).Scan(&st); err != nil {
		return false, err
	}
	return st == "cancelling" || st == "cancelled", nil
}

// requireLive validates triple, state and authority for calls that act on a
// running lease. A failed authority check commits the cancellation (so the
// Bridge is told to stop) and returns grant_revoked.
func requireLive(ctx context.Context, tx *sql.Tx, a attempt, leaseID string, gen int) error {
	if !a.triple(leaseID, gen) {
		return errStale()
	}
	if !a.active() || !a.Live || !a.BeforeDeadline {
		return errStale()
	}
	if gone, err := runCancelled(ctx, tx, a); err != nil {
		return err
	} else if gone {
		if err := markCancelling(ctx, tx, a, "run_cancelled"); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return errStale()
	}
	ok, err := authorized(ctx, tx, a)
	if err != nil {
		return err
	}
	if !ok {
		if err := markCancelling(ctx, tx, a, "grant_revoked"); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return errRevoked()
	}
	return nil
}

// ---- check-in ----

type CheckInRequest struct {
	InstanceID      string   `json:"instanceId"`
	Version         string   `json:"version"`
	EnvironmentHash string   `json:"environmentHash"`
	Skills          []string `json:"skills"`
	Playwright      string   `json:"playwright"`
	Browsers        []string `json:"browsers"`
	Capacity        int      `json:"capacity"`
	ActiveAttempts  []string `json:"activeAttempts"`
}

type CancelOrder struct {
	AttemptID string `json:"attemptId"`
	LeaseID   string `json:"leaseId"`
	Reason    string `json:"reason"`
}

type CheckInResult struct {
	ServerTime       time.Time     `json:"serverTime"`
	HeartbeatSeconds int           `json:"heartbeatSeconds"`
	LeaseSeconds     int           `json:"leaseSeconds"`
	ClaimWaitSeconds int           `json:"claimWaitSeconds"`
	Probes           []any         `json:"probes"`
	Cancel           []CancelOrder `json:"cancel"`
}

func (s *Service) CheckIn(ctx context.Context, in Instance, req CheckInRequest) (CheckInResult, error) {
	if req.InstanceID != in.ID {
		return CheckInResult{}, bErr(http.StatusForbidden, "forbidden", notice.InstanceMismatch.Text())
	}
	caps := Capabilities{Skills: req.Skills, Playwright: req.Playwright, Browsers: req.Browsers}
	if !validText(req.Version, 64) || len(req.EnvironmentHash) > 100 || !validCapabilities(caps) || req.Capacity < 1 || req.Capacity > 64 || len(req.ActiveAttempts) > 64 {
		return CheckInResult{}, errInvalid(notice.CheckInInvalid.Text())
	}
	if caps.Skills == nil {
		caps.Skills = []string{}
	}
	if caps.Browsers == nil {
		caps.Browsers = []string{}
	}
	raw, _ := json.Marshal(caps)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return CheckInResult{}, err
	}
	defer tx.Rollback()
	var revoked sql.NullTime
	if err = tx.QueryRowContext(ctx, `SELECT revoked_at FROM agent_instances WHERE id=$1 FOR UPDATE`, in.ID).Scan(&revoked); err != nil || revoked.Valid {
		return CheckInResult{}, errIdentity()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE agent_instances SET version=$2,environment_hash=NULLIF($3,''),capabilities=$4,capacity=$5,last_seen_at=now() WHERE id=$1`,
		in.ID, req.Version, req.EnvironmentHash, string(raw), req.Capacity); err != nil {
		return CheckInResult{}, err
	}
	if err = s.sweepTx(ctx, tx, in.ID); err != nil {
		return CheckInResult{}, err
	}
	out := CheckInResult{HeartbeatSeconds: int(s.HeartbeatEvery / time.Second), LeaseSeconds: int(s.LeaseTTL / time.Second), ClaimWaitSeconds: int(s.ClaimWait / time.Second), Probes: []any{}, Cancel: []CancelOrder{}}
	if out.Probes, err = s.pendingProbes(ctx, tx, in.ID); err != nil {
		return CheckInResult{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT attempt_id FROM dispatch_attempts WHERE instance_id=$1 AND state NOT IN ('closed')`, in.ID)
	if err != nil {
		return CheckInResult{}, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return CheckInResult{}, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		a, err := lockAttempt(ctx, tx, in, id)
		if err != nil {
			return CheckInResult{}, err
		}
		if a.active() {
			ok, err := authorized(ctx, tx, a)
			if err != nil {
				return CheckInResult{}, err
			}
			reason := "grant_revoked"
			if gone, gerr := runCancelled(ctx, tx, a); gerr != nil {
				return CheckInResult{}, gerr
			} else if gone {
				ok, reason = false, "run_cancelled"
			}
			if !ok {
				if err = markCancelling(ctx, tx, a, reason); err != nil {
					return CheckInResult{}, err
				}
				a.State, a.CancelReason = "cancelling", sql.NullString{String: reason, Valid: true}
			}
		}
		if a.State == "cancelling" {
			out.Cancel = append(out.Cancel, CancelOrder{AttemptID: a.ID, LeaseID: a.LeaseID, Reason: a.CancelReason.String})
		}
	}
	for _, id := range req.ActiveAttempts {
		if !core.ValidID(id) {
			return CheckInResult{}, errInvalid(notice.ActiveAttemptsInvalid.Text())
		}
		var state string
		err := tx.QueryRowContext(ctx, `SELECT state FROM dispatch_attempts WHERE attempt_id=$1 AND instance_id=$2`, id, in.ID).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && state == "closed") {
			out.Cancel = append(out.Cancel, CancelOrder{AttemptID: id, Reason: "not_active"})
		} else if err != nil {
			return CheckInResult{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return CheckInResult{}, err
	}
	out.ServerTime = time.Now().UTC()
	return out, nil
}

// ---- claim ----

type ClaimRequest struct {
	RequestID      string `json:"requestId"`
	AvailableSlots int    `json:"availableSlots"`
}

// Claim leases at most one task bound to this instance. The instance row is
// locked first, so claims of one identity are serial; the Run row is taken
// with SKIP LOCKED and the partial unique index on dispatch_attempts is the
// last guard against a second active attempt per Run.
func (s *Service) Claim(ctx context.Context, in Instance, req ClaimRequest) (ClaimResult, error) {
	if !validRequestID(req.RequestID) || req.AvailableSlots < 1 || req.AvailableSlots > 64 {
		return ClaimResult{}, errInvalid(notice.ClaimRequestInvalid.Text())
	}
	if s.Tasks == nil {
		return ClaimResult{}, bErr(http.StatusConflict, "not_configured", notice.SnapshotMissing.Text())
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return ClaimResult{}, err
	}
	defer tx.Rollback()
	var revoked sql.NullTime
	var capacity sql.NullInt64
	var roles, workspaces []string
	err = tx.QueryRowContext(ctx, `SELECT revoked_at,capacity,roles,workspace_ids::text[] FROM agent_instances WHERE id=$1 FOR UPDATE`, in.ID).Scan(&revoked, &capacity, pq.Array(&roles), pq.Array(&workspaces))
	if err != nil || revoked.Valid {
		return ClaimResult{}, errIdentity()
	}
	if err = s.sweepTx(ctx, tx, in.ID); err != nil {
		return ClaimResult{}, err
	}
	// Same requestId returns the original lease and never a second task.
	prior, err := scanAttempt(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.instance_id=$1 AND a.claim_request_id=$2 FOR UPDATE OF a`, in.ID, req.RequestID))
	if err == nil {
		if !prior.active() || !prior.Live {
			return ClaimResult{}, errStale()
		}
		return s.leaseResult(ctx, tx, in, prior)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ClaimResult{}, err
	}
	var busy int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM dispatch_attempts WHERE instance_id=$1 AND state<>'closed'`, in.ID).Scan(&busy); err != nil {
		return ClaimResult{}, err
	}
	if busy >= int(capacity.Int64) {
		e := bErr(http.StatusTooManyRequests, "capacity_busy", notice.CapacityBusy.Text())
		e.Retryable = true
		return ClaimResult{}, &RetryAfterError{Err: e, After: s.HeartbeatEvery}
	}
	var runID, ws, role, stage, source, policyID string
	var policyRev, scopeRev int64
	var envHash string
	err = tx.QueryRowContext(ctx, `SELECT r.id,d.workspace_id,d.role,d.stage,d.source_id,d.policy_id,d.policy_revision,p.scope_revision,COALESCE(p.environment_hash,'')
 FROM agent_dispatches d JOIN runs r ON r.id=d.run_id
 JOIN execution_policies p ON p.id=d.policy_id
 JOIN agent_sources s ON s.id=d.source_id
 WHERE d.execution='delegated' AND d.instance_id=$1 AND r.status='queued' AND ((r.kind='author' AND d.stage NOT IN ('validate','release_run')) OR (r.kind='validation' AND d.stage='validate') OR (r.kind='run' AND d.stage='release_run'))
  AND p.revision=d.policy_revision AND d.stage = ANY(p.stages)
  AND d.workspace_id::text = ANY($2) AND d.role = ANY($3)
  AND s.enabled AND d.role = ANY(s.roles)
  AND ((s.scope='workspace' AND s.owner_workspace_id=d.workspace_id AND (SELECT allow_workspace_external FROM agent_policy LIMIT 1) IS NOT FALSE)
    OR (s.scope='site' AND EXISTS(SELECT 1 FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=d.workspace_id AND g.role=d.role)))
  AND r.created_at > now() - make_interval(secs => LEAST($4::float8, COALESCE((r.author_payload#>>'{budget,maxDurationMS}')::float8/1000.0, $4::float8)))
  AND NOT EXISTS (SELECT 1 FROM dispatch_attempts a WHERE a.run_id=d.run_id AND a.state<>'closed')
  `+agentaccess.ClaimProbeGate+`
 ORDER BY r.queue_seq FOR UPDATE OF r SKIP LOCKED LIMIT 1`, in.ID, pq.Array(workspaces), pq.Array(roles), s.ClaimWait.Seconds()).
		Scan(&runID, &ws, &role, &stage, &source, &policyID, &policyRev, &scopeRev, &envHash)
	if errors.Is(err, sql.ErrNoRows) {
		// commit so the sweep above (timeouts, lapsed leases) is kept
		if err = tx.Commit(); err != nil {
			return ClaimResult{}, err
		}
		return ClaimResult{RetryAfter: s.HeartbeatEvery / 2}, nil
	}
	if err != nil {
		return ClaimResult{}, err
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, `SELECT now()`).Scan(&now); err != nil {
		return ClaimResult{}, err
	}
	attemptID, leaseID := core.NewID(), core.NewID()
	info := ClaimInfo{RunID: runID, AttemptID: attemptID, LeaseID: leaseID, WorkspaceID: ws, InstanceID: in.ID, Role: role, Stage: stage}
	if adm, ok := s.Tasks.(Admitter); ok {
		if err = adm.Admit(ctx, tx, info); errors.Is(err, ErrRejected) {
			if err = tx.Commit(); err != nil {
				return ClaimResult{}, err
			}
			return ClaimResult{RetryAfter: s.HeartbeatEvery / 2}, nil
		} else if err != nil {
			return ClaimResult{}, err
		}
	}
	info.DeadlineAt = now.Add(MaxDeadline)
	info.ExpiresAt = now.Add(s.LeaseTTL)
	var gen int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(max(generation),0)+1 FROM dispatch_attempts WHERE run_id=$1`, runID).Scan(&gen); err != nil {
		return ClaimResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO dispatch_attempts(attempt_id,run_id,generation,lease_id,instance_id,state,lease_expires_at,deadline_at,claim_request_id,last_heartbeat_at)
VALUES($1,$2,$3,$4,$5,'leased',$6,$7,$8,now())`, attemptID, runID, gen, leaseID, in.ID, info.ExpiresAt, info.DeadlineAt, req.RequestID); err != nil {
		return ClaimResult{}, err
	}
	// runs.attempt_id may only be set without a manager for author Runs; the loader reads it.
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='running',started_at=now(),attempt_id=CASE WHEN kind IN ('author','validation','run') THEN $2::uuid ELSE attempt_id END WHERE id=$1 AND status='queued'`, runID, attemptID); err != nil {
		return ClaimResult{}, err
	}
	task, err := s.Tasks.Load(ctx, tx, info)
	if err != nil {
		return ClaimResult{}, err
	}
	if task.MaxDuration > 0 && task.MaxDuration < MaxDeadline {
		info.DeadlineAt = now.Add(task.MaxDuration)
	}
	if info.ExpiresAt.After(info.DeadlineAt) {
		info.ExpiresAt = info.DeadlineAt
	}
	tools := nonNil(task.AllowedTools)
	var maxCalls any
	if task.MaxToolCalls > 0 {
		maxCalls = task.MaxToolCalls
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET lease_expires_at=$2,deadline_at=$3,allowed_tools=$4,max_tool_calls=$5 WHERE attempt_id=$1`, attemptID, info.ExpiresAt, info.DeadlineAt, core.JSONText(tools), maxCalls); err != nil {
		return ClaimResult{}, err
	}
	if err = audit(ctx, tx, "bridge", in.ID, ws, "bridge.claim", "attempt", attemptID, map[string]any{"runId": runID, "generation": gen}); err != nil {
		return ClaimResult{}, err
	}
	lease := Lease{WorkspaceID: ws, RunID: runID, AttemptID: attemptID, LeaseID: leaseID, Generation: gen, InstanceID: in.ID, ExpiresAt: info.ExpiresAt.UTC(), DeadlineAt: info.DeadlineAt.UTC(),
		Role: role, Stage: stage, Execution: "delegated", PolicyRevision: policyRev, ScopeRevision: scopeRev, EnvironmentHash: envHash, Revision: task.Revision, Challenge: task.Challenge,
		AllowedTools: tools, AccountRefs: nonNil(task.AccountRefs)}
	if err = tx.Commit(); err != nil {
		return ClaimResult{}, err
	}
	return ClaimResult{Lease: &lease, Task: task.Payload}, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// leaseResult rebuilds the response of an already granted claim.
func (s *Service) leaseResult(ctx context.Context, tx *sql.Tx, in Instance, a attempt) (ClaimResult, error) {
	var policyRev, scopeRev int64
	var envHash string
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(d.policy_revision,0),COALESCE(p.scope_revision,0),COALESCE(p.environment_hash,'') FROM agent_dispatches d LEFT JOIN execution_policies p ON p.id=d.policy_id WHERE d.run_id=$1`, a.RunID).Scan(&policyRev, &scopeRev, &envHash)
	info := ClaimInfo{RunID: a.RunID, AttemptID: a.ID, LeaseID: a.LeaseID, WorkspaceID: a.WorkspaceID, InstanceID: in.ID, Role: a.Role, Stage: a.Stage, ExpiresAt: a.Expires.Time, DeadlineAt: a.Deadline.Time}
	task, err := s.Tasks.Load(ctx, tx, info)
	if err != nil {
		return ClaimResult{}, err
	}
	l := Lease{WorkspaceID: a.WorkspaceID, RunID: a.RunID, AttemptID: a.ID, LeaseID: a.LeaseID, Generation: a.Generation, InstanceID: in.ID, ExpiresAt: a.Expires.Time.UTC(), DeadlineAt: a.Deadline.Time.UTC(),
		Role: a.Role, Stage: a.Stage, Execution: "delegated", PolicyRevision: policyRev, ScopeRevision: scopeRev, EnvironmentHash: envHash, Revision: task.Revision, Challenge: task.Challenge,
		AllowedTools: nonNil(a.Tools), AccountRefs: nonNil(task.AccountRefs)}
	if err = tx.Commit(); err != nil {
		return ClaimResult{}, err
	}
	return ClaimResult{Lease: &l, Task: task.Payload}, nil
}

func (a attempt) lease() Lease {
	return Lease{WorkspaceID: a.WorkspaceID, RunID: a.RunID, AttemptID: a.ID, LeaseID: a.LeaseID, Generation: a.Generation, InstanceID: a.InstanceID, Role: a.Role, Stage: a.Stage,
		Execution: "delegated", ExpiresAt: a.Expires.Time.UTC(), DeadlineAt: a.Deadline.Time.UTC(), AllowedTools: nonNil(a.Tools), PolicyRevision: a.PolicyRevision}
}

// ---- heartbeat ----

type HeartbeatRequest struct {
	LeaseID        string          `json:"leaseId"`
	Generation     int             `json:"generation"`
	Progress       json.RawMessage `json:"progress"`
	CompletedSteps []string        `json:"completedSteps"`
	RemoteTaskID   string          `json:"remoteTaskId"`
}

type HeartbeatResult struct {
	ExpiresAt       time.Time `json:"expiresAt"`
	DeadlineAt      time.Time `json:"deadlineAt"`
	CancelRequested bool      `json:"cancelRequested"`
	ServerTime      time.Time `json:"serverTime"`
}

// Heartbeat renews the lease up to the hard deadline. A cancelling attempt
// answers cancelRequested without extending anything.
func (s *Service) Heartbeat(ctx context.Context, in Instance, attemptID string, req HeartbeatRequest) (HeartbeatResult, error) {
	if len(req.Progress) > 8<<10 || len(req.CompletedSteps) > 256 || len(req.RemoteTaskID) > 256 {
		return HeartbeatResult{}, errInvalid(notice.HeartbeatTooLarge.Text())
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return HeartbeatResult{}, err
	}
	defer tx.Rollback()
	a, err := lockAttempt(ctx, tx, in, attemptID)
	if err != nil {
		return HeartbeatResult{}, err
	}
	if !a.triple(req.LeaseID, req.Generation) {
		return HeartbeatResult{}, errStale()
	}
	if a.State == "cancelling" {
		return HeartbeatResult{ExpiresAt: a.Expires.Time.UTC(), DeadlineAt: a.Deadline.Time.UTC(), CancelRequested: true, ServerTime: time.Now().UTC()}, nil
	}
	if a.active() && a.Live {
		if gone, gerr := runCancelled(ctx, tx, a); gerr != nil {
			return HeartbeatResult{}, gerr
		} else if gone {
			if err = markCancelling(ctx, tx, a, "run_cancelled"); err != nil {
				return HeartbeatResult{}, err
			}
			if err = tx.Commit(); err != nil {
				return HeartbeatResult{}, err
			}
			return HeartbeatResult{ExpiresAt: a.Expires.Time.UTC(), DeadlineAt: a.Deadline.Time.UTC(), CancelRequested: true, ServerTime: time.Now().UTC()}, nil
		}
	}
	if err = requireLive(ctx, tx, a, req.LeaseID, req.Generation); err != nil {
		return HeartbeatResult{}, err
	}
	progress, _ := json.Marshal(map[string]any{"progress": req.Progress, "completedSteps": req.CompletedSteps})
	var expires, deadline time.Time
	err = tx.QueryRowContext(ctx, `UPDATE dispatch_attempts SET state='running',lease_expires_at=LEAST(now()+make_interval(secs=>$2),deadline_at),last_heartbeat_at=now(),
 progress=$3,remote_task_id=COALESCE(NULLIF($4,''),remote_task_id) WHERE attempt_id=$1 RETURNING lease_expires_at,deadline_at`,
		a.ID, s.LeaseTTL.Seconds(), string(progress), req.RemoteTaskID).Scan(&expires, &deadline)
	if err != nil {
		return HeartbeatResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE agent_instances SET last_seen_at=now() WHERE id=$1`, in.ID); err != nil {
		return HeartbeatResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return HeartbeatResult{}, err
	}
	return HeartbeatResult{ExpiresAt: expires.UTC(), DeadlineAt: deadline.UTC(), ServerTime: time.Now().UTC()}, nil
}

// ---- release ----

type ReleaseRequest struct {
	LeaseID    string `json:"leaseId"`
	Generation int    `json:"generation"`
	Stopped    bool   `json:"stopped"`
	Cleanup    string `json:"cleanup"`
}

type ReleaseResult struct {
	AttemptID string `json:"attemptId"`
	State     string `json:"state"`
	Outcome   string `json:"outcome"`
}

// Release lets the Bridge hand the lease back. A cancelling attempt closes as
// cancelled; anything else as failed. A closed attempt replays its outcome.
func (s *Service) Release(ctx context.Context, in Instance, attemptID string, req ReleaseRequest) (ReleaseResult, error) {
	if req.Cleanup != "clean" && req.Cleanup != "partial" && req.Cleanup != "failed" {
		return ReleaseResult{}, errInvalid(notice.CleanupInvalid.Text())
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return ReleaseResult{}, err
	}
	defer tx.Rollback()
	a, err := lockAttempt(ctx, tx, in, attemptID)
	if err != nil {
		return ReleaseResult{}, err
	}
	if !a.triple(req.LeaseID, req.Generation) {
		return ReleaseResult{}, errStale()
	}
	if a.State == "closed" {
		return ReleaseResult{AttemptID: a.ID, State: "closed", Outcome: a.Outcome.String}, nil
	}
	if !req.Stopped {
		return ReleaseResult{}, errInvalid(notice.WorkNotStopped.Text())
	}
	outcome, runStatus := "failed", "failed"
	if a.State == "cancelling" {
		outcome, runStatus = "cancelled", "cancelled"
	}
	if err = closeAttempt(ctx, tx, a, outcome, runStatus, "released:"+req.Cleanup); err != nil {
		return ReleaseResult{}, err
	}
	if err = s.refreshPlans(ctx, tx, []string{a.RunID}); err != nil {
		return ReleaseResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return ReleaseResult{}, err
	}
	return ReleaseResult{AttemptID: a.ID, State: "closed", Outcome: outcome}, nil
}

// closeAttempt settles an attempt once; the Run only moves out of a live state
// so a Run already cancelled or finished is never overwritten.
func closeAttempt(ctx context.Context, tx *sql.Tx, a attempt, outcome, runStatus, why string) error {
	res, err := tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome=$2,closed_at=now() WHERE attempt_id=$1 AND state<>'closed'`, a.ID, outcome)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	seat := "cancelled"
	if outcome == "succeeded" {
		seat = "submitted"
	} else if outcome == "timed_out" {
		seat = "timed_out"
	}
	if err = releaseSeat(ctx, tx, a.RunID, seat); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=$2,finished_at=now(),error=CASE WHEN $2='failed' THEN $3 ELSE error END WHERE id=$1 AND status IN ('running','cancelling','collecting')`, a.RunID, runStatus, why); err != nil {
		return err
	}
	return audit(ctx, tx, "bridge", a.InstanceID, a.WorkspaceID, "bridge.close", "attempt", a.ID, map[string]any{"outcome": outcome, "why": why})
}

// ---- reconcile ----

type ReconcileRef struct {
	AttemptID  string `json:"attemptId"`
	LeaseID    string `json:"leaseId"`
	Generation int    `json:"generation"`
	SubmitID   string `json:"submitId"`
}

type ReconcileRequest struct {
	Attempts []ReconcileRef `json:"attempts"`
}

type SubmitRef struct {
	SubmitID  string `json:"submitId"`
	ReceiptID string `json:"receiptId"`
	State     string `json:"state"`
}

type ReconcileItem struct {
	AttemptID string     `json:"attemptId"`
	State     string     `json:"state"`
	Action    string     `json:"action"` // continue | stop | none
	Submit    *SubmitRef `json:"submit"`
}

type ReconcileResult struct {
	Items []ReconcileItem `json:"items"`
}

// Reconcile answers where each of the caller's own attempts stands. It never
// hands out new work and never touches another identity's history.
func (s *Service) Reconcile(ctx context.Context, in Instance, req ReconcileRequest) (ReconcileResult, error) {
	if len(req.Attempts) == 0 || len(req.Attempts) > 64 {
		return ReconcileResult{}, errInvalid(notice.AttemptsCountInvalid.Text())
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return ReconcileResult{}, err
	}
	defer tx.Rollback()
	out := ReconcileResult{Items: []ReconcileItem{}}
	for _, ref := range req.Attempts {
		a, err := lockAttempt(ctx, tx, in, ref.AttemptID)
		if err != nil {
			if agentaccess.CodeOf(err) == "not_found" {
				out.Items = append(out.Items, ReconcileItem{AttemptID: ref.AttemptID, State: "unknown", Action: "stop"})
				continue
			}
			return ReconcileResult{}, err
		}
		item := ReconcileItem{AttemptID: a.ID, State: a.State, Action: "none"}
		switch {
		case a.State == "closed":
			if a.SubmitID.Valid && (ref.SubmitID == "" || ref.SubmitID == a.SubmitID.String) {
				var stored struct {
					ReceiptID string `json:"receiptId"`
					State     string `json:"state"`
				}
				_ = json.Unmarshal(a.Result, &stored)
				item.Submit = &SubmitRef{SubmitID: a.SubmitID.String, ReceiptID: stored.ReceiptID, State: stored.State}
			}
		case a.State == "cancelling" || a.State == "reconciling" || a.State == "collecting":
			item.Action = "stop"
		case a.active() && a.triple(ref.LeaseID, ref.Generation) && a.Live && a.BeforeDeadline:
			ok, err := authorized(ctx, tx, a)
			if err != nil {
				return ReconcileResult{}, err
			}
			if gone, gerr := runCancelled(ctx, tx, a); gerr != nil {
				return ReconcileResult{}, gerr
			} else if gone {
				ok = false
			}
			if ok {
				item.Action = "continue"
			} else {
				if err = markCancelling(ctx, tx, a, "grant_revoked"); err != nil {
					return ReconcileResult{}, err
				}
				item.State, item.Action = "cancelling", "stop"
			}
		default:
			item.Action = "stop"
			if a.active() {
				if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='reconciling' WHERE attempt_id=$1`, a.ID); err != nil {
					return ReconcileResult{}, err
				}
				item.State = "reconciling"
			}
		}
		out.Items = append(out.Items, item)
	}
	if err = tx.Commit(); err != nil {
		return ReconcileResult{}, err
	}
	return out, nil
}

// ---- sweep ----

// Sweep moves overdue work forward: lease expiry becomes reconciling, the hard
// deadline closes an attempt as timed_out, and unclaimed delegated Runs past the
// wait limit time out. It is safe to run concurrently and from any caller.
func (s *Service) Sweep(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.sweepTx(ctx, tx, ""); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) sweepTx(ctx context.Context, tx *sql.Tx, instance string) error {
	var scope any
	if instance != "" {
		scope = instance
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='reconciling' WHERE state IN ('leased','running') AND lease_expires_at<=now() AND deadline_at>now() AND corgi_operation_key IS NULL AND ($1::uuid IS NULL OR instance_id=$1::uuid)`, scope); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome='timed_out',closed_at=now()
 WHERE state IN ('leased','running','reconciling','cancelling') AND deadline_at<=now() AND corgi_operation_key IS NULL AND ($1::uuid IS NULL OR instance_id=$1::uuid) RETURNING run_id`, scope)
	if err != nil {
		return err
	}
	var runs []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		runs = append(runs, id)
	}
	rows.Close()
	if len(runs) > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=CASE WHEN status='cancelling' THEN 'cancelled' ELSE 'timed_out' END,finished_at=now(),error=CASE WHEN status='cancelling' THEN error ELSE 'bridge attempt exceeded its deadline' END
 WHERE id=ANY($1::uuid[]) AND status IN ('running','cancelling','collecting')`, pq.Array(runs)); err != nil {
			return err
		}
		if err = s.refreshPlans(ctx, tx, runs); err != nil {
			return err
		}
	}
	// Unclaimed external work (Bridge-bound or MCP-pulled) fails after the wait
	// limit or its own budget, whichever is shorter, with a user-readable reason.
	_, err = tx.ExecContext(ctx, `UPDATE runs r SET status='timed_out',finished_at=now(),cancellation_reason='agent_unclaimed',
 error=$3
 FROM agent_dispatches d WHERE d.run_id=r.id AND d.source_kind='external' AND r.status='queued'
 AND r.created_at<=now()-make_interval(secs=>LEAST($1::float8, COALESCE((r.author_payload#>>'{budget,maxDurationMS}')::float8/1000.0, $1::float8)))
 AND ($2::uuid IS NULL OR d.instance_id=$2::uuid)`, s.ClaimWait.Seconds(), scope, notice.AgentUnclaimed.Text().Message)
	if err != nil {
		return err
	}
	// Seat leases of finished, cancelled or closed work are reclaimed even when
	// the Bridge never reports back (offline, revoked, hard deadline).
	if _, err = tx.ExecContext(ctx, `UPDATE agent_browser_leases l SET state='closing'
 FROM agent_tokens t, runs r
 WHERE t.id=l.token_id AND t.seat AND r.id=l.author_run_id AND NOT l.reclaimed AND l.state IN ('opening','ready')
 AND (r.status<>'running' OR EXISTS(SELECT FROM external_author_claims c JOIN dispatch_attempts da ON da.attempt_id=c.attempt_id WHERE c.run_id=r.id AND da.state='closed'))`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE external_author_claims c SET state='timed_out' FROM agent_tokens t, dispatch_attempts da
 WHERE t.id=c.token_id AND t.seat AND da.attempt_id=c.attempt_id AND da.state='closed' AND c.state='active'`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE agent_tokens t SET revoked_at=now() WHERE t.seat AND t.revoked_at IS NULL
 AND EXISTS(SELECT FROM external_author_claims c WHERE c.token_id=t.id AND c.state<>'active')`)
	return err
}
