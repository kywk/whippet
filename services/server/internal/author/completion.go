package author

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

// authorCompletion is what a succeeded author Run was started from, next to
// the draft and session it wants to change. Both rows are locked.
type authorCompletion struct {
	testID, runID, attemptID string
	external                 []byte // output of an external client; nil when the Worker saved an artifact
	baseRevision             int
	script, origin           string
	input                    AuthorInput
	settings                 *workspacedomain.WorkspaceSettings
	context                  *workspacedomain.WorkspaceContext
	session                  testcase.EditingSession
	draft                    testcase.DraftState
}

// draftSourceMatches reports whether the draft still has the script and
// workspace background this Run started from. It does not compare revisions.
func (c *authorCompletion) draftSourceMatches() bool {
	return c.origin == c.draft.ScriptOrigin && c.script == c.draft.Script &&
		workspacedomain.SameSettings(c.settings, c.draft.WorkspaceSettings) &&
		workspacedomain.SameContext(c.context, c.draft.WorkspaceContext)
}

func failedCompletion() CompletionResult {
	return CompletionResult{Status: "failed", Error: AuthorFailureMessage}
}

// applyAuthorResult stores the output of a succeeded Run and returns the final
// result. Unusable output is a failed or cancelled result. An error is
// reserved for faults that must roll back the whole completion.
func (p *Service[R]) applyAuthorResult(ctx context.Context, tx *sql.Tx, c authorCompletion, succeeded CompletionResult,
	sessionID *string, rawInput, rawSettings, rawContext []byte) (CompletionResult, error) {
	closed := CompletionResult{Status: "cancelled", Error: "The editing session is closed; this result was not applied."}
	if sessionID == nil {
		return closed, nil
	}
	var err error
	if c.session, err = p.tests.ReadEditing(ctx, tx, c.testID, *sessionID); err != nil && !errors.Is(err, core.ErrNotFound) {
		return CompletionResult{}, err
	}
	if err != nil || c.session.Status != "active" {
		return closed, nil
	}
	if c.draft, err = p.tests.LockDraftState(ctx, tx, c.testID); err != nil && !errors.Is(err, core.ErrNotFound) {
		return CompletionResult{}, err
	}
	if err != nil || c.draft.EditingSessionID != c.session.ID {
		return closed, nil
	}

	var settingsErr, contextErr error
	c.settings, settingsErr = workspacedomain.DecodeSettings(rawSettings)
	c.context, contextErr = workspacedomain.DecodeContext(rawContext)
	if json.Unmarshal(rawInput, &c.input) != nil || settingsErr != nil || contextErr != nil ||
		c.input.BaseRevision != c.baseRevision || c.input.ConversationID != c.session.ConversationID {
		return failedCompletion(), nil
	}

	switch skill := c.input.SkillID; {
	case skill == "usecase-planner" || skill == "module-authoring":
		return p.completePlatformWork(ctx, tx, &c, succeeded)
	case skill == "acceptance-summary" && c.input.Batch != nil:
		return p.completeBatchSummary(ctx, tx, &c, succeeded)
	case skill == "acceptance-summary":
		return p.completeSummary(ctx, tx, &c, succeeded)
	case skill != "" && (skill != "test-author" || c.input.SkillVersion != "1" || c.input.EditingSessionID != c.session.ID):
		return failedCompletion(), nil
	default:
		return p.completeAuthoring(ctx, tx, &c, succeeded)
	}
}

// completePlatformWork applies a Plan or Module inside a savepoint, so a
// rejected candidate leaves no partial Plan behind.
func (p *Service[R]) completePlatformWork(ctx context.Context, tx *sql.Tx, c *authorCompletion, succeeded CompletionResult) (CompletionResult, error) {
	if !c.draftSourceMatches() {
		return failedCompletion(), nil
	}
	if _, err := beginPlatformCompletion(ctx, tx); err != nil {
		return CompletionResult{}, err
	}
	complete := p.plans.CompletePlanner
	if c.input.SkillID == "module-authoring" {
		complete = p.plans.CompleteModule
	}
	result := succeeded
	if complete(ctx, tx, c.runID, c.attemptID, c.input, c.draft, c.session, c.external) != nil {
		if _, err := rollbackPlatformCompletion(ctx, tx); err != nil {
			return CompletionResult{}, err
		}
		result = failedCompletion()
	}
	if _, err := releasePlatformCompletion(ctx, tx); err != nil {
		return CompletionResult{}, err
	}
	return result, nil
}

