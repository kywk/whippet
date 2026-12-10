package server

import (
	"context"

	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func executionForDraft(ctx context.Context, q queryDB, d draftState) (*int64, *string, error) {
	w, err := workspacedomain.ForTest(ctx, q, d.TestID)
	if err != nil {
		return nil, nil, err
	}
	return workspacedomain.ExecutionBinding(w, d.ScriptOrigin, d.WorkspaceContext)
}

func (p *Postgres) assignmentAllowed(ctx context.Context, q queryDB, a *Assignment) error {
	login, err := p.CheckAssignment(ctx, q, workspacedomain.AssignmentScope{
		ID: a.ID, Kind: a.Kind, Status: a.Status, WorkspaceID: a.WorkspaceID,
		Acked: a.Acked, UsesBrowserTools: hasBrowserTools(a.Author), ScriptOrigin: a.ScriptOrigin,
		WorkspaceContext: a.WorkspaceContext, ScopeProposalID: a.ScopeProposalID,
	})
	if login != nil {
		a.LoginVerification = login
	}
	return err
}

func (p *Postgres) CanDispatch(a Assignment) bool {
	return workspacedomain.CanDispatch(a.Gateway, a.archiveStatus, a.Kind, a.ScriptOrigin, a.WorkspaceContext, hasBrowserTools(a.Author))
}

func offlineAuthorAllowed(a Assignment) bool {
	if a.Kind != "author" || a.Author == nil || hasBrowserTools(a.Author) {
		return false
	}
	for _, tool := range a.Author.AllowedTools {
		if tool != "read_draft" && tool != "read_author_snapshot" && tool != "read_validation_report" && tool != "update_draft" && tool != "read_conversation_history" && tool != "read_skill_reference" && tool != "record_conversation_memory" && !platformServerTool(tool) {
			return false
		}
	}
	return true
}

func (p *Postgres) rejectUnsafeWork(context.Context) error { return nil }
