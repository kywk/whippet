package author

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

const AuthorTimeoutMS = 900000
const VersionConversationPageSize = 40

func (p *Service[R]) Conversation(ctx context.Context, testID, sessionID string) (Conversation, error) {
	tx, err := p.store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Conversation{}, err
	}
	defer tx.Rollback()
	session, err := p.readConversationSession(ctx, tx, testID, sessionID)
	if err != nil {
		return Conversation{}, err
	}
	id := session.ConversationID
	c := Conversation{ID: id, TestID: testID, EditingSessionID: session.ID, Messages: []workspacedomain.Message{}}
	rows, err := listConversationMessages(ctx, tx, id, testID)
	if err != nil {
		return Conversation{}, err
	}
	for rows.Next() {
		var m workspacedomain.Message
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &m.CreatedAt, &m.RunID, &m.BaseRevision,
			&m.AppliedRevision, &m.ProposedScript, &m.ValidationRunID, &m.NewTestNeeded, &m.BaseScript, &m.Notices); err != nil {
			rows.Close()
			return Conversation{}, err
		}
		m.CreatedAt = m.CreatedAt.UTC()
		c.Messages = append(c.Messages, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Conversation{}, err
	}
	c.ActiveRunID, c.SimilarTest, err = readConversationActivity(ctx, tx, session)
	if err != nil {
		return Conversation{}, err
	}
	return c, tx.Commit()
}

func (p *Service[R]) readConversationSession(ctx context.Context, tx *sql.Tx, testID, sessionID string) (testcase.EditingSession, error) {
	session, err := p.tests.ReadEditing(ctx, tx, testID, sessionID)
	if session.TestDeleted {
		return testcase.EditingSession{}, core.ErrNotFound
	}
	return session, err
}

func readConversationActivity(ctx context.Context, tx *sql.Tx, session testcase.EditingSession) (*string, *SimilarTestSuggestion, error) {
	var activeRunID *string
	err := latestActiveSessionAuthor(ctx, tx, session.TestID, session.ID).Scan(&activeRunID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, err
	}
	if session.Status == "active" && session.SourceVersionID == nil {
		review, err := readNewTestReview(ctx, tx, session)
		if err != nil {
			return nil, nil, err
		}
		if review != nil && review.TestID != "" {
			return activeRunID, &review.SimilarTestSuggestion, nil
		}
	}
	return activeRunID, nil, nil
}

