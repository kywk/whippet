package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type StageRetryRequest struct {
	PlanRevision          int    `json:"planRevision"`
	ModuleRevision        int    `json:"moduleRevision"`
	ModuleContextRevision int64  `json:"moduleContextRevision"`
	Confirmed             bool   `json:"confirmed"`
	Content               string `json:"content"`
}
type StageRetrySource struct {
	ModuleTestID          string  `json:"moduleTestId"`
	EditingSessionID      string  `json:"editingSessionId"`
	ModuleRevision        int     `json:"moduleRevision"`
	ModuleContextRevision int64   `json:"moduleContextRevision"`
	AuthorRunID           string  `json:"authorRunId"`
	AuthorStatus          string  `json:"authorStatus"`
	ValidationRunID       *string `json:"validationRunId"`
	ValidationStatus      *string `json:"validationStatus"`
	Reclaimed             bool    `json:"reclaimed"`
}
type StageRetry struct {
	Eligible     bool              `json:"eligible"`
	Reason       *string           `json:"reason"`
	PlanRevision int               `json:"planRevision"`
	Source       *StageRetrySource `json:"source"`
}

func retryReason(r StageRetry, reason string) StageRetry { r.Reason = &reason; return r }
func retryFailure(status string) bool                    { return status == "failed" || status == "timed_out" }
func retryCancelled(status string) bool {
	return status == "cancelled" || status == "cancelling" || status == "interrupted"
}

