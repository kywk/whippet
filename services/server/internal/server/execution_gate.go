package server

import (
	"context"

	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

var browserTools = []string{"browser_navigate", "browser_snapshot", "browser_click", "browser_fill"}

func executionForDraft(ctx context.Context, q queryDB, d draftState) (*int64, *string, error) {
	w, err := workspacedomain.ForTest(ctx, q, d.TestID)
	if err != nil {
		return nil, nil, err
	}
	return workspacedomain.ExecutionBinding(w, d.ScriptOrigin, d.WorkspaceContext)
}

func hasBrowserTools(input *AuthorInput) bool {
	if input != nil {
		for _, t := range input.AllowedTools {
			for _, b := range browserTools {
				if t == b {
					return true
				}
			}
			if t == "browser_login" || t == browserLoginAccountTool || t == "update_module_candidate" || t == "commit_module_candidate" || t == "edit_module_candidate" {
				return true
			}
		}
	}
	return false
}

func (p *Postgres) prepareAuthor(ctx context.Context, q queryDB, d draftState, input *AuthorInput) (*int64, *string, error) {
	if input.SkillID == "acceptance-summary" || input.SkillID == "usecase-planner" {
		return nil, nil, nil
	}
	w, err := workspacedomain.ForTest(ctx, q, d.TestID)
	if err != nil {
		return nil, nil, err
	}
	rev, pid, scopeErr := workspacedomain.ScopeBinding(w, d.WorkspaceContext, nil)
	if input.SkillID == "module-authoring" && scopeErr != nil {
		return nil, nil, ErrScopeConfirmation
	}
	if scopeErr == nil {
		input.AllowedTools = append(input.AllowedTools, browserTools...)
		if p.CredentialTransportProtected() && p.SecretVault() != nil {
			input.AllowedTools = append(input.AllowedTools, "browser_login")
		}
		if p.ReadyForWorkspaceLogin() && d.WorkspaceContext != nil && len(d.WorkspaceContext.AccountBindings) > 0 {
			input.AllowedTools = append(input.AllowedTools, browserLoginAccountTool)
		}
	}
	if _, _, err := workspacedomain.ExecutionBinding(w, d.ScriptOrigin, d.WorkspaceContext); err == nil {
		input.AllowedTools = append(input.AllowedTools, "request_validation")
	}
	if scopeErr != nil {
		return nil, nil, nil
	}
	return rev, pid, nil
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
func workspaceAuthorToolsValid(tools []string) bool {
	for _, tool := range tools {
		found := tool == "browser_login" || tool == browserLoginAccountTool || tool == "read_conversation_history" || tool == "read_skill_reference" || tool == "record_conversation_memory"
		for _, allowed := range browserTools {
			found = found || tool == allowed
		}
		if !found {
			return false
		}
	}
	return true
}
