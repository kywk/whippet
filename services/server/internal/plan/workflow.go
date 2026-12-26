package plan

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type Workflow struct {
	ValidationRunID string    `json:"validationRunId,omitempty"`
	RequestID       string    `json:"requestId,omitempty"`
	Phase           string    `json:"phase"`
	Sequence        int64     `json:"sequence"`
	TestID          string    `json:"testId"`
	Session         string    `json:"editingSessionId"`
	Revision        int       `json:"revision"`
	ContextRevision int64     `json:"contextRevision"`
	PlanID          string    `json:"planId,omitempty"`
	PlanRevision    int       `json:"planRevision,omitempty"`
	Stage           string    `json:"stageId,omitempty"`
	Completed       int       `json:"completedStages"`
	Run             string    `json:"runId,omitempty"`
	Task            string    `json:"taskId,omitempty"`
	Attempt         string    `json:"attemptId,omitempty"`
	Reason          string    `json:"reasonCode,omitempty"`
	Actions         []string  `json:"actions"`
	Progress        time.Time `json:"lastProgressAt"`
	Delayed         bool      `json:"delayed"`
	Candidate       string    `json:"candidateVersionId,omitempty"`
	Bundle          string    `json:"bundleHash,omitempty"`
}

func (w *Workflow) set(phase string, actions ...string) (*Workflow, error) {
	w.Phase = phase
	w.Actions = append([]string{}, actions...)
	w.Delayed = phase == "reconciling" && time.Since(w.Progress) > time.Minute
	return w, nil
}

