package author

import (
	"context"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

var BrowserTools = []string{"browser_navigate", "browser_snapshot", "browser_click", "browser_fill"}

func HasBrowserTools(input *AuthorInput) bool {
	if input != nil {
		for _, t := range input.AllowedTools {
			for _, b := range BrowserTools {
				if t == b {
					return true
				}
			}
			if t == "browser_login" || t == core.BrowserLoginAccountTool || t == "update_module_candidate" || t == "commit_module_candidate" || t == "edit_module_candidate" {
				return true
			}
		}
	}
	return false
}

func (p *Service[R]) PrepareAuthor(ctx context.Context, q core.QueryDB, d testcase.DraftState, input *AuthorInput) (*int64, *string, error) {
	if input.SkillID == "acceptance-summary" || input.SkillID == "usecase-planner" {
		return nil, nil, nil
	}
	w, err := p.workspaces.ForTest(ctx, q, d.TestID)
	if err != nil {
		return nil, nil, err
	}
	rev, pid, scopeErr := workspacedomain.ScopeBinding(w, d.WorkspaceContext, nil)
	if input.SkillID == "module-authoring" && scopeErr != nil {
		return nil, nil, workspacedomain.ErrScopeConfirmation
	}
	if scopeErr == nil {
		input.AllowedTools = append(input.AllowedTools, BrowserTools...)
		if p.workspaces.CredentialTransportProtected() && p.workspaces.HasSecretVault() {
			input.AllowedTools = append(input.AllowedTools, "browser_login")
		}
		if p.workspaces.ReadyForWorkspaceLogin() && d.WorkspaceContext != nil && len(d.WorkspaceContext.AccountBindings) > 0 {
			input.AllowedTools = append(input.AllowedTools, core.BrowserLoginAccountTool)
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

func WorkspaceAuthorToolsValid(tools []string) bool {
	for _, tool := range tools {
		found := tool == "browser_login" || tool == core.BrowserLoginAccountTool || tool == "read_conversation_history" || tool == "read_skill_reference" || tool == "record_conversation_memory"
		for _, allowed := range BrowserTools {
			found = found || tool == allowed
		}
		if !found {
			return false
		}
	}
	return true
}

func (p *Service[R]) executionForDraft(ctx context.Context, q core.QueryDB, d testcase.DraftState) (*int64, *string, error) {
	w, err := p.workspaces.ForTest(ctx, q, d.TestID)
	if err != nil {
		return nil, nil, err
	}
	return workspacedomain.ExecutionBinding(w, d.ScriptOrigin, d.WorkspaceContext)
}
