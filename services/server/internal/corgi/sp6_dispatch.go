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
// Existing tasks use only their frozen child, source version and requirement.
type Dispatcher struct {
	DB      *sql.DB
	Runtime DispatchRuntime
	Tasks   TaskLoader
	// Applier turns a completed candidate into the Run's result. Nil keeps the
	// output on the attempt and leaves the Run in collecting.
	Applier ResultApplier
	// Requirements maps a role to the Corgi requirement name. Nil uses the role
	// name, which is the Manifest's requirement name.
	Requirements map[string]string
	// BuildInput shapes the single object sent to the agent. Nil sends
	// {"task": "<role>/<stage>", "context": <fixed task snapshot>}.
	BuildInput  func(role, stage string, payload json.RawMessage) any
	MaxDeadline time.Duration
	SendTimeout time.Duration
	// ResumeAfter is how long an unfinished send stays claimed by one process.
	ResumeAfter time.Duration
	Now         func() time.Time
}

// Binding is the assignment of one requirement at one moment.
type Binding struct {
	ID       string
	Revision int64
}

// DispatchLease is one open reference to the workspace's subproject.
type DispatchLease interface {
	// Binding re-reads the live Status. Anything but an available requirement
	// returns an error wrapping ErrSubprojectUnavailable.
	Binding(ctx context.Context, requirement string) (Binding, error)
	Invoke(ctx context.Context, requirement string, req corgisdk.SendMessageRequest) (*corgisdk.Task, error)
	Snapshot(ctx context.Context, p Progress, cancel bool) (*corgisdk.Task, error)
	Release()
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

// UnavailableError carries the public reason of a requirement that cannot take work.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return "corgi: requirement unavailable: " + e.Reason }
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
	if p.TaskID == "" && link.Status != LinkPartial && link.Status != LinkAvailable {
		return nil, ErrSubprojectUnavailable
	}
	sc, _, err := r.m.clientForVersion(ctx, p.SourceID, p.SourceVersion)
	if err != nil {
		return nil, err
	}
	sub, err := sc.Open(ctx, p.ExternalProjectID)
	if err != nil {
		return nil, err
	}
	detail, err := sub.Status(ctx)
	if err != nil || detail.ID != p.ProjectID {
		sub.Close()
		if err != nil {
			return nil, err
		}
		return nil, errPrincipal
	}
	return sdkLease{sub, detail}, nil
}

var errPrincipal = errors.New(ReasonPrincipal)

type sdkLease struct {
	sub    *corgisdk.Subproject
	detail *corgisdk.SubprojectDetail
}

func (l sdkLease) Release() { l.sub.Close() }
func (l sdkLease) Snapshot(ctx context.Context, p Progress, cancel bool) (*corgisdk.Task, error) {
	if cancel {
		return l.sub.CancelTask(ctx, p.Requirement, p.TaskID)
	}
	return l.sub.GetTask(ctx, p.Requirement, p.TaskID)
}

func (l sdkLease) Binding(ctx context.Context, name string) (Binding, error) {
	d := l.detail
	switch d.Status {
	case "UNAVAILABLE", "SUSPENDED", "ARCHIVED", "PENDING_CONFIGURATION":
		return Binding{}, &UnavailableError{Reason: d.Status}
	}
	for _, a := range d.Agents {
		if a.Name == name {
			if !a.Available || a.BindingID == "" || a.BindingRevision < 1 {
				return Binding{}, &UnavailableError{Reason: firstNonEmpty(a.Reason, "not_available")}
			}
			return Binding{ID: a.BindingID, Revision: a.BindingRevision}, nil
		}
	}
	return Binding{}, &UnavailableError{Reason: "agent_not_configured"}
}

func (l sdkLease) Invoke(ctx context.Context, name string, req corgisdk.SendMessageRequest) (*corgisdk.Task, error) {
	return l.sub.Invoke(ctx, name, req)
}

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