func (p *Service[R]) completeBatchSummary(ctx context.Context, tx *sql.Tx, c *authorCompletion, succeeded CompletionResult) (CompletionResult, error) {
	if _, err := beginBatchSummary(ctx, tx); err != nil {
		return CompletionResult{}, err
	}
	if p.plans.CompleteSummary(ctx, tx, c.runID, c.attemptID, c.input, c.draft, c.session, c.external) != nil {
		if _, err := rollbackBatchSummary(ctx, tx); err != nil {
			return CompletionResult{}, err
		}
		return failedCompletion(), nil
	}
	return succeeded, nil
}

// completeSummary saves a summary only while it still describes the validated
// draft that would be published.
func (p *Service[R]) completeSummary(ctx context.Context, tx *sql.Tx, c *authorCompletion, succeeded CompletionResult) (CompletionResult, error) {
	out, err := p.readSummaryOutput(ctx, tx, c)
	if err != nil {
		return failedCompletion(), nil
	}
	d, input := c.draft, c.input
	proof, err := p.runs.ValidationProof(ctx, tx, d)
	if c.origin != d.ScriptOrigin || err != nil || testcase.CheckPublication(d.Revision, true, d, proof) != nil ||
		!p.SummaryBindingMatches(c.session, d, input, c.script, c.settings, c.context) ||
		(input.ModuleSummary != nil && !p.runs.Reclaimed(ctx, tx, proof.ID)) ||
		input.ValidationEvidence.AttemptID != proof.AttemptID || d.SummaryRunID == nil || *d.SummaryRunID != c.runID {
		return CompletionResult{Status: "failed", Error: "Acceptance summary no longer matches the current editing session."}, nil
	}
	if err = p.tests.SaveDraftSummary(ctx, tx, c.testID, c.runID, testcase.PublicationSummary{
		Description: out.Description, BackgroundSummary: out.BackgroundSummary, Name: out.Name, SuggestedTags: out.SuggestedTags,
	}); err != nil {
		return CompletionResult{}, err
	}
	return succeeded, nil
}

func (p *Service[R]) readSummaryOutput(ctx context.Context, tx *sql.Tx, c *authorCompletion) (SummaryOutput, error) {
	if c.external != nil {
		return DecodeExternalSummaryOutput(c.external)
	}
	data, err := p.runs.ReadArtifactBytes(ctx, tx, c.runID, c.attemptID, "author.json", MaxAuthorArtifactBytes)
	if err != nil {
		return SummaryOutput{}, err
	}
	return DecodeSummaryOutput(data)
}

// completeAuthoring applies one conversation turn: the script, a checkpoint to
// continue from, the validation Run and the assistant reply.
func (p *Service[R]) completeAuthoring(ctx context.Context, tx *sql.Tx, c *authorCompletion, succeeded CompletionResult) (CompletionResult, error) {
	output, plan, err := p.readAuthorPlan(ctx, tx, c)
	if err != nil {
		return failedCompletion(), nil
	}
	contextMatches := c.input.SkillID == "" || c.input.ContextRevision == c.session.ContextRevision
	snapshotMatches := contextMatches && c.draft.Revision == c.baseRevision && c.draftSourceMatches()
	if !snapshotMatches {
		plan.changed = false
		plan.requestValidation = false
		if c.draft.Revision == c.baseRevision {
			plan.note(notice.ContextChanged.Text())
		}
	}
	var appliedRevision *int
	if plan.changed {
		if c.draft, err = p.tests.SaveDraftScript(ctx, tx, c.draft, plan.script, "ai"); err != nil {
			return CompletionResult{}, err
		}
		applied := c.draft.Revision
		appliedRevision = &applied
	}
	if output.Partial != nil {
		if err = savePartial(ctx, tx, c, *output.Partial, snapshotMatches); err != nil {
			return CompletionResult{}, err
		}
	}
	validationID, err := p.enqueueRequestedValidation(ctx, tx, c, &plan)
	if err != nil {
		return CompletionResult{}, err
	}
	newTestNeeded := output.NewTestNeeded && snapshotMatches && (strings.TrimSpace(c.draft.Script) != "" || c.session.SourceVersionID != nil)
	if _, err = appendAssistantReply(ctx, tx, core.NewID(), c.session.ConversationID, plan.message, c.runID, c.baseRevision,
		appliedRevision, plan.proposedScript, validationID, newTestNeeded, plan.notices); err != nil {
		return CompletionResult{}, err
	}
	var recap *string
	if snapshotMatches {
		recap = output.ConversationSummary
	}
	if _, err = advanceEditingRecap(ctx, tx, c.session.ID, recap); err != nil {
		return CompletionResult{}, err
	}
	if err = p.tests.ClearDraftSummary(ctx, tx, c.testID); err != nil {
		return CompletionResult{}, err
	}
	return succeeded, nil
}

