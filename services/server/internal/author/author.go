package author

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

const MaxAuthorArtifactBytes int64 = 13 << 20
const AuthorFailureMessage = "AI authoring failed. The saved conversation and draft are preserved; you can retry."

type AuthorOutput struct {
	Partial             *AuthorPartialOutput `json:"partial,omitempty"`
	ConversationSummary *string              `json:"conversationSummary,omitempty"`
	Message             *string              `json:"message"`
	Script              *string              `json:"script,omitempty"`
	RequestValidation   *bool                `json:"requestValidation"`
	NewTestNeeded       bool                 `json:"newTestNeeded,omitempty"`
}

func DecodeAuthorOutput(data []byte) (AuthorOutput, error) {
	var result AuthorOutput
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(data) || int64(len(data)) > MaxAuthorArtifactBytes || core.StrictJSONNoDuplicates(data) != nil || decoder.Decode(&result) != nil ||
		result.Message == nil || result.RequestValidation == nil || decoder.Decode(new(any)) != io.EOF {
		return result, fmt.Errorf("invalid author output")
	}
	if ValidateUserMessage(*result.Message) != nil || (result.ConversationSummary != nil && (len(*result.ConversationSummary) > 8192 || !utf8.ValidString(*result.ConversationSummary) || strings.ContainsRune(*result.ConversationSummary, '\x00'))) || strings.ContainsRune(*result.Message, '\x00') || (result.Script != nil && (len(*result.Script) > testcase.MaxScriptBytes || !utf8.ValidString(*result.Script) || strings.ContainsRune(*result.Script, '\x00'))) {
		return result, fmt.Errorf("author script exceeds limit")
	}
	if err := validateAuthorPartial(result, data); err != nil {
		return result, err
	}
	if result.NewTestNeeded && (result.Script != nil || result.Partial != nil || *result.RequestValidation) {
		return result, fmt.Errorf("a new test recommendation must be a conversation-only reply")
	}
	return result, nil
}

// External clients cannot supply a trusted Worker self-test checkpoint. Keep
// the ordinary author parser for draft and validation intent, while excluding
// partial output and duplicate fields at the MCP boundary.
func decodeExternalAuthorOutput(data []byte) (AuthorOutput, error) {
	if core.StrictJSONNoDuplicates(data) != nil {
		return AuthorOutput{}, core.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return AuthorOutput{}, core.ErrInvalid
	}
	if _, present := fields["partial"]; present {
		return AuthorOutput{}, core.ErrInvalid
	}
	return DecodeAuthorOutput(data)
}

type authorPlan struct {
	message           string
	script            string
	proposedScript    *string
	changed           bool
	requestValidation bool
	// notices are the platform sentences inside message, in order.
	notices []notice.Text
}

// note appends a platform sentence to the reply.
func (p *authorPlan) note(text notice.Text) {
	p.message += "\n\n" + text.Message
	p.notices = append(p.notices, text)
}

func planAuthorResult(current testcase.Draft, baseRevision int, output AuthorOutput) (authorPlan, error) {
	plan := authorPlan{message: *output.Message, script: current.Script, proposedScript: output.Script, notices: notice.FromWorker(*output.Message)}
	if current.Revision != baseRevision {
		plan.note(notice.DraftChangedAfterTurn.Text())
		return plan, nil
	}
	if output.Script != nil {
		plan.script = *output.Script
		plan.changed = plan.script != current.Script
	}
	plan.requestValidation = *output.RequestValidation
	if plan.requestValidation && strings.TrimSpace(plan.script) == "" {
		return authorPlan{}, fmt.Errorf("cannot validate an empty author draft")
	}
	return plan, nil
}

// The original reported status is persisted independently of the safe server result.
// Replayed success remains idempotent even when invalid output became failed or a
// concurrent cancel won; no artifact is reread and no revision/validation is repeated.
func authorResultDisposition(currentStatus, priorReported string, incoming CompletionResult) (CompletionResult, bool, error) {
	if core.Terminal(currentStatus) {
		if priorReported == incoming.Status {
			return CompletionResult{}, true, nil
		}
		return CompletionResult{}, false, fmt.Errorf("%w: author terminal result is immutable", core.ErrConflict)
	}
	result := incoming
	if currentStatus == "cancelling" && result.Status == "succeeded" {
		result.Status = "cancelled"
	}
	switch result.Status {
	case "succeeded":
		result.Error = ""
	case "cancelled":
		result.Error = "AI authoring was cancelled. The saved draft is unchanged."
	case "timed_out":
		result.Error = "AI authoring timed out. The saved draft is unchanged; you can retry."
	default:
		result.Error = AuthorFailureMessage
	}
	return result, false, nil
}

func (p *Service[R]) CompleteAuthor(ctx context.Context, testID, managerID, runID, attemptID string, incoming CompletionResult) error {
	return p.CompleteAuthorWith(ctx, testID, runID, attemptID, incoming,
		func(tx *sql.Tx) (string, error) { return p.runs.LockAttempt(ctx, tx, managerID, runID, attemptID) }, nil, nil)
}

func (p *Service[R]) CompleteAuthorWith(ctx context.Context, testID, runID, attemptID string, incoming CompletionResult,
	lock func(*sql.Tx) (string, error), externalOutput []byte, finish func(*sql.Tx) error) error {
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = p.CompleteAuthorInTx(ctx, tx, testID, runID, attemptID, incoming, lock, externalOutput, finish); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Service[R]) CompleteAuthorInTx(ctx context.Context, tx *sql.Tx, testID, runID, attemptID string, incoming CompletionResult,
	lock func(*sql.Tx) (string, error), externalOutput []byte, finish func(*sql.Tx) error) error {
	var err error
	if _, err = p.tests.LockEditingTest(ctx, tx, testID, testcase.ExistingWorkspaceWork); err != nil {
		return err
	}
	status, err := lock(tx)
	if err != nil {
		return err
	}
	var reported sql.NullString
	var baseRevision int
	var rawInput, rawSettings, rawContext []byte
	var sessionID *string
	var script, origin string
	if err = readCompletionInput(ctx, tx, runID).
		Scan(&reported, &baseRevision, &rawInput, &sessionID, &script, &rawSettings, &rawContext, &origin); err != nil {
		return err
	}
	result, duplicate, err := authorResultDisposition(status, reported.String, incoming)
	if err != nil || duplicate {
		return err
	}
	if result.Status == "succeeded" {
		c := authorCompletion{testID: testID, runID: runID, attemptID: attemptID, external: externalOutput,
			baseRevision: baseRevision, script: script, origin: origin}
		result, err = p.applyAuthorResult(ctx, tx, c, result, sessionID, rawInput, rawSettings, rawContext)
		if err != nil {
			return err
		}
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
