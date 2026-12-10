package server

import (
	"context"
	"database/sql"
	"encoding/json"

	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Postgres) EnqueueWorkspaceLogin(ctx context.Context, tx *sql.Tx, run workspacedomain.LoginRun) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO runs(id,workspace_id,test_id,kind,script_snapshot,script_hash,script_origin,timeout_ms,
 workspace_settings,workspace_context,authorization_revision,scope_proposal_id,login_verification,login_request_id,login_requested_by,login_requested_bootstrap)
 VALUES($1,$2,NULL,$3,'',$4,'manual',$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		run.ID, run.WorkspaceID, workspaceLoginVerificationKind, scriptHash(""), run.TimeoutMS,
		workspacedomain.SettingsJSON(&run.Settings), jsonText(run.Scope), run.AuthorizationRevision, run.ProposalID, jsonText(run.Login),
		run.RequestID, run.Actor.User.ID, run.Actor.Bootstrap)
	return err
}

func (p *Postgres) QueueWorkspaceLogin(ctx context.Context, workspaceID, proposalID string, request workspaceLoginRequest) (Run, error) {
	var run Run
	err := p.WorkspaceService.QueueWorkspaceLogin(ctx, workspaceID, proposalID, request, func(tx *sql.Tx, id string) error {
		var err error
		run, err = scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, id))
		return err
	})
	return run, err
}

func (p *Postgres) completeWorkspaceLogin(ctx context.Context, workspaceID, managerID, runID, attemptID string, incoming Result) error {
	result := workspacedomain.LoginResult{
		LoginVerification: incoming.LoginVerification, ShapeInvalid: incoming.loginShapeInvalid,
		TargetOrigin: incoming.TargetOrigin, Assertion: incoming.Assertion, Status: incoming.Status, Error: incoming.Error,
	}
	if incoming.Retest != nil {
		result.Retest, _ = json.Marshal(incoming.Retest)
	}
	return p.CompleteWorkspaceLogin(ctx, workspaceID, managerID, runID, attemptID, result)
}
