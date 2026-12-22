package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
	"github.com/whippet/whippet/services/server/internal/core"
)

// Dispatcher sends author Runs routed to the Corgi source to the workspace's
// own subproject (AA-13). One Run has at most one open attempt; the attempt row
// holds the stable messageId, the frozen input and the progress record, written
// before the request goes out. After exposure, only a task lookup is safe.
//
// Existing tasks use only their frozen child, source version and alias.
type Dispatcher struct {
	claim     *dispatchClaim
	scheduler *scheduler
	// SendSlots bounds concurrent sends per replica, independently of project capacity.
	SendSlots int
	DB        *sql.DB
	Runtime   DispatchRuntime
	Tasks     TaskLoader
	// Applier turns a completed candidate into the Run's result. Nil keeps the
	// output on the attempt and leaves the Run in collecting.
	Applier ResultApplier
	// BuildInput shapes the single object sent to the agent. Nil sends
	// {"task": "<role>/<stage>", "context": <fixed task snapshot>}.
	BuildInput  func(role, stage string, payload json.RawMessage) any
	MaxDeadline time.Duration
	SendTimeout time.Duration
	// ResumeAfter is how long an unfinished send stays claimed by one process.
	ResumeAfter time.Duration
	Now         func() time.Time
}

type DispatchLease interface {
	SendMessage(context.Context, string, corgisdk.Object) (*RemoteTask, error)
	Snapshot(context.Context, Progress, bool) (*RemoteTask, error)
}

type DispatchRuntime interface {
	Acquire(ctx context.Context, workspaceID string, p Progress) (DispatchLease, error)
}

// RunRef identifies the attempt for the task loader and the result applier.
type RunRef struct {
	RunID, AttemptID, LeaseID, WorkspaceID, Role, Stage string
	DeadlineAt                                          time.Time
}

// Task is the fixed snapshot of one Run, as every other source receives it.
type Task struct {
	Payload      json.RawMessage
	AllowedTools []string
	AccountRefs  []string
	MaxDuration  time.Duration
}

type TaskLoader interface {
	Load(ctx context.Context, tx *sql.Tx, ref RunRef) (Task, error)
}

type ResultApplier interface {
	Apply(ctx context.Context, tx *sql.Tx, ref RunRef, output json.RawMessage) error
}

// ErrTaskRejected is what a TaskLoader returns when it already recorded the
// refusal of the Run (intent policy) in the transaction: the transaction commits
// and no attempt is opened.
var ErrTaskRejected = errors.New("corgi: task rejected before dispatch")

// UnavailableError carries the public reason of an alias that cannot take work.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return "corgi: alias unavailable: " + e.Reason }
func (e *UnavailableError) Unwrap() error { return ErrSubprojectUnavailable }

type subprojectRuntime struct{ m *Subprojects }

// NewDispatchRuntime adapts the AA-12 subproject manager.
func NewDispatchRuntime(m *Subprojects) DispatchRuntime { return subprojectRuntime{m} }

func (r subprojectRuntime) Acquire(ctx context.Context, ws string, p Progress) (DispatchLease, error) {
	link, err := r.m.links.Read(ctx, r.m.db, ws)
	if err != nil {
		return nil, err
	}
	if p.SourceVersion <= 0 || p.ProjectID == "" || link.SourceID != p.SourceID || link.CreateKey != p.LinkID || link.ProjectID != p.ProjectID || link.ExternalProjectID != p.ExternalProjectID || p.ExternalProjectID != ExternalProjectID(ws) {
		return nil, errPrincipal
	}
	// An exposed send without a task ID still needs recovery by message ID.
	newSend := p.TaskID == "" && !p.Exposed
	if newSend && link.Status != LinkPartial && link.Status != LinkAvailable {
		return nil, &UnavailableError{Reason: link.Status}
	}
	if newSend && link.Status == LinkPartial {
		for _, alias := range link.Runtime.Aliases {
			if alias.Name == p.Alias && !alias.Available {
				return nil, &UnavailableError{Reason: firstNonEmpty(alias.Reason, LinkUnavailable)}
			}
		}
	}
	sc, _, err := r.m.clientForVersion(ctx, p.SourceID, p.SourceVersion)
	if err != nil {
		return nil, err
	}
	return resolveAgent(ctx, sc, p.ProjectID, p.Alias, newSend)
}

var errPrincipal = errors.New(ReasonPrincipal)

// AttemptView is what queries return.
type AttemptView struct {
	RunID     string    `json:"runId"`
	AttemptID string    `json:"attemptId,omitempty"`
	State     string    `json:"state,omitempty"`
	Outcome   string    `json:"outcome,omitempty"`
	Progress  Progress  `json:"progress"`
	Deadline  time.Time `json:"deadlineAt,omitempty"`
	// Blocked is set when the next step needs a Corgi path that does not exist.
	Blocked *BlockedError `json:"-"`
}

func (d *Dispatcher) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}

