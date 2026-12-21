package author

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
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
}

func planAuthorResult(current testcase.Draft, baseRevision int, output AuthorOutput) (authorPlan, error) {
	plan := authorPlan{message: *output.Message, script: current.Script, proposedScript: output.Script}
	if current.Revision != baseRevision {
		plan.message += "\n\n草稿已在此回合後修改，建議未自動套用或驗證；請先檢視差異。"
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

func (p *Service[R]) readAuthorOutput(ctx context.Context, tx *sql.Tx, runID, attemptID string) (AuthorOutput, error) {
	data, err := p.runs.ReadArtifactBytes(ctx, tx, runID, attemptID, "author.json", MaxAuthorArtifactBytes)
	if err != nil {
		return AuthorOutput{}, err
	}
	return DecodeAuthorOutput(data)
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
		var session testcase.EditingSession
		if sessionID != nil {
			session, err = p.tests.ReadEditing(ctx, tx, testID, *sessionID)
		}
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
		if sessionID == nil || err != nil || session.Status != "active" {
			result = CompletionResult{Status: "cancelled", Error: "The editing session is closed; this result was not applied."}
		} else {
			d, readErr := p.tests.LockDraftState(ctx, tx, testID)
			if readErr != nil && !errors.Is(readErr, core.ErrNotFound) {
				return readErr
			}
			if readErr != nil || d.EditingSessionID != session.ID {
				result = CompletionResult{Status: "cancelled", Error: "The editing session is closed; this result was not applied."}
			} else {
				var input AuthorInput
				settings, settingsErr := workspacedomain.DecodeSettings(rawSettings)
				runContext, contextErr := workspacedomain.DecodeContext(rawContext)
				if settingsErr == nil {
					settingsErr = contextErr
				}
				if json.Unmarshal(rawInput, &input) != nil || settingsErr != nil || input.BaseRevision != baseRevision || input.ConversationID != session.ConversationID {
					result = CompletionResult{Status: "failed", Error: AuthorFailureMessage}
				} else if input.SkillID == "usecase-planner" || input.SkillID == "module-authoring" {
					if origin != d.ScriptOrigin || script != d.Script || !workspacedomain.SameSettings(settings, d.WorkspaceSettings) || !workspacedomain.SameContext(runContext, d.WorkspaceContext) {
						result = CompletionResult{Status: "failed", Error: AuthorFailureMessage}
					} else {
						if _, err = beginPlatformCompletion(ctx, tx); err != nil {
							return err
						}
						var completionErr error
						if input.SkillID == "module-authoring" {
							completionErr = p.plans.CompleteModule(ctx, tx, runID, attemptID, input, d, session, externalOutput)
						} else {
							completionErr = p.plans.CompletePlanner(ctx, tx, runID, attemptID, input, d, session, externalOutput)
						}
						if completionErr != nil {
							if _, err = rollbackPlatformCompletion(ctx, tx); err != nil {
								return err
							}
							result = CompletionResult{Status: "failed", Error: AuthorFailureMessage}
						}
						if _, err = releasePlatformCompletion(ctx, tx); err != nil {
							return err
						}
					}
				} else if input.SkillID == "acceptance-summary" && input.Batch != nil {
					if _, err = beginBatchSummary(ctx, tx); err != nil {
						return err
					}
					if e := p.plans.CompleteSummary(ctx, tx, runID, attemptID, input, d, session, externalOutput); e != nil {
						if _, err = rollbackBatchSummary(ctx, tx); err != nil {
							return err
						}
						result = CompletionResult{Status: "failed", Error: AuthorFailureMessage}
					}
				} else if input.SkillID == "acceptance-summary" {
					data, outputErr := externalOutput, error(nil)
					if data == nil {
						data, outputErr = p.runs.ReadArtifactBytes(ctx, tx, runID, attemptID, "author.json", MaxAuthorArtifactBytes)
					}
					var out SummaryOutput
					if outputErr == nil {
						if externalOutput != nil {
							out, outputErr = DecodeExternalSummaryOutput(data)
						} else {
							out, outputErr = DecodeSummaryOutput(data)
						}
					}
					if outputErr != nil {
						result = CompletionResult{Status: "failed", Error: AuthorFailureMessage}
					} else {
						proof, proofErr := p.runs.ValidationProof(ctx, tx, d)
						if origin != d.ScriptOrigin || proofErr != nil || testcase.CheckPublication(d.Revision, true, d, proof) != nil || !p.SummaryBindingMatches(session, d, input, script, settings, runContext) ||
							(input.ModuleSummary != nil && !p.runs.Reclaimed(ctx, tx, proof.ID)) || input.ValidationEvidence.AttemptID != proof.AttemptID || d.SummaryRunID == nil || *d.SummaryRunID != runID {
							result = CompletionResult{Status: "failed", Error: "Acceptance summary no longer matches the current editing session."}
						} else if err = p.tests.SaveDraftSummary(ctx, tx, testID, runID, testcase.PublicationSummary{
							Description: out.Description, BackgroundSummary: out.BackgroundSummary, Name: out.Name, SuggestedTags: out.SuggestedTags,
						}); err != nil {
							return err
						}
					}
				} else if input.SkillID != "" && (input.SkillID != "test-author" || input.SkillVersion != "1" || input.EditingSessionID != session.ID) {
					result = CompletionResult{Status: "failed", Error: AuthorFailureMessage}
				} else {
					output, outputErr := AuthorOutput{}, error(nil)
					if externalOutput != nil {
						output, outputErr = decodeExternalAuthorOutput(externalOutput)
					} else {
						output, outputErr = p.readAuthorOutput(ctx, tx, runID, attemptID)
					}
					var plan authorPlan
					if outputErr == nil && output.Partial != nil && output.Partial.Checkpoint != nil && !AuthorCanUpdateDraft(input) {
						outputErr = core.ErrInvalid
					}
					if outputErr == nil && output.Partial != nil && output.Partial.Usage != nil && !ValidAuthorUsage(output.Partial.Usage, input.Budget) {
						outputErr = core.ErrInvalid
					}
					if outputErr == nil {
						plan, outputErr = planAuthorResult(d.Draft, baseRevision, output)
						if outputErr == nil {
							outputErr = guardRepair(input, d, &plan)
						}
					}
					if outputErr != nil {
						result = CompletionResult{Status: "failed", Error: AuthorFailureMessage}
					} else {
						contextMatches := input.SkillID == "" || input.ContextRevision == session.ContextRevision
						snapshotMatches := origin == d.ScriptOrigin && contextMatches && d.Revision == baseRevision && script == d.Script && workspacedomain.SameSettings(settings, d.WorkspaceSettings) && workspacedomain.SameContext(runContext, d.WorkspaceContext)
						if !snapshotMatches {
							plan.changed = false
							plan.requestValidation = false
							if d.Revision == baseRevision {
								plan.message += "\n\n編輯背景已變更，建議未自動套用或驗證；請先檢視差異。"
							}
						}
						var appliedRevision *int
						if plan.changed {
							d, err = p.tests.SaveDraftScript(ctx, tx, d, plan.script, "ai")
							if err != nil {
								return err
							}
							applied := d.Revision
							appliedRevision = &applied
						}
						if output.Partial != nil {
							partial := AuthorPartial{AuthorPartialOutput: *output.Partial}
							var continuationContext *int64
							if snapshotMatches {
								nextContext := session.ContextRevision + 1
								continuationContext = &nextContext
								if output.Partial.Checkpoint != nil {
									applied := d.Revision
									partial.AppliedRevision = &applied
								}
							}
							if _, err = savePartialResult(ctx, tx, runID, core.JSONText(partial), continuationContext); err != nil {
								return err
							}
						}
						var validationID *string
						if plan.requestValidation {
							permissionErr := p.workspaces.RequireActiveWorkspace(ctx, tx, session.WorkspaceID)
							if permissionErr == nil {
								_, _, permissionErr = p.executionForDraft(ctx, tx, d)
							}
							if permissionErr != nil {
								switch {
								case errors.Is(permissionErr, workspacedomain.ErrArchiving):
									if err := p.runs.RecordArchiveProgress(ctx, tx, runID); err != nil {
										return err
									}
									plan.message += "\n\nworkspace_archiving：工作區封存中，草稿已保留。還原後可另行驗證。"
								case errors.Is(permissionErr, workspacedomain.ErrScopeConfirmation):
									plan.message += "\n\nscope_confirmation_required：AI 套用後的草稿尚無有效確認範圍，未排驗證；草稿已保存。"
								default:
									return permissionErr
								}
								plan.requestValidation = false
							}
						}
						if plan.requestValidation {
							validation, err := p.runs.EnqueueValidation(ctx, tx, d, runID)
							if errors.Is(err, core.ErrAgentUnavailable) || errors.Is(err, core.ErrForbidden) {
								plan.message += "\n\n未排入瀏覽器驗證，請由具權限的使用者在工作區恢復派工後執行。"
							} else if err != nil {
								return err
							} else {
								validationID = &validation
							}
						}
						newTestNeeded := output.NewTestNeeded && snapshotMatches && (strings.TrimSpace(d.Script) != "" || session.SourceVersionID != nil)
						if _, err = appendAssistantReply(ctx, tx, core.NewID(), session.ConversationID, plan.message, runID, baseRevision, appliedRevision, plan.proposedScript, validationID, newTestNeeded); err != nil {
							return err
						}
						var recap *string
						if snapshotMatches {
							recap = output.ConversationSummary
						}
						if _, err = advanceEditingRecap(ctx, tx, session.ID, recap); err != nil {
							return err
						}
						if err = p.tests.ClearDraftSummary(ctx, tx, testID); err != nil {
							return err
						}
					}
				}
			}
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
