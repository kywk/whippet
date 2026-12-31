package author

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type AuthorCheckpoint struct {
	ScriptHash     string  `json:"scriptHash"`
	ModuleHash     *string `json:"moduleHash,omitempty"`
	SelfTestPassed bool    `json:"selfTestPassed"`
}
type AuthorPartialOutput struct {
	Reason     string            `json:"reason"`
	NextStep   string            `json:"nextStep"`
	Checkpoint *AuthorCheckpoint `json:"checkpoint,omitempty"`
	Usage      *AuthorUsage      `json:"usage,omitempty"`
}
type AuthorPartial struct {
	AuthorPartialOutput
	AppliedRevision *int `json:"appliedRevision,omitempty"`
	// Notices are the platform sentences inside NextStep, in order.
	Notices []notice.Text `json:"notices,omitempty"`
}

func validateAuthorPartial(out AuthorOutput, raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return core.ErrInvalid
	}
	partial, present := fields["partial"]
	if !present {
		return nil
	}
	if bytes.Equal(bytes.TrimSpace(partial), []byte("null")) || out.Partial == nil || out.Partial.Reason != "budget_exhausted" || !validOutputText(out.Partial.NextStep, 8192) || out.RequestValidation == nil || *out.RequestValidation {
		return core.ErrInvalid
	}
	var fieldsPartial map[string]json.RawMessage
	if json.Unmarshal(partial, &fieldsPartial) != nil {
		return core.ErrInvalid
	}
	if usage, present := fieldsPartial["usage"]; present && (bytes.Equal(bytes.TrimSpace(usage), []byte("null")) || out.Partial.Usage == nil || out.Partial.Usage.DurationMS < 1) {
		return core.ErrInvalid
	}
	if checkpoint, present := fieldsPartial["checkpoint"]; present && bytes.Equal(bytes.TrimSpace(checkpoint), []byte("null")) {
		return core.ErrInvalid
	}
	if out.Partial.Checkpoint == nil {
		if _, present := fields["script"]; present {
			return core.ErrInvalid
		}
		return nil
	}
	checkpoint := out.Partial.Checkpoint
	var checkpointFields map[string]json.RawMessage
	if json.Unmarshal(fieldsPartial["checkpoint"], &checkpointFields) != nil {
		return core.ErrInvalid
	}
	if _, present := checkpointFields["moduleHash"]; present {
		return core.ErrInvalid
	}
	if out.Script == nil || !checkpoint.SelfTestPassed || !Sha256Hex(checkpoint.ScriptHash) || checkpoint.ScriptHash != core.ScriptHash(*out.Script) {
		return core.ErrInvalid
	}
	return nil
}