func (d *Dispatcher) maxDeadline() time.Duration {
	if d.MaxDeadline > 0 {
		return d.MaxDeadline
	}
	return 30 * time.Minute
}

func (d *Dispatcher) resumeAfter() time.Duration {
	if d.ResumeAfter > 0 {
		return d.ResumeAfter
	}
	return 6 * time.Second
}

func (d *Dispatcher) input(role, stage string, payload json.RawMessage) any {
	if d.BuildInput != nil {
		return d.BuildInput(role, stage, payload)
	}
	key := "candidate"
	if role == "workspace-setup" {
		key = "proposal"
	}
	instruction := fmt.Sprintf("%s/%s. Use only the supplied snapshot. No tools or MCP calls. Return one JSON object with the sole key %q containing the complete Whippet submission object, including message.", role, stage, key)
	return map[string]any{"task": instruction, "context": payload}
}

// ---- storage ----------------------------------------------------------------

type attemptRow struct {
	ID, RunID, State, Outcome, Workspace, Role, Stage string
	Deadline                                          time.Time
	P                                                 Progress
}

func (a attemptRow) ref() RunRef {
	return RunRef{RunID: a.RunID, AttemptID: a.ID, WorkspaceID: a.Workspace, Role: a.Role, Stage: a.Stage, DeadlineAt: a.Deadline}
}

func (a attemptRow) view() AttemptView {
	return AttemptView{RunID: a.RunID, AttemptID: a.ID, State: a.State, Outcome: a.Outcome, Progress: a.P, Deadline: a.Deadline}
}

const attemptSelect = `SELECT a.attempt_id,a.run_id,a.state,COALESCE(a.outcome,''),d.workspace_id,d.role,COALESCE(d.stage,''),COALESCE(a.deadline_at,now()),COALESCE(a.progress->'corgi','{}'::jsonb)
 FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id AND d.source_kind='corgi' `

func scanAttemptRow(row interface{ Scan(...any) error }) (attemptRow, error) {
	var a attemptRow
	var raw []byte
	if err := row.Scan(&a.ID, &a.RunID, &a.State, &a.Outcome, &a.Workspace, &a.Role, &a.Stage, &a.Deadline, &raw); err != nil {
		return a, err
	}
	return a, json.Unmarshal(raw, &a.P)
}

func saveProgress(ctx context.Context, tx *sql.Tx, attemptID string, p Progress) error {
	_, err := tx.ExecContext(ctx, `UPDATE dispatch_attempts SET progress=jsonb_build_object('corgi',$2::jsonb),remote_task_id=NULLIF($3,''),last_heartbeat_at=now() WHERE attempt_id=$1`,
		attemptID, core.JSONText(p), p.TaskID)
	return err
}

