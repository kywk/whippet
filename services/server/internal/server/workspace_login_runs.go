package server

import (
	"context"
	"database/sql"
	"encoding/json"

	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Postgres) QueueWorkspaceLogin(ctx context.Context, workspaceID, proposalID string, request workspaceLoginRequest) (Run, error) {
	var run Run
	err := p.WorkspaceService.QueueWorkspaceLogin(ctx, workspaceID, proposalID, request, func(tx *sql.Tx, id string) error {
		var err error
		run, err = readRunInTx(ctx, tx, id)
		return err
	})
	return run, err
}

func (p *Postgres) completeWorkspaceLogin(ctx context.Context, workspaceID, managerID, runID, attemptID string, incoming Result) error {
	result := workspacedomain.LoginResult{
		LoginVerification: incoming.LoginVerification, ShapeInvalid: incoming.LoginShapeInvalid,
		TargetOrigin: incoming.TargetOrigin, Assertion: incoming.Assertion, Status: incoming.Status, Error: incoming.Error,
	}
	if incoming.Retest != nil {
		result.Retest, _ = json.Marshal(incoming.Retest)
	}
	return p.CompleteWorkspaceLogin(ctx, workspaceID, managerID, runID, attemptID, result)
}