func (p *Service) workflow(ctx context.Context, tx *sql.Tx, s testcase.EditingSession, d testcase.DraftState, pl *Plan) (*Workflow, error) {
	w := &Workflow{TestID: s.TestID, Session: s.ID, Revision: d.Revision, ContextRevision: s.ContextRevision, Progress: s.CreatedAt}
	if err := tx.QueryRowContext(ctx, "SELECT sequence FROM workflow_progress WHERE editing_session_id=$1", s.ID).Scan(&w.Sequence); err != nil {
		return nil, err
	}
	if pl != nil {
		w.PlanID = pl.ID
		w.PlanRevision = pl.Revision
		for _, st := range pl.Stages {
			if st.Status == "ready" {
				w.Completed++
				continue
			}
			w.Stage = st.ID
			w.Run = core.StringValue(st.ValidationRunID)
			w.Candidate = core.StringValue(st.CandidateVersionID)
			if w.Run == "" {
				w.Run = core.StringValue(st.AuthorRunID)
			}
			break
		}
		if pl.ValidationRunID != nil {
			w.Run = *pl.ValidationRunID
			w.ValidationRunID = w.Run
		}
	}
	if s.Status == "published" || s.Status == "discarded" {
		if pl != nil {
			w.Revision = pl.BaseRevision
		}
		if s.ClosedAt != nil {
			w.Progress = *s.ClosedAt
		}
		if s.Status == "discarded" {
			return w.set("blocked")
		}
	}
	if s.Status == "published" {
		return w.set("published", "run_version", "edit")
	}
	if s.Status != "active" {
		return w.set("reconciling", "refresh")
	}
	var receipt, reason string
	var updated time.Time
	err := tx.QueryRowContext(ctx, `SELECT request_id,state,coalesce(reason_code,''),updated_at FROM message_requests WHERE editing_session_id=$1 AND actor_id=$2 ORDER BY created_at DESC LIMIT 1`, s.ID, core.ActorFromContext(ctx).User.ID).Scan(&w.RequestID, &receipt, &reason, &updated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if receipt == "accepted" || receipt == "classifying" {
		w.Progress = updated
		return w.set("preparing", "cancel", "view_progress")
	}
	if w.Run == "" {
		err = tx.QueryRowContext(ctx, `SELECT id FROM runs WHERE editing_session_id=$1 AND ($2 OR NOT slot_released OR status NOT IN ('failed','timed_out','succeeded','interrupted','cancelled')) ORDER BY queue_seq DESC LIMIT 1`, s.ID, pl == nil).Scan(&w.Run)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	var summary string
	if pl != nil && pl.Status == "composed" {
		err = tx.QueryRowContext(ctx, `SELECT r.id FROM plan_summaries ps JOIN runs r ON r.id=ps.run_id WHERE ps.plan_id=$1 AND r.author_payload->'batch'->>'planRevision'=$2::int::text ORDER BY r.queue_seq DESC LIMIT 1`, pl.ID, pl.Revision).Scan(&summary)
		if err == nil {
			w.Run = summary
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if w.Run != "" {
		state, e := p.runs.RecoveryState(ctx, tx, w.Run)
		if e != nil {
			return nil, e
		}
		w.Bundle = state.Bundle
		w.Task = state.Task
		w.Attempt = state.Attempt
		w.Progress = state.Progress
		w.Reason = state.Reason
		if state.Pending || state.Status == "cancelling" || state.Status == "collecting" || core.Terminal(state.Status) && !state.Released {
			if w.Reason == "" {
				w.Reason = "result_unknown"
			}
			return w.set("reconciling", "refresh", "view_evidence")
		}
		if !core.Terminal(state.Status) {
			return w.set("running", "cancel", "view_progress")
		}
		if state.Status == "cancelled" || state.Status == "interrupted" {
			if w.Reason == "" {
				w.Reason = "result_unknown"
			}
			if pl != nil && (d.Revision != pl.BaseRevision || s.ContextRevision != pl.ContextRevision) {
				w.Reason = "snapshot_mismatch"
				return w.set("blocked")
			}
			return w.set("blocked")
		}
		if state.Status == "failed" || state.Status == "timed_out" {
			if summary != "" {
				latest, err := p.planSummaryInTx(ctx, tx, pl)
				if err != nil {
					return nil, err
				}
				if latest != nil && latest.retryReady {
					return w.set("blocked", "retry_summary")
				}
				if latest != nil && latest.Stale {
					w.Reason = "snapshot_mismatch"
				} else if w.Reason == "" {
					w.Reason = "budget_exhausted"
				}
				return w.set("blocked")
			}
			if pl != nil && w.Stage != "" {
				if active, err := externalPlan(ctx, tx, pl.ID); err != nil {
					return nil, err
				} else if active {
					return w.set("blocked", "view_difference")
				}
				if retry, e := p.inspectStageRetry(ctx, tx, pl, w.Stage); e == nil && retry.Eligible {
					return w.set("blocked", "retry_author")
				}
			}
			if w.Reason == "" {
				w.Reason = "result_unknown"
			}
			return w.set("blocked", "view_difference")
		}
	}
	if pl != nil {
		if d.Revision != pl.BaseRevision || s.ContextRevision != pl.ContextRevision {
			w.Reason = "snapshot_mismatch"
			return w.set("blocked")
		}
		switch pl.Status {
		case "draft", "confirmed":
			return w.set("awaiting_confirmation", "confirm_plan", "edit_plan")
		case "running":
			return w.set("running", "cancel", "view_progress")
		case "stopped":
			if core.StringValue(pl.Error) == StageCheckpointPause {
				return w.set("blocked", "continue")
			}
			if core.StringValue(pl.Error) == "cancelled" {
				w.Reason = "user_cancelled"
			}
			return w.set("blocked")
		case "composed":
			summary, e := p.planSummaryInTx(ctx, tx, pl)
			if e != nil {
				return nil, e
			}
			if summary == nil || summary.PlanRevision != pl.Revision {
				if _, err = p.buildPlanBatch(ctx, tx, pl, d, s); err == nil {
					return w.set("preparing", "view_progress")
				}
				if w.Reason == "" {
					w.Reason = "snapshot_mismatch"
				}
				return w.set("blocked")
			}
			if summary.Stale {
				w.Reason = "snapshot_mismatch"
			}
			if summary.PublishReady {
				return w.set("ready_to_publish", "review", "publish")
			}
			return w.set("blocked")
		}
	}
	if updated.After(w.Progress) {
		w.Progress = updated
		w.Reason = reason
		switch receipt {
		case "similar":
			return w.set("awaiting_input", "open_similar", "reply")
		case "rejected", "failed", "cancelled":
			return w.set("blocked")
		}
	}
	return w.set("awaiting_input", "reply")
}

// Return the session and its workflow from one MVCC snapshot.
func (p *Service) EditingWorkflow(ctx context.Context, test, id string) (*testcase.EditingSession, *Workflow, error) {
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	if id == "" {
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM tests WHERE id=$1 AND deleted_at IS NULL)", test).Scan(&exists); err != nil {
			return nil, nil, err
		}
		if !exists {
			return nil, nil, core.ErrNotFound
		}
	}
	s, err := p.tests.ReadEditing(ctx, tx, test, id)
	if id == "" && errors.Is(err, core.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if err = core.AuthorizeWorkspace(ctx, s.WorkspaceID); err != nil {
		return nil, nil, err
	}
	var d testcase.DraftState
	if s.Status == "active" || s.Status == "discarding" {
		d, err = p.tests.ReadDraftState(ctx, tx, test)
		if err != nil {
			return nil, nil, err
		}
		if d.EditingSessionID != s.ID {
			return nil, nil, core.ErrConflict
		}
		s.Draft = &d.Draft
		s.Summary, err = p.authors.ReadEditingSummary(ctx, tx, s, d)
		if err != nil {
			return nil, nil, err
		}
	}
	ids, occupied, err := p.runs.PendingEditingRuns(ctx, tx, s.ID)
	if err != nil {
		return nil, nil, err
	}
	s.PendingRunIDs = append(s.PendingRunIDs, ids...)
	s.ReclaimPending = s.ReclaimPending || occupied
	pl, err := readByEditingSession(ctx, tx, test, s.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, nil, err
	}
	w, err := p.workflow(ctx, tx, s, d, pl)
	return &s, w, err
}

// WorkflowSequence checks the session binding without rebuilding reports or
// reading the draft while a browser is waiting for a change.
func (p *Service) WorkflowSequence(ctx context.Context, test, session string) (int64, error) {
	var seq int64
	var workspace string
	err := p.db.QueryRowContext(ctx, `SELECT w.sequence,t.workspace_id
 FROM workflow_progress w JOIN editing_sessions e ON e.id=w.editing_session_id
 JOIN tests t ON t.id=e.test_id
 WHERE t.id=$1 AND e.id=$2 AND t.deleted_at IS NULL`, test, session).Scan(&seq, &workspace)
	if err != nil {
		return 0, core.DBError(err)
	}
	return seq, core.AuthorizeWorkspace(ctx, workspace)
}