func (p *Service[R]) ContinueAuthor(ctx context.Context, sourceID, sessionID string, revision int) (AuthorSubmission[R], error) {
	if !core.ValidID(sourceID) || !core.ValidID(sessionID) || revision < 1 {
		return AuthorSubmission[R]{}, core.ErrInvalid
	}
	tx, err := p.store.db.BeginTx(ctx, nil)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	defer tx.Rollback()
	var testID *string
	if err = readRunTest(ctx, tx, sourceID).Scan(&testID); err != nil {
		return AuthorSubmission[R]{}, core.DBError(err)
	}
	if testID == nil {
		return AuthorSubmission[R]{}, core.ErrConflict
	}
	if _, err = p.tests.LockEditingTest(ctx, tx, *testID); err != nil {
		return AuthorSubmission[R]{}, err
	}
	var kind, status, sourceEngine string
	var sourceSession *string
	var released bool
	var rawPartial, rawInput []byte
	var expectedContext *int64
	var base int
	err = lockContinuationSource(ctx, tx, sourceID).Scan(&kind, &status, &sourceSession, &released, &rawPartial, &expectedContext, &rawInput, &base, &sourceEngine)
	if err != nil {
		return AuthorSubmission[R]{}, core.DBError(err)
	}
	var input AuthorInput
	var partial AuthorPartial
	if kind != "author" || status != "succeeded" || !released || sourceSession == nil || *sourceSession != sessionID || len(rawPartial) == 0 || json.Unmarshal(rawPartial, &partial) != nil || json.Unmarshal(rawInput, &input) != nil || (input.SkillID != "test-author" && input.SkillID != "" && !StandaloneModule(input)) {
		return AuthorSubmission[R]{}, core.ErrConflict
	}
	if StandaloneModule(input) && (sourceEngine != "builtin" || partial.Checkpoint == nil || partial.Checkpoint.ModuleHash == nil || partial.AppliedRevision == nil) {
		return AuthorSubmission[R]{}, core.ErrConflict
	}
	// Ownership is rechecked before returning any prior result. No current CAS is
	// required for an identical retry, since it does not create or mutate a Run.
	var owner string
	if err = readSessionTest(ctx, tx, sessionID).Scan(&owner); err != nil || owner != *testID {
		return AuthorSubmission[R]{}, core.ErrConflict
	}
	var priorRun, priorSession string
	var priorRevision int
	err = readContinuation(ctx, tx, sourceID).Scan(&priorRun, &priorSession, &priorRevision)
	if err == nil {
		if priorSession != sessionID || priorRevision != revision {
			return AuthorSubmission[R]{}, core.ErrConflict
		}
		run, err := p.runs.ReadRun(ctx, tx, priorRun)
		if err != nil {
			return AuthorSubmission[R]{}, err
		}
		return AuthorSubmission[R]{Run: run, ConversationID: input.ConversationID}, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return AuthorSubmission[R]{}, err
	}
	d, session, err := p.tests.RequireEditingDraft(ctx, tx, *testID, sessionID)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	expectedRevision := base
	if partial.AppliedRevision != nil {
		expectedRevision = *partial.AppliedRevision
	}
	if expectedContext == nil || session.ContextRevision != *expectedContext || session.ConversationID != input.ConversationID || revision != expectedRevision || d.Revision != expectedRevision {
		return AuthorSubmission[R]{}, core.ErrConflict
	}
	if StandaloneModule(input) && (d.Module == nil || testcase.ModuleCheckpointHash(d.Module) != *partial.Checkpoint.ModuleHash || core.ScriptHash(d.Script) != partial.Checkpoint.ScriptHash) {
		return AuthorSubmission[R]{}, core.ErrConflict
	}
	chain, err := ReadAuthorChainBudget(ctx, tx, sourceID)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	next, err := NextAuthorChainBudget(chain, input, partial.Usage)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	// nextStep is continuation data, not a new grant of tools/sites/model access.
	opening := notice.ContinueAuthoring.Text()
	content := opening.Message + "\n" + partial.NextStep
	submission, err := p.createAuthorInTxForRuntime(ctx, tx, d, session, content, sourceEngine, input.Runtime, next, nil, input.AllowedTools)
	if err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err = noteRequest(ctx, tx, submission.Run.AuthorRunID(), append([]notice.Text{opening}, partial.Notices...)); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if StandaloneModule(input) {
		// Fresh authorization may narrow access, but a continuation cannot silently
		// switch pins, model, credentials revision, scope or execution routing.
		if err = SameModuleContinuationSnapshot(ctx, tx, sourceID, submission.Run.AuthorRunID()); err != nil {
			return AuthorSubmission[R]{}, err
		}
	}
	if _, err = insertContinuation(ctx, tx, sourceID, submission.Run.AuthorRunID(), sessionID, revision); err != nil {
		return AuthorSubmission[R]{}, err
	}
	if err = tx.Commit(); err != nil {
		return AuthorSubmission[R]{}, err
	}
	return submission, nil
}

func AuthorCanUpdateDraft(input AuthorInput) bool {
	if input.SkillID != "" && input.SkillID != "test-author" {
		return false
	}
	for _, tool := range input.AllowedTools {
		if tool == "update_draft" {
			return true
		}
	}
	return false
}
