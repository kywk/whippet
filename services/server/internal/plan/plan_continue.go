package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/notice"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

var StageCheckpointPause = notice.StageCheckpointSaved.Text().Message

type StageContinueRequest struct {
	PlanRevision   int    `json:"planRevision"`
	SourceRunID    string `json:"sourceRunId"`
	ModuleRevision int    `json:"moduleRevision"`
	Confirmed      bool   `json:"confirmed"`
}

// Excludes only this Stage's changing execution fields. The entire ready prefix,
// remaining suffix, parent decomposition, binding names and boundary stay pinned.
func planStageBinding(plan *Plan, stageID, moduleID string) (string, error) {
	for i, stage := range plan.Stages {
		if stage.ID != stageID {
			continue
		}
		contract := stage.PlanStageInput
		contract.ModuleTestID = moduleID
		return core.JSONText(map[string]any{"planId": plan.ID, "testId": plan.TestID, "editingSessionId": plan.EditingSessionID,
			"baseRevision": plan.BaseRevision, "contextRevision": plan.ContextRevision, "throughStageId": plan.ThroughStageID,
			"stage": contract, "decomposition": stage.Decomposition, "prefix": plan.Stages[:i], "suffix": plan.Stages[i+1:]}), nil
	}
	return "", core.ErrConflict
}
func savePlanStageBinding(ctx context.Context, tx *sql.Tx, plan *Plan, stage *PlanStage, moduleID, runID string) error {
	binding, err := planStageBinding(plan, stage.ID, moduleID)
	if err != nil {
		return err
	}
	err = insertStageBinding(ctx, tx, runID, plan.ID, stage.ID, binding)
	return err
}