func (p *Service[R]) readAuthorPlan(ctx context.Context, tx *sql.Tx, c *authorCompletion) (AuthorOutput, authorPlan, error) {
	output, err := p.readAuthorOutput(ctx, tx, c)
	if err != nil {
		return output, authorPlan{}, err
	}
	if partial := output.Partial; partial != nil {
		if partial.Checkpoint != nil && !AuthorCanUpdateDraft(c.input) ||
			partial.Usage != nil && !ValidAuthorUsage(partial.Usage, c.input.Budget) {
			return output, authorPlan{}, core.ErrInvalid
		}
	}
	plan, err := planAuthorResult(c.draft.Draft, c.baseRevision, output)
	if err != nil {
		return output, plan, err
	}
	return output, plan, guardRepair(c.input, c.draft, &plan)
}

func (p *Service[R]) readAuthorOutput(ctx context.Context, tx *sql.Tx, c *authorCompletion) (AuthorOutput, error) {
	if c.external != nil {
		return decodeExternalAuthorOutput(c.external)
	}
	data, err := p.runs.ReadArtifactBytes(ctx, tx, c.runID, c.attemptID, "author.json", MaxAuthorArtifactBytes)
	if err != nil {
		return AuthorOutput{}, err
	}
	return DecodeAuthorOutput(data)
}

// savePartial records unfinished work. Only a matching snapshot can be
// continued, and only a checkpoint names the revision it was applied to.
func savePartial(ctx context.Context, tx *sql.Tx, c *authorCompletion, output AuthorPartialOutput, snapshotMatches bool) error {
	partial := AuthorPartial{AuthorPartialOutput: output, Notices: notice.FromWorker(output.NextStep)}
	var continuationContext *int64
	if snapshotMatches {
		next := c.session.ContextRevision + 1
		continuationContext = &next
		if output.Checkpoint != nil {
			applied := c.draft.Revision
			partial.AppliedRevision = &applied
		}
	}
	_, err := savePartialResult(ctx, tx, c.runID, core.JSONText(partial), continuationContext)
	return err
}

// enqueueRequestedValidation queues the validation the turn asked for. When the
// workspace cannot run it now, the draft is kept and the reply says why.
func (p *Service[R]) enqueueRequestedValidation(ctx context.Context, tx *sql.Tx, c *authorCompletion, plan *authorPlan) (*string, error) {
	if !plan.requestValidation {
		return nil, nil
	}
	err := p.workspaces.RequireActiveWorkspace(ctx, tx, c.session.WorkspaceID)
	if err == nil {
		_, _, err = p.executionForDraft(ctx, tx, c.draft)
	}
	switch {
	case errors.Is(err, workspacedomain.ErrArchiving):
		plan.note(notice.ValidationArchiving.Text())
		return nil, p.runs.RecordArchiveProgress(ctx, tx, c.runID)
	case errors.Is(err, workspacedomain.ErrScopeConfirmation):
		plan.note(notice.ValidationScopeMissing.Text())
		return nil, nil
	case err != nil:
		return nil, err
	}
	validation, err := p.runs.EnqueueValidation(ctx, tx, c.draft, c.runID)
	if errors.Is(err, core.ErrAgentUnavailable) || errors.Is(err, core.ErrForbidden) {
		plan.note(notice.ValidationNotQueued.Text())
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &validation, nil
}
