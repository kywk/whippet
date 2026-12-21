package corgi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
)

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
	p := Progress{Alias: role, MessageID: "whippet-" + attemptID, Phase: PhasePrepared, SourceID: source, SourceVersion: version,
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
		if err = d.insertAttempt(ctx, tx, ref, "leased", "", p); errors.Is(err, errCapacity) {
			return nil, AttemptView{RunID: runID}, nil
		} else if err != nil {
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
	if _, err = tx.ExecContext(ctx, `UPDATE dispatch_attempts SET lease_expires_at=clock_timestamp(),deadline_at=$2 WHERE attempt_id=$1`, attemptID, ref.DeadlineAt); err != nil {
		return nil, AttemptView{}, err
	}
	if err = saveProgress(ctx, tx, attemptID, p); err != nil {
		return nil, AttemptView{}, err
	}
	if err = recordAudit(ctx, tx, ws, "corgi.dispatch_prepared", attemptID, map[string]any{"runId": runID, "alias": p.Alias, "messageId": p.MessageID, "projectId": p.ProjectID}); err != nil {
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
	res, err := tx.ExecContext(ctx, `INSERT INTO dispatch_attempts(attempt_id,run_id,generation,lease_id,state,outcome,lease_expires_at,deadline_at,allowed_tools,progress,last_heartbeat_at,closed_at,corgi_operation_key)
 VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$7,'[]'::jsonb,jsonb_build_object('corgi',$8::jsonb),now(),CASE WHEN $5='closed' THEN now() END,$9)
 ON CONFLICT ((progress #>> '{corgi,sourceId}'), (progress #>> '{corgi,projectId}'))
 WHERE corgi_operation_key IS NOT NULL AND state <> 'closed' DO NOTHING`,
		ref.AttemptID, ref.RunID, gen, ref.LeaseID, state, outcome, ref.DeadlineAt, core.JSONText(p), p.MessageID)
	if err == nil {
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n == 0 {
			return errCapacity
		}
	}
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
 AND EXISTS(SELECT 1 FROM source_grants g WHERE g.source_id=s.id AND g.workspace_id=$3 AND g.role=$2 FOR SHARE) FOR SHARE)`, source, role, ws, p.SourceVersion).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return &refusal{ReasonGrantRevoked, ""}, nil
	}
	var linkSource, project, external, key string
	err = tx.QueryRowContext(ctx, `SELECT source_id,COALESCE(project_id,''),external_project_id,create_key FROM corgi_links WHERE workspace_id=$1 FOR SHARE`, ws).Scan(&linkSource, &project, &external, &key)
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