// Pure SELECTs only. In POST the caller first locks the Workspace, Tests and Plan.
func (p *Service) inspectStageRetry(ctx context.Context, tx *sql.Tx, plan *Plan, stageID string) (StageRetry, error) {
	r := StageRetry{PlanRevision: plan.Revision}
	index := -1
	for i, s := range plan.Stages {
		if s.ID == stageID {
			index = i
		}
	}
	if index < 0 {
		return r, core.ErrNotFound
	}
	stage := plan.Stages[index]
	if policy, _, e := readStageSplit(ctx, tx, plan.ID, stage.ID); e != nil {
		return r, e
	} else if policy != nil {
		return retryReason(r, "split_budget_reserved"), nil
	}
	workspaceID, err := p.tests.ReadUseCaseEditingWorkspace(ctx, tx, plan.TestID, plan.EditingSessionID)
	if err != nil {
		return r, core.DBError(err)
	}
	if err := core.AuthorizeWorkspace(ctx, workspaceID); err != nil {
		return r, err
	}
	if plan.Status != "stopped" {
		return retryReason(r, "plan_not_stopped"), nil
	}
	var cancelled bool
	if err := checkPlanCancellation(ctx, tx, plan.ID).Scan(&cancelled); err != nil {
		return r, err
	}
	if cancelled || core.StringValue(plan.Error) == "cancelled" {
		return retryReason(r, "cancelled"), nil
	}
	composeRepair := stage.Status == "ready" && index == len(plan.Stages)-1 && plan.ValidationRunID != nil
	if stage.Status != "failed" && !composeRepair || (stage.Action != "create" && stage.Action != "modify") {
		return retryReason(r, "stage_not_retryable"), nil
	}
	if composeRepair {
		failed, err := p.runs.HasPlanComposeFailure(ctx, tx, *plan.ValidationRunID, plan.TestID, plan.EditingSessionID, workspaceID, plan.BaseRevision)
		if err != nil {
			return r, err
		}
		if !failed {
			return retryReason(r, "stage_not_retryable"), nil
		}
	}
	for _, s := range plan.Stages[index+1:] {
		if s.Status != "pending" {
			return retryReason(r, "stage_not_retryable"), nil
		}
	}
	if stage.AuthorRunID == nil || stage.ModuleTestID == "" {
		return retryReason(r, "source_unavailable"), nil
	}
	run, err := p.runs.ReadPlanRetrySource(ctx, tx, *stage.AuthorRunID)
	if errors.Is(err, sql.ErrNoRows) {
		return retryReason(r, "source_unavailable"), nil
	}
	if err != nil {
		return r, err
	}
	source := StageRetrySource{ModuleTestID: run.Test, EditingSessionID: run.Session, AuthorStatus: run.Status}
	released, cancelRequested := run.Released, run.Cancelled
	var input author.AuthorInput
	if json.Unmarshal(run.Input, &input) != nil || input.SkillID != "module-authoring" || input.Platform == nil || core.StringValue(input.Platform.PlanID) != plan.ID || core.StringValue(input.Platform.StageID) != stage.ID || input.EditingSessionID != source.EditingSessionID || source.ModuleTestID != stage.ModuleTestID || run.Workspace != workspaceID || run.Kind != "module" || input.BaseRevision != run.DraftRevision {
		return retryReason(r, "source_unavailable"), nil
	}
	if cancelRequested {
		return retryReason(r, "cancelled"), nil
	}
	source.AuthorRunID = *stage.AuthorRunID
	source.ModuleRevision = input.BaseRevision
	source.ModuleContextRevision = input.ContextRevision
	if retryCancelled(source.AuthorStatus) {
		return retryReason(r, "cancelled"), nil
	}
	var candidateHash string
	if source.AuthorStatus == "succeeded" {
		if stage.CandidateVersionID == nil || stage.ValidationRunID == nil {
			return retryReason(r, "source_unavailable"), nil
		}
		var vr string
		var validationReleased bool
		err = readRetryCandidate(ctx, tx, *stage.CandidateVersionID, plan.ID, stage.ID, source.AuthorRunID, source.ModuleTestID, source.EditingSessionID, *stage.ValidationRunID).Scan(&source.ModuleRevision, &source.ModuleContextRevision, &candidateHash, &vr, &validationReleased, &cancelRequested)
		if errors.Is(err, sql.ErrNoRows) {
			return retryReason(r, "source_unavailable"), nil
		}
		if err != nil {
			return r, err
		}
		if cancelRequested {
			return retryReason(r, "cancelled"), nil
		}
		source.ValidationRunID = stage.ValidationRunID
		source.ValidationStatus = &vr
		released = released && validationReleased
		if retryCancelled(vr) {
			return retryReason(r, "cancelled"), nil
		}
		if !retryFailure(vr) && !(composeRepair && vr == "succeeded") {
			return retryReason(r, "stage_not_retryable"), nil
		}
	} else if !retryFailure(source.AuthorStatus) {
		return retryReason(r, "stage_not_retryable"), nil
	}
	r.Source = &source
	ms, err := p.tests.ReadEditing(ctx, tx, source.ModuleTestID, source.EditingSessionID)
	if errors.Is(err, core.ErrNotFound) || (err == nil && (ms.Status != "active" || ms.WorkspaceID != workspaceID)) {
		return retryReason(r, "session_closed"), nil
	}
	if err != nil {
		return r, err
	}
	us, err := p.tests.ReadEditing(ctx, tx, plan.TestID, plan.EditingSessionID)
	if err != nil {
		return r, err
	}
	if us.Status != "active" {
		return retryReason(r, "session_closed"), nil
	}
	pending, err := p.runs.HasPlanRetryWork(ctx, tx, ms.ID, us.ID)
	if err != nil {
		return r, err
	}
	source.Reclaimed = released && !pending
	if !source.Reclaimed {
		return retryReason(r, "reclaim_pending"), nil
	}
	md, err := p.tests.ReadDraftState(ctx, tx, source.ModuleTestID)
	if errors.Is(err, core.ErrNotFound) {
		return retryReason(r, "snapshot_mismatch"), nil
	}
	if err != nil {
		return r, err
	}
	ud, err := p.tests.ReadDraftState(ctx, tx, plan.TestID)
	if errors.Is(err, core.ErrNotFound) {
		return retryReason(r, "snapshot_mismatch"), nil
	}
	if err != nil {
		return r, err
	}
	if md.EditingSessionID != ms.ID || md.Revision != source.ModuleRevision || ms.ContextRevision != source.ModuleContextRevision || ud.EditingSessionID != us.ID || ud.Revision != plan.BaseRevision || us.ContextRevision != plan.ContextRevision {
		return retryReason(r, "snapshot_mismatch"), nil
	}
	if candidateHash != "" {
		snap, e := ModuleSummarySnapshot(md)
		if e != nil || snap.BundleHash != candidateHash || md.ValidationRunID == nil || *md.ValidationRunID != *source.ValidationRunID {
			return retryReason(r, "snapshot_mismatch"), nil
		}
	}
	if composeRepair && p.retryPriorStage(ctx, tx, plan, stage, workspaceID) != nil {
		return retryReason(r, "snapshot_mismatch"), nil
	}
	for _, prior := range plan.Stages[:index] {
		if prior.Status != "ready" || p.retryPriorStage(ctx, tx, plan, prior, workspaceID) != nil {
			return retryReason(r, "prior_stage_invalid"), nil
		}
	}
	probe := author.EditingAuthorInput(ms, md, "module-authoring", nil)
	if _, _, err = p.authors.PrepareAuthor(ctx, tx, md, &probe); err != nil {
		if errors.Is(err, workspace.ErrScopeConfirmation) || errors.Is(err, core.ErrConflict) {
			return retryReason(r, "scope_unavailable"), nil
		}
		return r, err
	}
	r.Eligible = true
	return r, nil
}