// Publication binds the version to its editing session in the same transaction
// that closes the session. Message writers require an active session under the Test lock.
func (p *Service[R]) VersionConversation(ctx context.Context, testID, versionID string, after int64) (VersionConversationPage, error) {
	page := VersionConversationPage{TestID: testID, VersionID: versionID, Messages: []VersionConversationMessage{}}
	var conversationID string
	err := readVersionConversation(ctx, p.store.db, testID, versionID).Scan(&conversationID)
	if err != nil {
		return page, core.DBError(err)
	}
	rows, err := listVersionMessages(ctx, p.store.db, conversationID, after, VersionConversationPageSize+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var lastSequence int64
	for rows.Next() {
		if len(page.Messages) == VersionConversationPageSize {
			page.NextCursor = core.StringPointer(strconv.FormatInt(lastSequence, 10))
			break
		}
		var message VersionConversationMessage
		if err := rows.Scan(&lastSequence, &message.ID, &message.Role, &message.Content, &message.CreatedAt, &message.Notices); err != nil {
			return page, err
		}
		message.CreatedAt = message.CreatedAt.UTC()
		page.Messages = append(page.Messages, message)
	}
	return page, rows.Err()
}

func ValidateUserMessage(content string) error {
	if strings.TrimSpace(content) == "" || !utf8.ValidString(content) || strings.ContainsRune(content, '\x00') || utf8.RuneCountInString(content) > 16000 {
		return fmt.Errorf("%w: message must contain 1..16000 characters", core.ErrInvalid)
	}
	return nil
}

// Input is newest first. Preserve this turn's complete user message, then trim
// earlier context to 12 messages / 32000 Unicode characters, returning oldest first.
func authorContext(newest []core.ChatMessage) []core.ChatMessage {
	remaining := 32000
	context := make([]core.ChatMessage, 0, min(len(newest), 12))
	for _, message := range newest {
		if len(context) == 12 || remaining == 0 {
			break
		}
		text := []rune(message.Content)
		if len(text) > remaining {
			text = text[:remaining]
		}
		context = append(context, core.ChatMessage{Role: message.Role, Content: string(text)})
		remaining -= len(text)
	}
	for left, right := 0, len(context)-1; left < right; left, right = left+1, right-1 {
		context[left], context[right] = context[right], context[left]
	}
	return context
}

func ValidationSnapshot(runID, status, errorMessage string) *AuthorValidation {
	characters := []rune(errorMessage)
	if len(characters) > 4000 {
		errorMessage = string(characters[:4000])
	}
	return &AuthorValidation{RunID: runID, Status: status, Error: errorMessage}
}

func (p *Service[R]) CreateAuthor(ctx context.Context, testID, sessionID, content string, revision int) (AuthorSubmission[R], error) {
	if err := ValidateUserMessage(content); err != nil {
		return AuthorSubmission[R]{}, err
	}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	defer tx.Rollback()
	d, session, err := p.tests.RequireEditingDraft(ctx, tx, testID, sessionID)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err := core.CheckRevision(revision, d.Revision); err != nil {
		return AuthorSubmission[R]{}, err
	}
	submission, err := p.CreateAuthorInTx(ctx, tx, d, session, content)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err = tx.Commit(); err != nil {
		return AuthorSubmission[R]{}, err
	}
	return submission, nil
}

func (p *Service[R]) CreateAuthorInTx(ctx context.Context, tx *sql.Tx, d testcase.DraftState, session testcase.EditingSession, content string, toolCeiling ...[]string) (AuthorSubmission[R], error) {
	return p.CreateAuthorInTxForEngine(ctx, tx, d, session, content, "", toolCeiling...)
}

func (p *Service[R]) CreateAuthorInTxForEngine(ctx context.Context, tx *sql.Tx, d testcase.DraftState, session testcase.EditingSession, content, engine string, toolCeiling ...[]string) (AuthorSubmission[R], error) {
	return p.createAuthorInTxForRuntime(ctx, tx, d, session, content, engine, nil, nil, nil, toolCeiling...)
}

func (p *Service[R]) createAuthorInTxForRuntime(ctx context.Context, tx *sql.Tx, d testcase.DraftState, session testcase.EditingSession, content, engine string, runtime *AuthorRuntime, chain *ChainBudget, decision *intentDecisionInput, toolCeiling ...[]string) (AuthorSubmission[R], error) {
	if err := p.workspaces.RequireActiveWorkspace(ctx, tx, session.WorkspaceID); err != nil {
		return AuthorSubmission[R]{}, err
	}
	testID, sessionID, revision := d.TestID, session.ID, d.Revision
	var active bool
	if err := hasActiveAuthor(ctx, tx, testID).Scan(&active); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if active {
		return AuthorSubmission[R]{}, fmt.Errorf("%w: an author run is already active", core.ErrConflict)
	}
	var testKind, testName string
	var slug *string
	var published bool
	if err := readAuthorTest(ctx, tx, testID).Scan(&testKind, &slug, &testName, &published); err != nil {
		return AuthorSubmission[R]{}, err
	}
	conversationID := session.ConversationID
	newest := []core.ChatMessage{{Role: "user", Content: content}}
	rows, err := listRecentMessages(ctx, tx, conversationID, 11)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	for rows.Next() {
		var message core.ChatMessage
		if err := rows.Scan(&message.Role, &message.Content); err != nil {
			rows.Close()
			return AuthorSubmission[R]{}, err
		}
		newest = append(newest, message)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	session.ContextRevision++
	input := EditingAuthorInput(session, d, "test-author", authorContext(newest))
	input.Runtime = runtime
	switch testKind {
	case "test":
		input.TestName = testName
		report, err := p.reports.ReadSession(ctx, tx, d)
		if err != nil {
			return AuthorSubmission[R]{}, err
		}
		if report.ValidationReady || report.StateRevision != 0 {
			report.AdoptedPreviewID = nil
			input.CustomReport = &report
		}
		if report.BehaviorConfirmed && report.Decision == ReportConfigure {
			input.AllowedTools = append(input.AllowedTools, "propose_custom_report", "read_custom_report_preview")
			if report.PreviewRequestID != nil {
				input.AllowedTools = append(input.AllowedTools, "request_custom_report_preview")
			}
		}
	case "module":
		input.SkillID = "module-authoring"
		module := d.Module
		if module == nil {
			module = &testcase.Module{Slug: core.StringValue(slug), ModuleKind: "step", ExportName: "run"}
		}
		input.Platform = &AuthorPlatform{Module: module}
		input.AllowedTools = []string{"read_module_draft", "read_validation_report", "stage_module_candidate_part", "commit_module_candidate", "read_module_candidate_part", "edit_module_candidate", "request_module_validation"}
	case "usecase":
		input.SkillID = "usecase-planner"
		input.Platform = &AuthorPlatform{}
		planID, planStatus, planErr := p.plans.ForEditingSession(ctx, tx, sessionID)
		if planErr == nil {
			if planStatus != "draft" && planStatus != "stopped" {
				return AuthorSubmission[R]{}, core.ErrConflict
			}
			input.Platform.PlanID = &planID
		} else if !errors.Is(planErr, core.ErrNotFound) {
			return AuthorSubmission[R]{}, planErr
		}
		input.AllowedTools = []string{"catalog_search", "catalog_next_page", "catalog_get", "read_usecase_draft", "read_plan", "propose_plan"}
	}
	if err = ValidateAuthorPlatform(input, testKind); err != nil {
		return AuthorSubmission[R]{}, err
	}
	// Reject missing routes before invoking the Manager's intent provider.
	// EnqueueAuthorSnapshot checks admission again when it creates the Run.
	if _, err = p.admitAuthor(ctx, tx, session.WorkspaceID, input.SkillID); err != nil {
		return AuthorSubmission[R]{}, err
	}
	// Interactive MCP requests claim a Run immediately. Similar-case decisions belong to the Web conversation.
	if (testKind == "test" || testKind == "usecase") && engine == "" && !published && session.SourceVersionID == nil {
		suggestion, err := p.checkNewTestRequest(ctx, tx, session, input.SkillID, input.Messages, chain != nil, decision)
		if err != nil {
			return AuthorSubmission[R]{}, err
		}
		if suggestion != nil {
			return AuthorSubmission[R]{SimilarTest: suggestion, ConversationID: conversationID}, nil
		}
	} else if chain == nil {
		if err = p.messageIntent(IntentContext(ctx, tx, session.WorkspaceID), decision, input.SkillID, input.Messages); err != nil {
			return AuthorSubmission[R]{}, err
		}
	}

	input.History, err = ConversationHistorySnapshot(ctx, tx, conversationID)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	input.AllowedTools = append(input.AllowedTools, "read_conversation_history")
	if d.ValidationRunID != nil {
		var runID, status, errorMessage string
		if err := readValidationStatus(ctx, tx, *d.ValidationRunID, testID).
			Scan(&runID, &status, &errorMessage); err != nil {
			return AuthorSubmission[R]{}, core.DBError(err)
		}
		input.Validation = ValidationSnapshot(runID, status, errorMessage)
	}
	auth, proposal, err := p.PrepareAuthor(ctx, tx, d, &input)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err := SnapshotAuthor(&input); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if chain != nil {
		if err = chain.Constrain(&input); err != nil {
			return AuthorSubmission[R]{}, err
		}
	}
	if len(toolCeiling) > 0 {
		allowed := map[string]bool{}
		for _, name := range toolCeiling[0] {
			allowed[name] = true
		}
		restricted := []string{}
		for _, name := range input.AllowedTools {
			if allowed[name] {
				restricted = append(restricted, name)
			}
		}
		input.AllowedTools = restricted
	}
	run, err := p.EnqueueAuthorSnapshot(ctx, tx, d, input, EnqueueBinding{AuthorizationRevision: auth, ScopeProposalID: proposal, ChainBudget: chain})
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	runID := run.AuthorRunID()
	if _, err := appendUserRequest(ctx, tx, core.NewID(), conversationID, content, runID, revision, nil); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if _, err := advanceEditingContext(ctx, tx, sessionID); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err := p.tests.ClearDraftSummary(ctx, tx, testID); err != nil {
		return AuthorSubmission[R]{}, err
	}
	return AuthorSubmission[R]{Run: run, ConversationID: conversationID}, nil
}
