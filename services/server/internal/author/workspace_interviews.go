package author

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

type WorkspaceAuthorOutput struct {
	Message             string                           `json:"message"`
	Proposal            *workspacedomain.WorkspaceConfig `json:"proposal,omitempty"`
	ConversationSummary *string                          `json:"conversationSummary,omitempty"`
}

func DecodeWorkspaceAuthorOutput(data []byte) (WorkspaceAuthorOutput, error) {
	var out WorkspaceAuthorOutput
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if len(data) > int(MaxAuthorArtifactBytes) || !utf8.Valid(data) || core.StrictJSONNoDuplicates(data) != nil || dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF || ValidateUserMessage(out.Message) != nil ||
		(out.ConversationSummary != nil && !workspacedomain.ConfigText(*out.ConversationSummary, 8192)) {
		return out, fmt.Errorf("invalid Workspace author output")
	}
	fields, ok := workspacedomain.JSONFields(data, "message", "proposal", "conversationSummary")
	if !ok {
		return out, workspacedomain.ConfigError()
	}
	if out.Proposal != nil {
		if !workspacedomain.ValidProposalFields(fields["proposal"]) {
			return out, workspacedomain.ConfigError()
		}
		c, err := workspacedomain.NormalizeConfig(*out.Proposal, false)
		if err != nil {
			return out, err
		}
		out.Proposal = &c
	}
	return out, nil
}

func (p *Service[R]) CreateWorkspaceAuthor(ctx context.Context, id, content string, revision int, contextRevision int64) (AuthorSubmission[R], error) {
	if err := ValidateUserMessage(content); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if contextRevision < 0 {
		return AuthorSubmission[R]{}, core.ErrInvalid
	}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	defer tx.Rollback()
	result, err := p.interviewInTx(ctx, tx, id, content, revision, contextRevision, nil)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	return result, tx.Commit()
}

func (p *Service[R]) interviewInTx(ctx context.Context, tx *sql.Tx, id, content string, revision int, contextRevision int64, decision *intentDecisionInput) (AuthorSubmission[R], error) {
	w, c, err := p.workspaces.OpenInterview(ctx, tx, id, revision, contextRevision)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	admission, err := p.admitAuthor(ctx, tx, id, "", "workspace-author")
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	newest := []core.ChatMessage{{Role: "user", Content: content}}
	for i := len(c.Messages) - 1; i >= 0 && len(newest) < 12; i-- {
		newest = append(newest, core.ChatMessage{Role: c.Messages[i].Role, Content: c.Messages[i].Content})
	}
	input := AuthorInput{SkillID: "workspace-author", SkillVersion: "1", AllowedTools: []string{}, ConversationID: c.ID, BaseRevision: w.Revision, ContextRevision: contextRevision + 1,
		SourceVersion: nil, ConversationSummary: c.ConversationSummary, Messages: authorContext(newest), workspaceProposalPresent: true}
	if previous := w.CurrentProposal; previous != nil {
		input.WorkspaceProposal = &workspacedomain.WorkspaceInterviewProposal{Content: previous.Content, SiteReadiness: previous.SiteReadiness}
		if previous.Status == "applied" && w.Settings != nil {
			input.WorkspaceProposal = &workspacedomain.WorkspaceInterviewProposal{Content: *w.Settings, SiteReadiness: w.SiteReadiness}
		}
	}
	if err = p.messageIntent(IntentContext(ctx, tx, id), decision, input.SkillID, input.Messages); err != nil {
		return AuthorSubmission[R]{}, err
	}
	input.History, err = ConversationHistorySnapshot(ctx, tx, c.ID)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	input.AllowedTools = append(input.AllowedTools, "read_conversation_history")
	snapshot, scopeProposal := workspacedomain.SelectedContext(w, true)
	var authorization *int64
	if snapshot.Config != nil {
		rev := w.AuthorizationRevision
		authorization = &rev
		input.AllowedTools = append(input.AllowedTools, BrowserTools...)
		if p.workspaces.HasSecretVault() && p.workspaces.CredentialTransportProtected() {
			input.AllowedTools = append(input.AllowedTools, "browser_login")
		}
		if p.workspaces.ReadyForWorkspaceLogin() && len(snapshot.AccountBindings) > 0 {
			input.AllowedTools = append(input.AllowedTools, core.BrowserLoginAccountTool)
		}
	}
	if err = SnapshotAuthor(&input); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err = SnapshotRuntime(ctx, tx, id, &input); err != nil {
		return AuthorSubmission[R]{}, err
	}
	runID := core.NewID()
	if _, err = insertWorkspaceAuthorRun(ctx, tx, runID, id, core.ScriptHash(""), input.Budget.MaxDurationMS, core.JSONText(input), workspacedomain.SettingsJSON(&w.WorkspaceSettings), core.JSONText(snapshot), authorization, scopeProposal); err != nil {
		return AuthorSubmission[R]{}, err
	}
	err = p.SaveGatewayAuthor(ctx, tx, admission, runID, id, input)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err = p.workspaces.RecordInterviewRequest(ctx, tx, w, c, content, runID); err != nil {
		return AuthorSubmission[R]{}, err
	}
	run, err := p.runs.ReadRun(ctx, tx, runID)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	return AuthorSubmission[R]{Run: run, ConversationID: c.ID}, nil
}