func (p *Service) retryPriorStage(ctx context.Context, tx *sql.Tx, plan *Plan, stage PlanStage, workspace string) error {
	if stage.Action == "reuse" {
		_, err := p.versions.ResolveModuleDependencies(ctx, tx, workspace, []testcase.Stage{{ID: stage.ID, Title: stage.Title, Kind: "module", ModuleTestID: stage.ModuleTestID, ModuleVersionID: stage.ModuleVersionID, Args: map[string]testcase.StageArgument{}}})
		return err
	}
	if stage.CandidateVersionID == nil || stage.ValidationRunID == nil || stage.AuthorRunID == nil {
		return core.ErrConflict
	}
	var sid, hash string
	var rev int
	var cr int64
	if err := readPriorCandidate(ctx, tx, *stage.CandidateVersionID, plan.ID, stage.ID, stage.ModuleTestID, *stage.AuthorRunID, workspace).Scan(&sid, &rev, &cr, &hash); err != nil {
		return err
	}
	s, err := p.tests.ReadEditing(ctx, tx, stage.ModuleTestID, sid)
	if err != nil {
		return err
	}
	d, err := p.tests.ReadDraftState(ctx, tx, stage.ModuleTestID)
	if err != nil {
		return err
	}
	if s.Status != "active" || s.ContextRevision != cr || d.EditingSessionID != sid || d.Revision != rev || d.ValidationRunID == nil || *d.ValidationRunID != *stage.ValidationRunID || !p.runs.RunReclaimed(ctx, tx, *stage.AuthorRunID) || !p.runs.RunReclaimed(ctx, tx, *stage.ValidationRunID) {
		return core.ErrConflict
	}
	snap, err := ModuleSummarySnapshot(d)
	if err != nil || snap.BundleHash != hash {
		return core.ErrConflict
	}
	proof, err := p.runs.ReadValidationProof(ctx, tx, d, false)
	if err != nil {
		return err
	}
	return testcase.CheckPublication(rev, true, d, proof)
}

func (p *Service) StageRetry(ctx context.Context, id, stage string) (StageRetry, error) {
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return StageRetry{}, err
	}
	defer tx.Rollback()
	plan, err := readByID(ctx, tx, id)
	if err != nil {
		return StageRetry{}, err
	}
	r, err := p.inspectStageRetry(ctx, tx, plan, stage)
	if err != nil {
		return r, err
	}
	if active, e := externalPlan(ctx, tx, id); e != nil {
		return r, e
	} else if active {
		r.Eligible = false
	}
	return r, tx.Commit()
}