func (d *Dispatcher) requirement(role string) string {
	if n := d.Requirements[role]; n != "" {
		return n
	}
	return role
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
	return 30 * time.Second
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

// ---- prepare ----------------------------------------------------------------

type refusal struct{ reason, gap string }

// prepare locks the Run, applies every refusal rule and stores the attempt.
// The result is nil when nothing is left to send: the Run was refused, or it
// already has an attempt (replay returns that attempt unchanged).
func (d *Dispatcher) prepare(ctx context.Context, runID string) (*attemptRow, AttemptView, error) {
	if !core.ValidID(runID) {
		return nil, AttemptView{RunID: runID}, core.ErrNotFound
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, AttemptView{}, err
	}
	defer tx.Rollback()
	var status, kind, ws, role, stage, source, execution, sourceKind string
	var version int
	err = tx.QueryRowContext(ctx, `SELECT r.status,r.kind,d.workspace_id,d.role,COALESCE(d.stage,''),d.source_id,d.source_version,d.source_kind,d.execution
 FROM runs r JOIN agent_dispatches d ON d.run_id=r.id WHERE r.id=$1 FOR UPDATE OF r`, runID).Scan(&status, &kind, &ws, &role, &stage, &source, &version, &sourceKind, &execution)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, AttemptView{RunID: runID}, core.ErrNotFound
	}
	if err != nil {
		return nil, AttemptView{}, err
	}
	if sourceKind != "corgi" || kind != "author" {
		return nil, AttemptView{RunID: runID}, fmt.Errorf("%w: %s", core.ErrInvalid, ReasonWrongSource)
	}
	if prior, err := d.latest(ctx, tx, runID, false); err == nil {
		return nil, prior.view(), nil
	} else if !errors.Is(err, core.ErrNotFound) {
		return nil, AttemptView{}, err
	}
	if status != "queued" {
		return nil, AttemptView{RunID: runID}, core.ErrConflict
	}
	attemptID, leaseID := core.NewID(), core.NewID()
	ref := RunRef{RunID: runID, AttemptID: attemptID, LeaseID: leaseID, WorkspaceID: ws, Role: role, Stage: stage}
	p := Progress{Requirement: d.requirement(role), MessageID: "whippet-" + attemptID, Phase: PhasePrepared, SourceID: source, SourceVersion: version,
		Executor: Executor{Gap: GapG4}}
	now := d.now()
	ref.DeadlineAt = now.Add(d.maxDeadline())

	var why *refusal
	var task Task
	switch {
	case execution != "managed":
		// A Corgi task cannot prove which Bridge individual ran it (G4).
		why = &refusal{ReasonEvidenceBlocked, GapG4}
	default:
		why, err = d.authority(ctx, tx, ws, role, source, &p)
		if err != nil {
			return nil, AttemptView{}, err
		}
	}
	inserted := false
	if why == nil {
		inserted = true
		// Same order as a Bridge claim: the attempt and the running Run exist
		// before the task snapshot is built, because the snapshot reads them.
		if err = d.insertAttempt(ctx, tx, ref, "leased", "", p); err != nil {
			return nil, AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='running',started_at=now(),attempt_id=$2 WHERE id=$1 AND status='queued'`, runID, attemptID); err != nil {
			return nil, AttemptView{}, err
		}
		if task, err = d.Tasks.Load(ctx, tx, ref); errors.Is(err, ErrTaskRejected) {
			return nil, AttemptView{RunID: runID}, tx.Commit()
		} else if err != nil {
			return nil, AttemptView{}, err
		}
		switch {
		case len(task.AllowedTools) > 0:
			// Whippet tools reach the agent through a grant Corgi cannot consume (G3).
			why = &refusal{ReasonToolsBlocked, GapG3}
		case len(task.AccountRefs) > 0:
			why = &refusal{ReasonCredentialsBlocked, GapG4}
		}
		if task.MaxDuration > 0 && task.MaxDuration < d.maxDeadline() {
			ref.DeadlineAt = now.Add(task.MaxDuration)
		}
	}
	if why != nil {
		p.Phase, p.Reason, p.Gap = PhaseRefused, why.reason, why.gap
		if !inserted {
			err = d.insertAttempt(ctx, tx, ref, "closed", "failed", p)
		} else {
			err = saveProgress(ctx, tx, attemptID, p)
			if err == nil {
				_, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome='failed',closed_at=now() WHERE attempt_id=$1`, attemptID)
			}
		}
		if err != nil {
			return nil, AttemptView{}, err
		}
		if err = failRun(ctx, tx, runID, why.reason); err != nil {
			return nil, AttemptView{}, err
		}
		if err = recordAudit(ctx, tx, ws, "corgi.dispatch_refused", attemptID, map[string]any{"runId": runID, "reason": why.reason, "gap": why.gap}); err != nil {
			return nil, AttemptView{}, err
		}
		if err = tx.Commit(); err != nil {
			return nil, AttemptView{}, err
		}
		return nil, attemptRow{ID: attemptID, RunID: runID, State: "closed", Outcome: "failed", P: p, Deadline: ref.DeadlineAt}.view(), nil
	}
	if p.Input, err = json.Marshal(d.input(role, stage, task.Payload)); err != nil {
		return nil, AttemptView{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET lease_expires_at=$2,deadline_at=$2 WHERE attempt_id=$1`, attemptID, ref.DeadlineAt); err != nil {
		return nil, AttemptView{}, err
	}
	if err = saveProgress(ctx, tx, attemptID, p); err != nil {
		return nil, AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, ws, "corgi.dispatch_prepared", attemptID, map[string]any{"runId": runID, "requirement": p.Requirement, "messageId": p.MessageID, "projectId": p.ProjectID}); err != nil {
		return nil, AttemptView{}, err
	}
	if err = tx.Commit(); err != nil {
		return nil, AttemptView{}, err
	}
	row := attemptRow{ID: attemptID, RunID: runID, State: "leased", Workspace: ws, Role: role, Stage: stage, Deadline: ref.DeadlineAt, P: p}
	return &row, row.view(), nil
}

func (d *Dispatcher) insertAttempt(ctx context.Context, tx *sql.Tx, ref RunRef, state, outcome string, p Progress) error {
	var gen int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(generation),0)+1 FROM dispatch_attempts WHERE run_id=$1`, ref.RunID).Scan(&gen); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO dispatch_attempts(attempt_id,run_id,generation,lease_id,state,outcome,lease_expires_at,deadline_at,allowed_tools,progress,last_heartbeat_at,closed_at)
 VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$7,'[]'::jsonb,jsonb_build_object('corgi',$8::jsonb),now(),CASE WHEN $5='closed' THEN now() END)`,
		ref.AttemptID, ref.RunID, gen, ref.LeaseID, state, outcome, ref.DeadlineAt, core.JSONText(p))
	return err
}

// authority re-checks, at send time, that the route in the snapshot is still
// the workspace's: same source assigned to the role, source enabled and granted,
// and the subproject belongs to that source. Any change is a refusal, never a
// silent re-route.
func (d *Dispatcher) authority(ctx context.Context, tx *sql.Tx, ws, role, source string, p *Progress) (*refusal, error) {
	var assigned sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT source_id FROM role_assignments WHERE workspace_id=$1 AND role=$2 AND state='assigned' FOR SHARE`, ws, role).Scan(&assigned)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !assigned.Valid || assigned.String != source {
		return &refusal{ReasonAssignmentChanged, ""}, nil
	}
	var ok bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_sources s WHERE s.id=$1 AND s.kind='corgi' AND s.current_version=$4 AND s.enabled AND s.scope='site' AND $2=ANY(s.roles)
 AND EXISTS(SELECT 1 FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=$3 AND g.role=$2))`, source, role, ws, p.SourceVersion).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return &refusal{ReasonGrantRevoked, ""}, nil
	}
	var linkSource, project, external, key string
	err = tx.QueryRowContext(ctx, `SELECT source_id,COALESCE(project_id,''),external_project_id,create_key FROM corgi_links WHERE workspace_id=$1`, ws).Scan(&linkSource, &project, &external, &key)
	if errors.Is(err, sql.ErrNoRows) || err == nil && project == "" {
		return &refusal{ReasonNoSubproject, ""}, nil
	}
	if err != nil {
		return nil, err
	}
	if linkSource != source {
		return &refusal{ReasonPrincipal, ""}, nil
	}
	if p.ProjectID != "" && (p.ProjectID != project || p.LinkID != key || p.ExternalProjectID != external) {
		return &refusal{ReasonPrincipal, ""}, nil
	}
	p.ProjectID, p.ExternalProjectID, p.LinkID = project, external, key
	return nil, nil
}

// failRun ends a Run whose attempt was refused or rejected. A Run that is
// already finished or cancelled is left alone.
func failRun(ctx context.Context, tx *sql.Tx, runID, reason string) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET status='failed',finished_at=now(),error=$2 WHERE id=$1 AND status IN ('queued','running','cancelling','collecting')`, runID, reason)
	return err
}