func (p *Service[R]) CompleteWorkspaceAuthor(ctx context.Context, workspaceID, managerID, runID, attemptID string, incoming CompletionResult) error {
	return p.CompleteWorkspaceAuthorWith(ctx, workspaceID, runID, attemptID, incoming,
		func(tx *sql.Tx) (string, error) { return p.runs.LockAttempt(ctx, tx, managerID, runID, attemptID) }, nil, nil)
}

func (p *Service[R]) CompleteWorkspaceAuthorWith(ctx context.Context, workspaceID, runID, attemptID string, incoming CompletionResult,
	lock func(*sql.Tx) (string, error), externalOutput []byte, finish func(*sql.Tx) error) error {
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = p.CompleteWorkspaceAuthorInTx(ctx, tx, workspaceID, runID, attemptID, incoming, lock, externalOutput, finish); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service[R]) CompleteWorkspaceAuthorInTx(ctx context.Context, tx *sql.Tx, workspaceID, runID, attemptID string, incoming CompletionResult,
	lock func(*sql.Tx) (string, error), externalOutput []byte, finish func(*sql.Tx) error) error {
	var err error
	w, pid, err := p.workspaces.ReadCore(ctx, tx, workspaceID, true)
	if err != nil {
		return err
	}
	w, err = p.workspaces.FillWorkspace(ctx, tx, w, pid, p.workspaces.HasSecretVault(), p.workspaces.CredentialTransportProtected())
	if err != nil {
		return err
	}
	status, err := lock(tx)
	if err != nil {
		return err
	}
	var reported sql.NullString
	var raw, frozenScope []byte
	if err = readInterviewCompletionInput(ctx, tx, runID, workspaceID).Scan(&reported, &raw, &frozenScope); err != nil {
		return err
	}
	result, duplicate, err := authorResultDisposition(status, reported.String, incoming)
	if err != nil || duplicate {
		return err
	}
	var input AuthorInput
	inputErr := json.Unmarshal(raw, &input)
	turn := workspacedomain.NewInterviewTurn(w, input.BaseRevision, input.ContextRevision, input.ConversationID)
	if result.Status == "succeeded" {
		c, err := p.workspaces.ReadConversation(ctx, tx, workspaceID)
		if err != nil {
			return err
		}
		if inputErr != nil || input.SkillID != "workspace-author" || input.SkillVersion != "1" || !WorkspaceAuthorToolsValid(input.AllowedTools) || input.EditingSessionID != "" || input.SourceVersion != nil || input.ConversationID != c.ID {
			result = CompletionResult{Status: "failed", Error: "Workspace interview input was invalid."}
		} else if HasBrowserTools(&input) && !p.workspaces.RunScopeValid(ctx, tx, w, runID) {
			result = CompletionResult{Status: "failed", Error: "scope_confirmation_required: the interview scope was revoked."}
		} else if input.BaseRevision != w.Revision || input.ContextRevision != c.ContextRevision {
			result = CompletionResult{Status: "failed", Error: "Workspace settings or conversation changed; this result was not applied."}
		} else {
			data, outputErr := externalOutput, error(nil)
			if data == nil {
				data, outputErr = p.runs.ReadArtifactBytes(ctx, tx, runID, attemptID, "author.json", MaxAuthorArtifactBytes)
			}
			var output WorkspaceAuthorOutput
			if outputErr == nil {
				output, outputErr = DecodeWorkspaceAuthorOutput(data)
			}
			if outputErr == nil && output.Proposal != nil {
				var snapshot *workspacedomain.WorkspaceContext
				snapshot, outputErr = workspacedomain.DecodeContext(frozenScope)
				if outputErr == nil {
					outputErr = workspacedomain.BindInterviewProposal(w, input.WorkspaceProposal, snapshot, output.Proposal)
				}
			}
			if outputErr != nil {
				result = CompletionResult{Status: "failed", Error: "Workspace interview output was invalid; saved settings are unchanged."}
			} else {
				if err := p.workspaces.RecordInterviewOutput(ctx, tx, w, c, runID, turn, output.Message, output.ConversationSummary, output.Proposal); err != nil {
					return err
				}
			}
		}
	}
	if err := p.workspaces.RetireInterviewPrior(ctx, tx, turn); err != nil {
		return err
	}
	if _, err = finishAuthorRun(ctx, tx, runID, result.Status, result.Error, incoming.Status); err != nil {
		return err
	}
	if finish != nil {
		if err = finish(tx); err != nil {
			return err
		}
	}
	return nil
}