func (p *Service) RetryPlanStage(ctx context.Context, id, stageID string, request StageRetryRequest) (*Plan, error) {
	if request.PlanRevision < 1 || request.ModuleRevision < 1 || request.ModuleContextRevision < 0 || !request.Confirmed || author.ValidateUserMessage(request.Content) != nil {
		return nil, core.ErrInvalid
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Lock the Use Case first, as all existing Plan operations do. Module locks are
	// stable ordered; no Module completion acquires a Plan row lock in reverse.
	plan, err := readByID(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	workspaceID, err := p.tests.ReadUseCaseEditingWorkspace(ctx, tx, plan.TestID, plan.EditingSessionID)
	if err != nil {
		return nil, core.DBError(err)
	}
	if err = core.AuthorizeWorkspace(ctx, workspaceID); err != nil {
		return nil, err
	}
	if _, err = p.tests.LockEditingTest(ctx, tx, plan.TestID); err != nil {
		return nil, err
	}
	plan, err = lockByID(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	var oldStage string
	var oldRequest, result []byte
	err = readRetry(ctx, tx, id, request.PlanRevision).Scan(&oldStage, &oldRequest, &result)
	if err == nil {
		var prior StageRetryRequest
		if json.Unmarshal(oldRequest, &prior) != nil || prior != request || oldStage != stageID {
			return nil, core.ErrConflict
		}
		var saved Plan
		if json.Unmarshal(result, &saved) != nil {
			return nil, core.ErrConflict
		}
		return &saved, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	exists := false
	for _, s := range plan.Stages {
		if s.ID == stageID {
			exists = true
		}
	}
	if !exists {
		return nil, core.ErrNotFound
	}
	if plan.Revision != request.PlanRevision {
		return nil, core.ErrConflict
	}
	if active, e := externalPlan(ctx, tx, id); e != nil {
		return nil, e
	} else if active {
		return nil, core.ErrConflict
	}
	if err = p.lockModules(ctx, tx, plan); err != nil {
		return nil, err
	}
	eligibility, err := p.inspectStageRetry(ctx, tx, plan, stageID)
	if err != nil {
		return nil, err
	}
	source := eligibility.Source
	if !eligibility.Eligible || source == nil || source.ModuleRevision != request.ModuleRevision || source.ModuleContextRevision != request.ModuleContextRevision {
		return nil, core.ErrConflict
	}
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, source.ModuleTestID, source.EditingSessionID)
	if err != nil {
		return nil, err
	}
	var stage *PlanStage
	for i := range plan.Stages {
		if plan.Stages[i].ID == stageID {
			stage = &plan.Stages[i]
		}
	}
	run, err := p.enqueuePlanModuleAuthor(ctx, tx, plan, stage, d, s, request.Content)
	if err != nil {
		return nil, err
	}
	stage.Status = "authoring"
	stage.AuthorRunID = &run.ID
	stage.ValidationRunID = nil
	stage.CandidateVersionID = nil
	stage.DraftRevision = &d.Revision
	stage.Error = nil
	plan.Status = "running"
	plan.ValidationRunID = nil
	plan.Revision++
	plan.setError(nil)
	if err = restartPlan(ctx, tx, id, plan.Revision, plan.Stages); err != nil {
		return nil, err
	}
	if err = insertRetry(ctx, tx, id, request.PlanRevision, stageID, core.JSONText(request), source.AuthorRunID, source.ValidationRunID, run.ID, core.JSONText(plan)); err != nil {
		return nil, err
	}
	return plan, tx.Commit()
}

func (p *Service) lockModules(ctx context.Context, tx *sql.Tx, plan *Plan) error {
	ids := []string{}
	seen := map[string]bool{}
	for _, s := range plan.Stages {
		if s.Action != "reuse" && s.ModuleTestID != "" && !seen[s.ModuleTestID] {
			ids = append(ids, s.ModuleTestID)
			seen[s.ModuleTestID] = true
		}
	}
	sort.Strings(ids)
	for _, test := range ids {
		if _, err := p.tests.LockEditingTest(ctx, tx, test); err != nil {
			return err
		}
	}
	return nil
}