// ---- settle -----------------------------------------------------------------

// settle closes the attempt once. update edits the progress record under the
// row lock; a cancel intent turns any non-success end into outcome cancelled.
func (d *Dispatcher) settle(ctx context.Context, attemptID string, outcome, why string, update func(*Progress)) (AttemptView, error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	a, err := scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 FOR UPDATE OF a`, attemptID))
	if err != nil {
		return AttemptView{}, err
	}
	if a.State == "closed" {
		return a.view(), nil
	}
	if update != nil {
		update(&a.P)
	}
	if a.P.CancelIntent != "" {
		outcome = "cancelled"
		if !a.P.Phase.Terminal() {
			a.P.Phase = PhaseCancelled
		}
	}
	if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
		return AttemptView{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome=$2,closed_at=now() WHERE attempt_id=$1`, a.ID, outcome); err != nil {
		return AttemptView{}, err
	}
	switch outcome {
	case "cancelled":
		_, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now() WHERE id=$1 AND status IN ('running','cancelling','collecting')`, a.RunID)
	case "timed_out":
		_, err = tx.ExecContext(ctx, `UPDATE runs SET status='timed_out',finished_at=now(),error=$2 WHERE id=$1 AND status IN ('running','cancelling','collecting')`, a.RunID, why)
	default:
		err = failRun(ctx, tx, a.RunID, why)
	}
	if err != nil {
		return AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, a.Workspace, "corgi.attempt_closed", a.ID, map[string]any{"runId": a.RunID, "outcome": outcome, "reason": a.P.Reason, "traceId": a.P.TraceID, "taskId": a.P.TaskID}); err != nil {
		return AttemptView{}, err
	}
	if err = tx.Commit(); err != nil {
		return AttemptView{}, err
	}
	a.State, a.Outcome = "closed", outcome
	return a.view(), nil
}

// ---- send -------------------------------------------------------------------

// Dispatch prepares and sends one queued Run. A Run that already has an attempt
// returns that attempt without sending again.
func (d *Dispatcher) Dispatch(ctx context.Context, runID string) (AttemptView, error) {
	att, view, err := d.prepare(ctx, runID)
	if err != nil || att == nil {
		return view, err
	}
	return d.send(ctx, *att)
}

// Tick advances Corgi work: deadlines, newly queued Runs, then sends that were
// interrupted (process restart, 429 wait, unknown result).
func (d *Dispatcher) Tick(ctx context.Context) error {
	var errs []error
	ids, err := d.ids(ctx, `SELECT a.attempt_id FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id AND d.source_kind='corgi'
 WHERE a.state<>'closed' AND a.deadline_at < now() LIMIT 20`)
	errs = append(errs, err)
	for _, id := range ids {
		_, err := d.settle(ctx, id, "timed_out", ReasonTimedOut, func(p *Progress) {
			if p.Reason == "" {
				p.Reason = ReasonTimedOut
			}
			if !p.Phase.Terminal() && p.TaskID == "" {
				p.Phase = PhaseFailed
			}
		})
		errs = append(errs, err)
	}
	// Cancel requests and revoked authority reach attempts that are already open.
	stops, err := d.ids(ctx, `SELECT a.run_id||'|'||CASE WHEN r.cancel_requested OR r.status='cancelling' THEN 'run_cancelled' ELSE 'grant_revoked' END
 FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id AND d.source_kind='corgi' JOIN runs r ON r.id=a.run_id
 WHERE a.state<>'closed' AND a.progress#>>'{corgi,phase}'<>'reconciling' AND (a.progress#>>'{corgi,cancelIntent}') IS NULL AND (r.cancel_requested OR r.status='cancelling' OR NOT EXISTS(
  SELECT 1 FROM role_assignments ra JOIN agent_sources s ON s.id=ra.source_id AND s.id=d.source_id
  WHERE ra.workspace_id=d.workspace_id AND ra.role=d.role AND ra.state='assigned' AND s.enabled AND d.role=ANY(s.roles)
   AND EXISTS(SELECT 1 FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=d.workspace_id AND g.role=d.role))) LIMIT 20`)
	errs = append(errs, err)
	for _, item := range stops {
		run, reason, _ := strings.Cut(item, "|")
		_, err := d.Cancel(ctx, run, reason)
		if _, blocked := IsBlocked(err); !blocked {
			errs = append(errs, err)
		}
	}
	runs, err := d.ids(ctx, `SELECT r.id FROM runs r JOIN agent_dispatches d ON d.run_id=r.id WHERE d.source_kind='corgi' AND d.execution='managed' AND r.kind='author' AND r.status='queued'
 AND NOT EXISTS(SELECT 1 FROM dispatch_attempts a WHERE a.run_id=r.id) ORDER BY r.queue_seq LIMIT 10`)
	errs = append(errs, err)
	for _, id := range runs {
		_, err := d.Dispatch(ctx, id)
		errs = append(errs, err)
	}
	pending, err := d.ids(ctx, `SELECT a.run_id FROM dispatch_attempts a JOIN agent_dispatches d ON d.run_id=a.run_id AND d.source_kind='corgi'
 WHERE a.state IN ('running','cancelling') AND a.remote_task_id IS NOT NULL
 AND COALESCE(a.progress#>>'{corgi,phase}','') <> 'reconciling'
 AND COALESCE((a.progress#>>'{corgi,retryAt}')::timestamptz,now())<=now()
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

// ResumeStale replays sends that no process is working on. Only attempts that
// never got a taskId qualify, and each is claimed with a heartbeat so two
// processes do not both replay it.
func (d *Dispatcher) ResumeStale(ctx context.Context) error {
	rows, err := d.DB.QueryContext(ctx, attemptSelect+`WHERE a.state IN ('leased','reconciling') AND a.remote_task_id IS NULL
 AND a.progress#>>'{corgi,phase}' IN ('prepared','sending','retry_wait','unknown_result')
 AND (a.last_heartbeat_at IS NULL OR a.last_heartbeat_at < now() - make_interval(secs => $1))
 AND (a.progress#>>'{corgi,cancelIntent}') IS NULL LIMIT 10`, d.resumeAfter().Seconds())
	if err != nil {
		return err
	}
	var todo []attemptRow
	for rows.Next() {
		a, err := scanAttemptRow(rows)
		if err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, a)
	}
	rows.Close()
	var errs []error
	for _, a := range todo {
		if a.P.RetryAt != nil && d.now().Before(*a.P.RetryAt) {
			continue
		}
		res, err := d.DB.ExecContext(ctx, `UPDATE dispatch_attempts SET last_heartbeat_at=now() WHERE attempt_id=$1 AND remote_task_id IS NULL AND state='leased' AND (last_heartbeat_at IS NULL OR last_heartbeat_at < now() - make_interval(secs => $2))`,
			a.ID, d.resumeAfter().Seconds())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if n, _ := res.RowsAffected(); n != 1 {
			continue
		}
		if a.P.Exposed {
			_, err = d.settleUnknown(ctx, a, firstNonEmpty(a.P.Reason, "unknown_result"), GapG1, a.P.HTTPStatus, a.P.TraceID)
		} else {
			_, err = d.send(ctx, a)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (d *Dispatcher) send(ctx context.Context, a attemptRow) (AttemptView, error) {
	p := a.P
	lease, err := d.Runtime.Acquire(ctx, a.Workspace, p)
	if err != nil {
		return d.cannotSend(ctx, a, err)
	}
	defer lease.Release()
	b, err := lease.Binding(ctx, p.Requirement)
	if err != nil {
		return d.cannotSend(ctx, a, err)
	}
	if p.BindingID != "" && (p.BindingID != b.ID || p.BindingRevision != b.Revision) {
		// The first send may have been accepted under the old binding. Sending
		// again under the new one could run the work twice, and the accepted task
		// cannot be looked up (G1): leave it for reconciliation.
		return d.settleUnknown(ctx, a, ReasonBindingChanged, GapG1, 0, "")
	}
	view, ok, err := d.markSending(ctx, a, b)
	if err != nil || !ok {
		return view, err
	}
	p = view.Progress
	var in map[string]any
	if err = json.Unmarshal(p.Input, &in); err != nil {
		return d.settle(ctx, a.ID, "failed", ReasonOutputInvalid, func(q *Progress) { q.Phase, q.Reason = PhaseFailed, ReasonOutputInvalid })
	}
	timeout := d.SendTimeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	task, err := lease.Invoke(callCtx, p.Requirement, corgisdk.SendMessageRequest{Message: corgisdk.Message{
		MessageID: p.MessageID, Role: corgisdk.RoleUser, Parts: []corgisdk.Part{corgisdk.NewDataPart(in)}}})
	if err != nil {
		return d.sendFailed(ctx, a, classifySend(err))
	}
	return d.accepted(ctx, a, task)
}

// cannotSend handles a failure before any request was made.
func (d *Dispatcher) cannotSend(ctx context.Context, a attemptRow, err error) (AttemptView, error) {
	reason, ok := refusalReason(err)
	if !ok {
		return a.view(), err // transport trouble: the next tick tries again
	}
	if a.P.Exposed {
		return d.settleUnknown(ctx, a, reason, GapG1, 0, "")
	}
	f := classifySend(err)
	return d.settle(ctx, a.ID, "failed", reason, func(p *Progress) {
		p.Phase, p.Reason, p.TraceID, p.HTTPStatus = PhaseRefused, reason, f.TraceID, f.HTTPStatus
	})
}

// markSending stores the binding and the intent to send before the request
// leaves. A cancel recorded earlier stops the send here.
func (d *Dispatcher) markSending(ctx context.Context, a attemptRow, b Binding) (AttemptView, bool, error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, false, err
	}
	defer tx.Rollback()
	cur, err := scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 FOR UPDATE OF a`, a.ID))
	if err != nil {
		return AttemptView{}, false, err
	}
	var run string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, cur.RunID).Scan(&run); err != nil {
		return AttemptView{}, false, err
	}
	if cur.State == "closed" || cur.P.Exposed || cur.P.CancelIntent != "" || run != "running" {
		tx.Rollback()
		if cur.State != "closed" && cur.P.CancelIntent != "" && !cur.P.Exposed {
			v, err := d.settle(ctx, cur.ID, "cancelled", cur.P.CancelIntent, nil)
			return v, false, err
		}
		return cur.view(), false, nil
	}
	why, err := d.authority(ctx, tx, cur.Workspace, cur.Role, cur.P.SourceID, &cur.P)
	if err != nil {
		return AttemptView{}, false, err
	}
	if why != nil {
		tx.Rollback()
		v, err := d.cannotSend(ctx, cur, errPrincipal)
		return v, false, err
	}
	cur.P.BindingID, cur.P.BindingRevision = b.ID, b.Revision
	cur.P.Phase, cur.P.Exposed, cur.P.RetryAt = PhaseSending, true, nil
	cur.P.Sends++
	if err = saveProgress(ctx, tx, cur.ID, cur.P); err != nil {
		return AttemptView{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return AttemptView{}, false, err
	}
	return cur.view(), true, nil
}

func (d *Dispatcher) sendFailed(ctx context.Context, a attemptRow, f sendFailure) (AttemptView, error) {
	switch f.Kind {
	case sendRejected, sendNotSent:
		// Corgi (or the SDK) refused it: the request was not accepted. Never resend.
		return d.settle(ctx, a.ID, "failed", f.Reason, func(p *Progress) {
			p.Phase, p.Reason, p.TraceID, p.HTTPStatus, p.Exposed = PhaseRejected, f.Reason, f.TraceID, f.HTTPStatus, false
			if f.Kind == sendNotSent {
				p.Phase = PhaseRefused
			}
		})
	case sendRetry:
		return d.update(ctx, a.ID, func(p *Progress) {
			at := d.now().Add(max(f.RetryAfter, time.Second))
			p.Phase, p.Reason, p.TraceID, p.HTTPStatus, p.RetryAt, p.Exposed = PhaseRetryWait, f.Reason, f.TraceID, f.HTTPStatus, &at, false
		})
	default:
		return d.settleUnknown(ctx, a, f.Reason, "", f.HTTPStatus, f.TraceID)
	}
}

// settleUnknown records a send whose outcome cannot be established. The attempt
// stays open for reconciliation. A message ID alone cannot identify a task.
func (d *Dispatcher) settleUnknown(ctx context.Context, a attemptRow, reason, gap string, status int, trace string) (AttemptView, error) {
	return d.update(ctx, a.ID, func(p *Progress) {
		p.Phase, p.Reason, p.Gap, p.HTTPStatus, p.TraceID, p.Exposed = PhaseUnknown, reason, gap, status, trace, true
		if gap != "" {
			p.Phase = PhaseReconciling
		}
	})
}

func (d *Dispatcher) update(ctx context.Context, attemptID string, fn func(*Progress)) (AttemptView, error) {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	a, err := scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 FOR UPDATE OF a`, attemptID))
	if err != nil {
		return AttemptView{}, err
	}
	if a.State == "closed" {
		return a.view(), nil
	}
	fn(&a.P)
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
	if err = tx.Commit(); err != nil {
		return AttemptView{}, err
	}
	a.State = state
	return a.view(), nil
}

// accepted records the task Corgi returned and, when it is already terminal,
// collects it. The native and A2A vocabularies are converted separately.
func (d *Dispatcher) accepted(ctx context.Context, a attemptRow, task *corgisdk.Task) (AttemptView, error) {
	native, a2a, phase := taskPhase(string(task.Status.State))
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	cur, err := scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 FOR UPDATE OF a`, a.ID))
	if err != nil {
		return AttemptView{}, err
	}
	if cur.State == "closed" {
		return cur.view(), nil
	}
	p := &cur.P
	if p.TaskID != "" && (p.TaskID != task.ID || p.ContextID != "" && task.ContextID != "" && p.ContextID != task.ContextID) {
		return cur.view(), errPrincipal
	}
	if p.Phase.Terminal() && phase != p.Phase {
		return cur.view(), nil
	}
	first := p.TaskID == ""
	p.HTTPStatus, p.TraceID, p.Gap = 0, "", ""
	if receipt := task.ExecutionReceipt; receipt != nil {
		p.Executor.NodeID, p.Executor.AttemptID, p.Executor.ResultDigest = receipt.NodeID, receipt.AttemptID, receipt.ResultDigest
	}
	p.TaskID, p.ContextID, p.NativeState, p.A2AState, p.Phase, p.Reason, p.RetryAt = task.ID, firstNonEmpty(task.ContextID, p.ContextID), native, a2a, phase, "", nil
	state := "running"
	if p.CancelIntent != "" {
		state = "cancelling"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state=$2 WHERE attempt_id=$1`, cur.ID, state); err != nil {
		return AttemptView{}, err
	}
	if first {
		if _, err = tx.ExecContext(ctx, `UPDATE agent_dispatches SET transport_state='sent',remote=remote||jsonb_build_object('corgi',jsonb_build_object('taskId',$2::text,'contextId',$3::text,'messageId',$4::text,'projectId',$5::text)) WHERE run_id=$1`,
			cur.RunID, p.TaskID, p.ContextID, p.MessageID, p.ProjectID); err != nil {
			return AttemptView{}, err
		}
	}
	if err = saveProgress(ctx, tx, cur.ID, *p); err != nil {
		return AttemptView{}, err
	}
	if first {
		if err = recordAudit(ctx, tx, cur.Workspace, "corgi.task_accepted", cur.ID, map[string]any{"runId": cur.RunID, "taskId": p.TaskID, "contextId": p.ContextID, "phase": string(phase), "bindingId": p.BindingID, "bindingRevision": p.BindingRevision}); err != nil {
			return AttemptView{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return AttemptView{}, err
	}
	cur.State = state
	if !phase.Terminal() {
		return cur.view(), nil
	}
	return d.collect(ctx, cur, task.Output)
}

// collect settles a terminal task. A completed output goes to the applier in the
// same transaction as the attempt close; a cancel intent wins over any result.
func (d *Dispatcher) collect(ctx context.Context, a attemptRow, output any) (AttemptView, error) {
	if a.P.CancelIntent != "" {
		return d.settle(ctx, a.ID, "cancelled", a.P.CancelIntent, nil)
	}
	switch a.P.Phase {
	case PhaseCompleted:
	case PhaseCancelled:
		return d.settle(ctx, a.ID, "cancelled", "corgi_cancelled", nil)
	default:
		return d.settle(ctx, a.ID, "failed", "corgi_"+string(a.P.Phase), nil)
	}
	candidate, err := candidateOf(a.Role, output)
	if err != nil {
		return d.settle(ctx, a.ID, "failed", ReasonOutputInvalid, func(p *Progress) { p.Phase, p.Reason = PhaseFailed, ReasonOutputInvalid })
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	cur, err := scanAttemptRow(tx.QueryRowContext(ctx, attemptSelect+`WHERE a.attempt_id=$1 FOR UPDATE OF a`, a.ID))
	if err != nil {
		return AttemptView{}, err
	}
	if cur.State == "closed" {
		return cur.view(), nil
	}
	why, err := d.authority(ctx, tx, cur.Workspace, cur.Role, cur.P.SourceID, &cur.P)
	if err != nil {
		return AttemptView{}, err
	}
	if why != nil || cur.P.CancelIntent != "" {
		tx.Rollback()
		reason := cur.P.CancelIntent
		if why != nil {
			reason = why.reason
		}
		return d.settle(ctx, cur.ID, "failed", reason, func(p *Progress) { p.Reason = reason })
	}
	if d.Applier == nil {
		// No consumer wired: keep the output with the attempt, do not claim success.
		if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET result=$2::jsonb,state='collecting' WHERE attempt_id=$1`, cur.ID, core.JSONText(map[string]any{"output": candidate})); err != nil {
			return AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='collecting' WHERE id=$1 AND status='running'`, cur.RunID); err != nil {
			return AttemptView{}, err
		}
		if err = tx.Commit(); err != nil {
			return AttemptView{}, err
		}
		cur.State = "collecting"
		return cur.view(), nil
	}
	if err = d.Applier.Apply(ctx, tx, cur.ref(), candidate); err != nil {
		tx.Rollback()
		return d.settle(ctx, a.ID, "failed", ReasonOutputInvalid, func(p *Progress) { p.Phase, p.Reason = PhaseFailed, ReasonOutputInvalid })
	}
	var run string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1`, cur.RunID).Scan(&run); err != nil {
		return AttemptView{}, err
	}
	outcome := "succeeded"
	switch run {
	case "succeeded", "running", "collecting":
	case "cancelled", "cancelling":
		outcome = "cancelled"
	case "timed_out":
		outcome = "timed_out"
	default:
		outcome = "failed"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome=$2,closed_at=now(),submit_id=$3,result=$4::jsonb WHERE attempt_id=$1`,
		cur.ID, outcome, cur.P.MessageID, core.JSONText(map[string]any{"taskId": cur.P.TaskID, "state": run})); err != nil {
		return AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, cur.Workspace, "corgi.attempt_closed", cur.ID, map[string]any{"runId": cur.RunID, "outcome": outcome, "taskId": cur.P.TaskID}); err != nil {
		return AttemptView{}, err
	}
	if err = tx.Commit(); err != nil {
		return AttemptView{}, err
	}
	cur.State, cur.Outcome = "closed", outcome
	return cur.view(), nil
}

// candidateOf extracts the single object a requirement returns:
// {"proposal": {...}} (workspace-setup) or {"candidate": {...}} (qa-author).
func candidateOf(role string, output any) (json.RawMessage, error) {
	m, ok := output.(map[string]any)
	key := "candidate"
	if role == "workspace-setup" {
		key = "proposal"
	} else if role != "qa-author" {
		return nil, errors.New("unknown author role")
	}
	v, valid := m[key].(map[string]any)
	if !ok || len(m) != 1 || !valid || v == nil {
		return nil, errors.New("invalid role output")
	}
	return json.Marshal(v)
}

// ---- query and cancel ---------------------------------------------------------

// Query resumes a known task without invoking the requirement again.
func (d *Dispatcher) Query(ctx context.Context, runID string) (AttemptView, error) {
	a, err := d.latest(ctx, d.DB, runID, false)
	if err != nil {
		return AttemptView{RunID: runID}, err
	}
	if a.State == "closed" || a.State == "collecting" || a.P.Phase == PhaseReconciling && a.P.TaskID != "" {
		return a.view(), nil
	}
	return d.observe(ctx, a)
}

func (d *Dispatcher) observe(ctx context.Context, a attemptRow) (AttemptView, error) {
	p := a.P
	if p.TaskID == "" {
		v := a.view()
		if p.Exposed {
			v.Blocked = &BlockedError{Gap: GapG1, Reason: ReasonTaskQueryBlocked}
		}
		return v, nil
	}
	lease, err := d.Runtime.Acquire(ctx, a.Workspace, p)
	if err == nil {
		defer lease.Release()
		task, e := lease.Snapshot(ctx, p, p.CancelIntent != "" && p.NativeState != "cancelling" && !p.Phase.Terminal())
		if e == nil {
			return d.accepted(ctx, a, task)
		}
		err = e
	}
	f := classifySend(err)
	if errors.Is(err, errPrincipal) {
		f.Kind, f.Reason = sendRejected, ReasonPrincipal
	}
	return d.update(ctx, a.ID, func(q *Progress) {
		if q.Phase.Terminal() {
			return
		}
		q.Reason, q.TraceID, q.HTTPStatus = f.Reason, f.TraceID, f.HTTPStatus
		if f.Kind == sendRejected || f.Kind == sendNotSent {
			q.Phase = PhaseReconciling
			return
		}
		at := d.now().Add(max(time.Second, f.RetryAfter))
		q.RetryAt = &at
	})
}

// Cancel persists intent before contacting the Gateway.
func (d *Dispatcher) Cancel(ctx context.Context, runID, reason string) (AttemptView, error) {
	if reason == "" {
		reason = "cancelled"
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return AttemptView{}, err
	}
	defer tx.Rollback()
	var run string
	if err = tx.QueryRowContext(ctx, `SELECT r.status FROM runs r JOIN agent_dispatches d ON d.run_id=r.id AND d.source_kind='corgi' WHERE r.id=$1 FOR UPDATE OF r`, runID).Scan(&run); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AttemptView{RunID: runID}, core.ErrNotFound
		}
		return AttemptView{}, err
	}
	a, err := d.latest(ctx, tx, runID, true)
	if errors.Is(err, core.ErrNotFound) {
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now(),cancellation_reason=$2 WHERE id=$1 AND status='queued'`, runID, reason); err != nil {
			return AttemptView{}, err
		}
		return AttemptView{RunID: runID, State: "closed", Outcome: "cancelled"}, tx.Commit()
	}
	if err != nil {
		return AttemptView{}, err
	}
	if a.State == "closed" || a.P.Phase == PhaseReconciling && a.P.TaskID != "" {
		return a.view(), nil
	}
	a.P.CancelIntent = reason
	if !a.P.Exposed {
		a.P.Phase = PhaseCancelled
		if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
			return AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='closed',outcome='cancelled',closed_at=now() WHERE attempt_id=$1`, a.ID); err != nil {
			return AttemptView{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelled',finished_at=now(),cancellation_reason=$2 WHERE id=$1 AND status IN ('running','cancelling','collecting')`, runID, reason); err != nil {
			return AttemptView{}, err
		}
		if err = recordAudit(ctx, tx, a.Workspace, "corgi.attempt_cancelled", a.ID, map[string]any{"runId": runID, "sent": false}); err != nil {
			return AttemptView{}, err
		}
		a.State, a.Outcome = "closed", "cancelled"
		return a.view(), tx.Commit()
	}
	if err = saveProgress(ctx, tx, a.ID, a.P); err != nil {
		return AttemptView{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET state='cancelling',cancel_reason=COALESCE(cancel_reason,$2) WHERE attempt_id=$1`, a.ID, reason); err != nil {
		return AttemptView{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status='cancelling',cancellation_reason=COALESCE(cancellation_reason,$2) WHERE id=$1 AND status IN ('running','collecting')`, runID, reason); err != nil {
		return AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, a.Workspace, "corgi.cancel_requested", a.ID, map[string]any{"runId": runID, "taskId": a.P.TaskID}); err != nil {
		return AttemptView{}, err
	}
	if err = tx.Commit(); err != nil {
		return AttemptView{}, err
	}
	a.State = "cancelling"
	return d.observe(ctx, a)
}

// RefuseCredentials and RefuseEvidence are the answers for the paths Corgi
// cannot serve: no secret channel to a verified executor (G4).
func RefuseCredentials() error { return &BlockedError{Gap: GapG4, Reason: ReasonCredentialsBlocked} }
func RefuseEvidence() error    { return &BlockedError{Gap: GapG4, Reason: ReasonEvidenceBlocked} }

// refusalReason says whether an Acquire/Binding failure is a definite refusal
// (the principal cannot see the subproject, the requirement is not available)
// rather than trouble that a later attempt may overcome.
func refusalReason(err error) (string, bool) {
	var u *UnavailableError
	switch {
	case errors.Is(err, errPrincipal):
		return ReasonPrincipal, true
	case errors.As(err, &u):
		return ReasonUnavailable + ":" + u.Reason, true
	case errors.Is(err, ErrSubprojectUnavailable), errors.Is(err, ErrNoCorgiAssignment), errors.Is(err, core.ErrNotFound):
		return ReasonUnavailable, true
	}
	var sdk *corgisdk.SDKError
	var api *corgisdk.APIError
	if errors.As(err, &sdk) {
		switch sdk.Category {
		case "AuthenticationError", "AuthorizationError":
			return ReasonNoAccess + ":" + sdk.Code, true
		}
		switch sdk.Code {
		case "access_client_mismatch", "project_inaccessible", "project_archived", "key_invalid", "key_expired":
			return ReasonNoAccess + ":" + sdk.Code, true
		}
	}
	if errors.As(err, &api) && (api.StatusCode == 401 || api.StatusCode == 403 || api.StatusCode == 404) {
		return ReasonNoAccess + ":" + api.Code, true
	}
	return "", false
}
