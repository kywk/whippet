package run

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p store) Acknowledge(ctx context.Context, managerID, runID, attemptID string) error {
	res, err := p.db.ExecContext(ctx, `UPDATE runs SET acknowledged_at=COALESCE(acknowledged_at,now())
        WHERE id=$1 AND manager_id=$2 AND attempt_id=$3`, runID, managerID, attemptID)
	return affected(res, err)
}

func LockAttempt(ctx context.Context, tx *sql.Tx, managerID, runID, attemptID string) (string, error) {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=$1 AND manager_id=$2 AND attempt_id=$3 FOR UPDATE`, runID, managerID, attemptID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", core.ErrConflict
	}
	return status, err
}

func SaveExecutionResult(ctx context.Context, tx *sql.Tx, runID, attemptID string, result Result) error {
	if result.Status == "succeeded" {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM artifacts WHERE run_id=$1 AND attempt_id=$2 AND name IN ('report.html','results.json')`, runID, attemptID).Scan(&count); err != nil {
			return err
		}
		if count != 2 {
			return fmt.Errorf("%w: successful result requires report.html and results.json", core.ErrConflict)
		}
	}
	if (result.Status == "failed" || result.Status == "succeeded") && result.TargetOrigin != "" {
		assertion := ""
		if result.Status == "failed" && inspectionDigest.MatchString(result.Assertion) {
			assertion = result.Assertion
		}
		if _, err := tx.ExecContext(ctx, `UPDATE inspection_runs SET observed_target=true,
			observed_assertion=CASE WHEN expected_assertion=$3 THEN $3 END
			WHERE run_id=$1 AND target_origin=$2`, runID, result.TargetOrigin, assertion); err != nil {
			return err
		}
	}
	if result.Retest != nil && result.Retest.valid() {
		if _, err := tx.ExecContext(ctx, `UPDATE deployment_retests SET observation=$2
			WHERE run_id=$1 AND deployment_id=$3 AND artifact_revision=$4`, runID, core.JSONText(result.Retest),
			result.Retest.DeploymentID, result.Retest.ArtifactRevision); err != nil {
			return err
		}
	}
	// Result finalizes the Run, but heartbeat must confirm slot reclamation separately.
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status=$2,error=$3,finished_at=now(),
        acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1`, runID, result.Status, result.Error); err != nil {
		return err
	}
	return nil
}

func runKind(ctx context.Context, tx *sql.Tx, runID string) (string, error) {
	var kind string
	err := tx.QueryRowContext(ctx, `SELECT kind FROM runs WHERE id=$1`, runID).Scan(&kind)
	return kind, err
}

func saveEvent(ctx context.Context, tx *sql.Tx, runID, attemptID string, event core.Event) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO run_events(run_id,event_id,attempt_id,kind,message)
        VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, runID, event.EventID, attemptID, event.Kind, event.Message)
	if err != nil {
		return err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if inserted > 0 && event.Kind == "started" {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET
            status=CASE WHEN status='dispatched' THEN 'running' ELSE status END,
            started_at=COALESCE(started_at,now()),acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1`, runID); err != nil {
			return err
		}
	}
	return nil
}

func (p store) completionTarget(ctx context.Context, managerID, runID, attemptID string) (kind string, testID *string, workspaceID string, err error) {
	err = p.db.QueryRowContext(ctx, `SELECT kind,test_id,workspace_id FROM runs WHERE id=$1 AND manager_id=$2 AND attempt_id=$3`,
		runID, managerID, attemptID).Scan(&kind, &testID, &workspaceID)
	return
}
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return core.ErrConflict
	}
	return nil
}

func (p *store) EnqueueWorkspaceLogin(ctx context.Context, tx *sql.Tx, run workspace.LoginRun) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO runs(id,workspace_id,test_id,kind,script_snapshot,script_hash,script_origin,timeout_ms,
 workspace_settings,workspace_context,authorization_revision,scope_proposal_id,login_verification,login_request_id,login_requested_by,login_requested_bootstrap)
 VALUES($1,$2,NULL,$3,'',$4,'manual',$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		run.ID, run.WorkspaceID, workspace.WorkspaceLoginVerificationKind, core.ScriptHash(""), run.TimeoutMS,
		workspace.SettingsJSON(&run.Settings), core.JSONText(run.Scope), run.AuthorizationRevision, run.ProposalID, core.JSONText(run.Login),
		run.RequestID, run.Actor.User.ID, run.Actor.Bootstrap)
	return err
}