func (p *Service) ContinuePlanStage(ctx context.Context, id, stageID string, request StageContinueRequest) (*Plan, error) {
	if !core.ValidID(id) || stageID == "" || request.PlanRevision < 1 || !core.ValidID(request.SourceRunID) || request.ModuleRevision < 1 || !request.Confirmed {
		return nil, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	plan, d, session, err := p.LockPlan(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err = core.AuthorizeWorkspace(ctx, session.WorkspaceID); err != nil {
		return nil, err
	}
	if active, e := externalPlan(ctx, tx, id); e != nil {
		return nil, e
	} else if active {
		return nil, core.ErrConflict
	}
	var oldStage string
	var oldRequest, result []byte
	err = readContinuation(ctx, tx, id, request.SourceRunID).Scan(&oldStage, &oldRequest, &result)
	if err == nil {
		var prior StageContinueRequest
		var saved Plan
		if json.Unmarshal(oldRequest, &prior) != nil || prior != request || oldStage != stageID || json.Unmarshal(result, &saved) != nil {
			return nil, core.ErrConflict
		}
		return &saved, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if plan.Revision != request.PlanRevision || plan.Status != "stopped" || core.StringValue(plan.Error) != StageCheckpointPause || plan.ValidationRunID != nil || d.Revision != plan.BaseRevision || session.ContextRevision != plan.ContextRevision {
		return nil, core.ErrConflict
	}
	// Match all other Plan writers: Use Case first, then Module Tests in stable
	// order. Module completion never takes a Plan row lock in reverse.
	if err = p.lockModules(ctx, tx, plan); err != nil {
		return nil, err
	}
	stage, err := p.continuableStage(ctx, tx, plan, stageID, session.WorkspaceID, request)
	if err != nil {
		return nil, err
	}
	checkpoint, err := p.authors.LockPlanContinuationSource(ctx, tx, request.SourceRunID, session.WorkspaceID)
	if err != nil {
		return nil, core.DBError(err)
	}
	var source author.AuthorInput
	var partial author.AuthorPartial
	if json.Unmarshal(checkpoint.Input, &source) != nil || json.Unmarshal(checkpoint.Partial, &partial) != nil || !author.ModuleCheckpointAuthor(source) || source.Platform.PlanID == nil || *source.Platform.PlanID != id || core.StringValue(source.Platform.StageID) != stageID || source.EditingSessionID != checkpoint.Session || checkpoint.Test != stage.ModuleTestID || checkpoint.Engine != "builtin" || checkpoint.Status != "succeeded" || !checkpoint.Released || checkpoint.Cancelled || partial.Reason != "checkpoint_saved" || partial.Checkpoint == nil || partial.Checkpoint.ModuleHash == nil || !partial.Checkpoint.SelfTestPassed || partial.AppliedRevision == nil || *partial.AppliedRevision != request.ModuleRevision || checkpoint.ContextRevision == nil {
		return nil, core.ErrConflict
	}
	md, ms, err := p.tests.RequireEditingDraft(ctx, tx, checkpoint.Test, checkpoint.Session)
	if err != nil {
		return nil, err
	}
	if md.Revision != request.ModuleRevision || ms.ContextRevision != *checkpoint.ContextRevision || ms.ConversationID != source.ConversationID || md.Module == nil || core.ScriptHash(md.Script) != partial.Checkpoint.ScriptHash || testcase.ModuleCheckpointHash(md.Module) != *partial.Checkpoint.ModuleHash {
		return nil, core.ErrConflict
	}
	active, err := p.runs.HasPlanContinuationWork(ctx, tx, ms.ID, session.ID, id)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, core.ErrConflict
	}
	chain, err := author.ReadAuthorChainBudget(ctx, tx, request.SourceRunID)
	if err != nil {
		return nil, err
	}
	if err = checkContinuationContract(ctx, tx, plan, stage, checkpoint.Test, chain); err != nil {
		return nil, err
	}
	next, err := author.NextAuthorChainBudget(chain, source, partial.Usage)
	if err != nil {
		return nil, err
	}
	input := source
	input.BaseRevision = md.Revision
	input.ContextRevision = ms.ContextRevision + 1
	input.Platform = &author.AuthorPlatform{PlanID: &plan.ID, StageID: &stage.ID, Module: md.Module}
	input.ConversationSummary = ms.ConversationSummary
	opening := notice.ContinueStage.Text()
	message := opening.Message + "\n" + partial.NextStep
	input.Messages = append(append([]core.ChatMessage{}, source.Messages...), core.ChatMessage{Role: "user", Content: message})
	chars := 0
	for _, m := range input.Messages {
		chars += utf8.RuneCountInString(m.Content)
	}
	if len(input.Messages) > 12 || chars > 32000 {
		return nil, core.ErrConflict
	} // Never truncate approved goals.
	auth, proposal, err := p.authors.PrepareAuthor(ctx, tx, md, &input)
	if err != nil {
		return nil, err
	}
	if err = author.SnapshotAuthor(&input); err != nil {
		return nil, err
	}
	// Intersect fresh capabilities with the original ceiling, including login.
	input.AllowedTools = slices.DeleteFunc(append([]string{}, input.AllowedTools...), func(name string) bool {
		return !slices.Contains(source.AllowedTools, name)
	})
	if err = next.Constrain(&input); err != nil {
		return nil, err
	}
	run, err := p.authors.EnqueueAuthorSnapshot(ctx, tx, md, input, author.EnqueueBinding{AuthorizationRevision: auth, ScopeProposalID: proposal,
		ChainBudget: next})
	if err != nil {
		return nil, err
	}
	if err = author.SameModuleContinuationSnapshot(ctx, tx, request.SourceRunID, run.ID); err != nil {
		return nil, err
	}
	if err = p.authors.AppendPlanRequest(ctx, tx, core.NewID(), ms.ConversationID, message, run.ID, md.Revision, append([]notice.Text{opening}, partial.Notices...)...); err != nil {
		return nil, err
	}
	if err = p.tests.AdvancePlanContext(ctx, tx, ms.ID); err != nil {
		return nil, err
	}
	if err = p.authors.RecordPlanContinuation(ctx, tx, request.SourceRunID, run.ID, ms.ID, md.Revision); err != nil {
		return nil, err
	}
	stage.AuthorRunID = &run.ID
	plan.Status = "running"
	plan.setError(nil)
	plan.Revision++
	if err = resumePlan(ctx, tx, id, plan.Revision, plan.Stages); err != nil {
		return nil, err
	}
	if err = insertContinuation(ctx, tx, request.SourceRunID, run.ID, id, stageID, request.PlanRevision, core.JSONText(request), core.JSONText(plan)); err != nil {
		return nil, err
	}
	return plan, tx.Commit()
}

// continuableStage returns the one unfinished Stage a checkpoint may resume.
// Every earlier Stage must still be ready and every later one untouched.
func (p *Service) continuableStage(ctx context.Context, tx *sql.Tx, plan *Plan, stageID, workspaceID string, request StageContinueRequest) (*PlanStage, error) {
	index := slices.IndexFunc(plan.Stages, func(s PlanStage) bool { return s.ID == stageID })
	if index < 0 {
		return nil, core.ErrNotFound
	}
	stage := &plan.Stages[index]
	if stage.Status != "authoring" || stage.Action == "reuse" || core.StringValue(stage.AuthorRunID) != request.SourceRunID || stage.CandidateVersionID != nil || stage.ValidationRunID != nil || stage.DraftRevision == nil || *stage.DraftRevision != request.ModuleRevision {
		return nil, core.ErrConflict
	}
	for _, prior := range plan.Stages[:index] {
		if prior.Status != "ready" || p.retryPriorStage(ctx, tx, plan, prior, workspaceID) != nil {
			return nil, core.ErrConflict
		}
	}
	for _, later := range plan.Stages[index+1:] {
		if later.Status != "pending" {
			return nil, core.ErrConflict
		}
	}
	return stage, nil
}

// checkContinuationContract requires the Plan around the Stage, and the budget
// reserved for it, to be the ones its first author Run was given.
func checkContinuationContract(ctx context.Context, tx *sql.Tx, plan *Plan, stage *PlanStage, moduleID string, chain author.ChainBudget) error {
	binding, err := planStageBinding(plan, stage.ID, moduleID)
	if err != nil {
		return err
	}
	var same bool
	if err = checkStageBinding(ctx, tx, chain.RootRunID, plan.ID, stage.ID, binding).Scan(&same); err != nil {
		return core.DBError(err)
	}
	if !same {
		return core.ErrConflict
	}
	// A split child reuses its original root reservation; it must never call the
	// initial applyStageSplit/enqueue path, which correctly rejects used credit.
	policy, _, err := readStageSplit(ctx, tx, plan.ID, stage.ID)
	if err != nil {
		return err
	}
	if policy == nil {
		if stage.Decomposition != nil {
			return core.ErrConflict
		}
		return nil
	}
	var root string
	if err = readSplitRun(ctx, tx, plan.ID, stage.ID).Scan(&root); err != nil {
		return err
	}
	allocation, ok := policy.Allocations[stage.ID]
	if !ok || root != chain.RootRunID || core.JSONText(allocation) != core.JSONText(chain.Limit) {
		return core.ErrConflict
	}
	return nil
}
