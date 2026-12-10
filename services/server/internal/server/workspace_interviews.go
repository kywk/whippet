package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
	"io"
	"unicode/utf8"
)

type workspaceAuthorOutput struct {
	Message             string           `json:"message"`
	Proposal            *WorkspaceConfig `json:"proposal,omitempty"`
	ConversationSummary *string          `json:"conversationSummary,omitempty"`
}

func decodeWorkspaceAuthorOutput(data []byte) (workspaceAuthorOutput, error) {
	var out workspaceAuthorOutput
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if len(data) > int(MaxAuthorArtifactBytes) || !utf8.Valid(data) || strictJSONNoDuplicates(data) != nil || dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF || validateUserMessage(out.Message) != nil ||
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

func (p *Postgres) CreateWorkspaceAuthor(ctx context.Context, id, content string, revision int, contextRevision int64) (AuthorSubmission, error) {
	if err := validateUserMessage(content); err != nil {
		return AuthorSubmission{}, err
	}
	if contextRevision < 0 {
		return AuthorSubmission{}, ErrInvalid
	}
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return AuthorSubmission{}, err
	}
	defer tx.Rollback()
	w, c, err := p.OpenInterview(ctx, tx, id, revision, contextRevision)
	if err != nil {
		return AuthorSubmission{}, err
	}
	newest := []ChatMessage{{Role: "user", Content: content}}
	for i := len(c.Messages) - 1; i >= 0 && len(newest) < 12; i-- {
		newest = append(newest, ChatMessage{Role: c.Messages[i].Role, Content: c.Messages[i].Content})
	}
	input := AuthorInput{SkillID: "workspace-author", SkillVersion: "1", AllowedTools: []string{}, ConversationID: c.ID, BaseRevision: w.Revision, ContextRevision: contextRevision + 1,
		SourceVersion: nil, ConversationSummary: c.ConversationSummary, Messages: authorContext(newest), workspaceProposalPresent: true}
	if previous := w.CurrentProposal; previous != nil {
		input.WorkspaceProposal = &WorkspaceInterviewProposal{Content: previous.Content, SiteReadiness: previous.SiteReadiness}
		if previous.Status == "applied" && w.Settings != nil {
			input.WorkspaceProposal = &WorkspaceInterviewProposal{Content: *w.Settings, SiteReadiness: w.SiteReadiness}
		}
	}
	if err = p.checkAuthorIntent(intentContext(ctx, tx, id), input.SkillID, input.Messages); err != nil {
		return AuthorSubmission{}, err
	}
	input.History, err = conversationHistorySnapshot(ctx, tx, c.ID)
	if err != nil {
		return AuthorSubmission{}, err
	}
	input.AllowedTools = append(input.AllowedTools, "read_conversation_history")
	snapshot, scopeProposal := workspacedomain.SelectedContext(w, true)
	var authorization *int64
	if snapshot.Config != nil {
		rev := w.AuthorizationRevision
		authorization = &rev
		input.AllowedTools = append(input.AllowedTools, browserTools...)
		if p.SecretVault() != nil && p.CredentialTransportProtected() {
			input.AllowedTools = append(input.AllowedTools, "browser_login")
		}
		if p.ReadyForWorkspaceLogin() && len(snapshot.AccountBindings) > 0 {
			input.AllowedTools = append(input.AllowedTools, browserLoginAccountTool)
		}
	}
	if err = snapshotAuthor(&input); err != nil {
		return AuthorSubmission{}, err
	}
	admission, err := p.gatewayAuthorAdmission(ctx, tx, id, "")
	if err != nil {
		return AuthorSubmission{}, err
	}
	if err = snapshotRuntime(ctx, tx, id, &input); err != nil {
		return AuthorSubmission{}, err
	}
	runID := NewID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO runs(id,workspace_id,test_id,kind,script_snapshot,script_hash,timeout_ms,author_payload,workspace_settings,workspace_context,script_origin,authorization_revision,scope_proposal_id,author_intent_checked)
 VALUES($1,$2,NULL,'author','',$3,$4,$5,$6,$7,'ai',$8,$9,true)`, runID, id, scriptHash(""), input.Budget.MaxDurationMS, jsonText(input), workspacedomain.SettingsJSON(&w.WorkspaceSettings), jsonText(snapshot), authorization, scopeProposal); err != nil {
		return AuthorSubmission{}, err
	}
	err = p.saveGatewayAuthor(ctx, tx, admission, runID, id, input)
	if err != nil {
		return AuthorSubmission{}, err
	}
	if err = p.RecordInterviewRequest(ctx, tx, w, c, content, runID); err != nil {
		return AuthorSubmission{}, err
	}
	run, err := scanRun(tx.QueryRowContext(ctx, `SELECT `+runColumns+` FROM runs r WHERE r.id=$1`, runID))
	if err != nil {
		return AuthorSubmission{}, err
	}
	if err = tx.Commit(); err != nil {
		return AuthorSubmission{}, err
	}
	return AuthorSubmission{Run: run, ConversationID: c.ID}, nil
}

func (p *Postgres) completeWorkspaceAuthor(ctx context.Context, workspaceID, managerID, runID, attemptID string, incoming Result) error {
	return p.completeWorkspaceAuthorWith(ctx, workspaceID, runID, attemptID, incoming,
		func(tx *sql.Tx) (string, error) { return lockAttempt(ctx, tx, managerID, runID, attemptID) }, nil, nil)
}

func (p *Postgres) completeWorkspaceAuthorWith(ctx context.Context, workspaceID, runID, attemptID string, incoming Result,
	lock func(*sql.Tx) (string, error), externalOutput []byte, finish func(*sql.Tx) error) error {
	tx, err := p.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, pid, err := workspacedomain.ReadCore(ctx, tx, workspaceID, true)
	if err != nil {
		return err
	}
	w, err = workspacedomain.FillWorkspace(ctx, tx, w, pid, p.SecretVault() != nil, p.CredentialTransportProtected())
	if err != nil {
		return err
	}
	status, err := lock(tx)
	if err != nil {
		return err
	}
	var reported sql.NullString
	var raw, frozenScope []byte
	if err = tx.QueryRowContext(ctx, `SELECT author_reported_status,author_payload,workspace_context FROM runs WHERE id=$1 AND workspace_id=$2 AND test_id IS NULL`,
		runID, workspaceID).Scan(&reported, &raw, &frozenScope); err != nil {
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
		c, err := workspacedomain.ReadConversation(ctx, tx, workspaceID)
		if err != nil {
			return err
		}
		if inputErr != nil || input.SkillID != "workspace-author" || input.SkillVersion != "1" || !workspaceAuthorToolsValid(input.AllowedTools) || input.EditingSessionID != "" || input.SourceVersion != nil || input.ConversationID != c.ID {
			result = Result{Status: "failed", Error: "Workspace interview input was invalid."}
		} else if hasBrowserTools(&input) && !workspacedomain.RunScopeValid(ctx, tx, w, runID) {
			result = Result{Status: "failed", Error: "scope_confirmation_required: the interview scope was revoked."}
		} else if input.BaseRevision != w.Revision || input.ContextRevision != c.ContextRevision {
			result = Result{Status: "failed", Error: "Workspace settings or conversation changed; this result was not applied."}
		} else {
			data, outputErr := externalOutput, error(nil)
			if data == nil {
				data, outputErr = p.readArtifactBytes(ctx, tx, runID, attemptID, "author.json", MaxAuthorArtifactBytes)
			}
			var output workspaceAuthorOutput
			if outputErr == nil {
				output, outputErr = decodeWorkspaceAuthorOutput(data)
			}
			if outputErr == nil && output.Proposal != nil {
				var snapshot *WorkspaceContext
				snapshot, outputErr = workspacedomain.DecodeContext(frozenScope)
				if outputErr == nil {
					outputErr = workspacedomain.BindInterviewProposal(w, input.WorkspaceProposal, snapshot, output.Proposal)
				}
			}
			if outputErr != nil {
				result = Result{Status: "failed", Error: "Workspace interview output was invalid; saved settings are unchanged."}
			} else {
				if err := p.RecordInterviewOutput(ctx, tx, w, c, runID, turn, output.Message, output.ConversationSummary, output.Proposal); err != nil {
					return err
				}
			}
		}
	}
	if err := p.RetireInterviewPrior(ctx, tx, turn); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=$2,error=$3,finished_at=now(),author_reported_status=$4,acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1`, runID, result.Status, result.Error, incoming.Status); err != nil {
		return err
	}
	if finish != nil {
		if err = finish(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p *Postgres) RefreshWorkspaceDrafts(ctx context.Context, tx *sql.Tx, id string, secrets bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tests WHERE workspace_id=$1 ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var testID string
		if err = rows.Scan(&testID); err != nil {
			rows.Close()
			return err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	w, pid, err := workspacedomain.ReadCore(ctx, tx, id, false)
	if err != nil {
		return err
	}
	w, err = workspacedomain.FillWorkspace(ctx, tx, w, pid, secrets)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO draft_revisions(test_id,revision,script,script_hash,timeout_ms,workspace_settings,workspace_context,script_origin,module,stages)
 SELECT dr.test_id,dr.revision+1,dr.script,dr.script_hash,$2,$3,$4,dr.script_origin,dr.module,dr.stages FROM drafts d JOIN tests t ON t.id=d.test_id
 JOIN draft_revisions dr ON dr.test_id=d.test_id AND dr.revision=d.current_revision JOIN editing_sessions e ON e.id=d.editing_session_id
 WHERE t.workspace_id=$1 AND e.status='active'`, id, w.TimeoutMS, workspacedomain.SettingsJSON(&w.WorkspaceSettings), jsonText(workspacedomain.ScopeContext(w))); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE drafts d SET current_revision=current_revision+1,validation_run_id=NULL,summary_run_id=NULL,summary_description=NULL,summary_background=NULL,summary_name=NULL,summary_suggested_tags=DEFAULT,updated_at=now()
 FROM tests t,editing_sessions e WHERE d.test_id=t.id AND t.workspace_id=$1 AND e.id=d.editing_session_id AND e.status='active'`, id)
	return err
}