func recordAudit(ctx context.Context, tx *sql.Tx, ws, action, target string, detail map[string]any) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO agent_audit(actor_kind,actor_id,workspace_id,action,target_type,target_id,detail) VALUES('corgi','dispatcher',$1,$2,'attempt',$3,$4::jsonb)`,
		ws, action, target, core.JSONText(detail))
	return err
}

// latest returns the newest attempt of a Run.
func (d *Dispatcher) latest(ctx context.Context, q core.QueryDB, runID string, lock bool) (attemptRow, error) {
	suffix := ` WHERE a.run_id=$1 ORDER BY a.generation DESC LIMIT 1`
	if lock {
		suffix = ` WHERE a.attempt_id=(SELECT attempt_id FROM dispatch_attempts WHERE run_id=$1 ORDER BY generation DESC LIMIT 1) FOR UPDATE OF a`
	}
	a, err := scanAttemptRow(q.QueryRowContext(ctx, attemptSelect+suffix, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return a, core.ErrNotFound
	}
	return a, err
}

// Dispatch prepares and sends one queued Run. A Run that already has an attempt
// returns that attempt without sending again.
func (d *Dispatcher) Dispatch(ctx context.Context, runID string) (AttemptView, error) {
	att, view, err := d.prepare(ctx, runID)
	if err != nil || att == nil {
		return view, err
	}
	return d.advance(ctx, att.ID)
}

// Tick advances Corgi work: deadlines, newly queued Runs, then sends that were
// interrupted (process restart, 429 wait, unknown result).
func (d *Dispatcher) Tick(ctx context.Context) error {
	var errs []error
	ids, err := d.ids(ctx, `SELECT a.attempt_id FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id AND d.source_kind='corgi'
 WHERE a.state IN ('leased','running') AND a.deadline_at < now() LIMIT 20`)
	errs = append(errs, err)
	for _, id := range ids {
		_, err := d.advance(ctx, id)
		errs = append(errs, err)
	}
	// Cancel requests and revoked authority reach attempts that are already open.
	stops, err := d.ids(ctx, stopSQL)
	errs = append(errs, err)
	for _, item := range stops {
		run, reason, _ := strings.Cut(item, "|")
		_, err := d.Cancel(ctx, run, reason)
		if _, blocked := IsBlocked(err); !blocked {
			errs = append(errs, err)
		}
	}
	runs, err := d.ids(ctx, `SELECT r.id FROM runs r JOIN agent_dispatches d ON d.run_id=r.id WHERE d.source_kind='corgi' AND d.execution='managed' AND r.kind='author' AND r.status='queued'
 AND NOT EXISTS(SELECT 1 FROM dispatch_attempts a WHERE a.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM dispatch_attempts a JOIN agent_dispatches busy ON busy.run_id=a.run_id
 WHERE a.corgi_operation_key IS NOT NULL AND a.state<>'closed' AND busy.workspace_id=d.workspace_id AND busy.source_id=d.source_id) ORDER BY r.queue_seq LIMIT 10`)
	errs = append(errs, err)
	for _, id := range runs {
		_, err := d.Dispatch(ctx, id)
		errs = append(errs, err)
	}
	pending, err := d.ids(ctx, `SELECT a.run_id FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id AND d.source_kind='corgi'
 WHERE a.state IN ('running','cancelling') AND a.remote_task_id IS NOT NULL
 AND COALESCE(a.progress#>>'{corgi,phase}','') <> 'reconciling'
 AND a.corgi_operation_key IS NOT NULL AND a.corgi_due<=now() AND a.lease_expires_at<=now()
 ORDER BY a.last_heartbeat_at LIMIT 20`)
	errs = append(errs, err)
	for _, id := range pending {
		_, err := d.Query(ctx, id)
		errs = append(errs, err)
	}
	errs = append(errs, d.ResumeStale(ctx))
	return errors.Join(errs...)
}

func (d *Dispatcher) ids(ctx context.Context, q string) ([]string, error) {
	rows, err := d.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (d *Dispatcher) update(ctx context.Context, attemptID string, fn func(*Progress)) (AttemptView, error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	a, err := d.lockClaim(ctx, tx, attemptID)
	if err != nil {
		return AttemptView{}, err
	}
	if a.State == "closed" {
		return a.view(), nil
	}
	previous, status := a.P.Reason, a.P.HTTPStatus
	fn(&a.P)
	if a.P.CancelIntent != "" && a.P.CancelLookup && (previous != a.P.Reason || status != a.P.HTTPStatus) {
		if err = recordStop(ctx, tx, &a, a.P.Reason); err != nil {
			return AttemptView{}, err
		}
	}
	state := a.State
	if a.P.Phase == PhaseReconciling {
		state = "reconciling"
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET error=$2 WHERE id=$1 AND status IN ('running','cancelling')`, a.RunID, a.P.Reason); err != nil {
			return AttemptView{}, err
		}
		if err = recordAudit(ctx, tx, a.Workspace, "corgi.reconciliation_required", a.ID, map[string]any{"taskId": a.P.TaskID, "reason": a.P.Reason, "traceId": a.P.TraceID, "status": a.P.HTTPStatus}); err != nil {
			return AttemptView{}, err
		}
	}
	if a.P.CancelIntent != "" {
		state = "cancelling"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state=$2 WHERE attempt_id=$1`, a.ID, state); err != nil {
		return AttemptView{}, err
	}
	if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
		return AttemptView{}, err
	}
	if err = d.commitClaim(ctx, tx); err != nil {
		return AttemptView{}, err
	}
	a.State = state
	return a.view(), nil
}

// RefuseCredentials and RefuseEvidence are the answers for the paths Corgi
// cannot serve: no secret channel to a verified executor (G4).
func RefuseCredentials() error { return &BlockedError{Gap: GapG4, Reason: ReasonCredentialsBlocked} }
func RefuseEvidence() error    { return &BlockedError{Gap: GapG4, Reason: ReasonEvidenceBlocked} }

const stopSQL = `SELECT a.run_id||'|'||CASE WHEN r.cancel_requested OR r.status='cancelling' THEN 'run_cancelled' ELSE 'grant_revoked' END
 FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id AND d.source_kind='corgi' JOIN runs r ON r.id=a.run_id
 WHERE a.corgi_operation_key IS NOT NULL AND a.state<>'closed' AND (a.progress#>>'{corgi,phase}'<>'reconciling' OR a.remote_task_id IS NOT NULL) AND (a.progress#>>'{corgi,cancelIntent}') IS NULL AND (r.cancel_requested OR r.status='cancelling' OR NOT EXISTS(
  SELECT 1 FROM role_assignments ra JOIN agent_sources s ON s.id=ra.source_id AND s.id=d.source_id
  WHERE ra.workspace_id=d.workspace_id AND ra.role=d.role AND ra.state='assigned' AND s.enabled AND s.current_version=d.source_version AND d.role=ANY(s.roles)
   AND EXISTS(SELECT 1 FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=d.workspace_id AND g.role=d.role))) LIMIT 20`
