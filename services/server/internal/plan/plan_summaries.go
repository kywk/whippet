package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

type PlanSummaryCandidate struct {
	TestID     string `json:"testId"`
	VersionID  string `json:"versionId"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	ModuleKind string `json:"moduleKind"`
	Revision   int    `json:"revision"`
	BundleHash string `json:"bundleHash"`
}
type PlanSummary struct {
	retryReady        bool
	RunID             string                 `json:"runId"`
	PlanID            string                 `json:"planId"`
	PlanRevision      int                    `json:"planRevision"`
	BatchHash         string                 `json:"batchHash"`
	Status            string                 `json:"status"`
	Stale             bool                   `json:"stale"`
	PublishReady      bool                   `json:"publishReady"`
	Message           *string                `json:"message"`
	Description       *string                `json:"description"`
	BackgroundSummary *string                `json:"backgroundSummary"`
	Name              *string                `json:"name"`
	SuggestedTags     []string               `json:"suggestedTags,omitempty"`
	Candidates        []PlanSummaryCandidate `json:"candidates"`
}

func (p *Service) CreatePlanSummary(ctx context.Context, id string, revision int, validation string) (rundomain.Run, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return rundomain.Run{}, err
	}
	defer tx.Rollback()
	plan, d, s, err := p.LockPlan(ctx, tx, id)
	if err != nil {
		return rundomain.Run{}, err
	}
	if plan.Revision != revision || plan.ValidationRunID == nil || *plan.ValidationRunID != validation {
		return rundomain.Run{}, core.ErrConflict
	}
	if err = checkPlanActor(ctx, tx, s.WorkspaceID); err != nil {
		return rundomain.Run{}, err
	}
	run, err := p.ensureSummary(ctx, tx, plan, d, s, true)
	if err != nil {
		return rundomain.Run{}, err
	}
	return run, tx.Commit()
}

func checkPlanActor(ctx context.Context, tx *sql.Tx, workspace string) error {
	actor := core.ActorFromContext(ctx)
	grant := core.WorkspaceGrantFromContext(ctx)
	if actor.User.ID == "" || core.AgentTokenFromContext(ctx).ID != "" || (grant.WorkspaceID != "" && !grant.Permissions.ManageTests) {
		return core.ErrForbidden
	}
	if err := core.AuthorizeWorkspace(ctx, workspace); err != nil {
		return err
	}
	roles := access.RoleStore{}
	site, err := roles.LockActorSiteRole(ctx, tx, actor)
	if err != nil {
		return err
	}
	member, err := roles.ReadMemberRole(ctx, tx, workspace, actor.User.ID)
	if err != nil {
		return err
	}
	if !access.PermissionsForWorkspace(site, member).ManageTests {
		return core.ErrForbidden
	}
	return nil
}

func summaryRetry(ctx context.Context, tx *sql.Tx, run string, input *author.AuthorInput) (*author.ChainBudget, error) {
	chain, err := author.ReadAuthorChainBudget(ctx, tx, run)
	if err != nil {
		return nil, err
	}
	next, err := author.NextAuthorChainBudget(chain, *input, nil)
	if err != nil {
		return nil, err
	}
	return next, next.Constrain(input)
}

// Called under the same editing and Plan locks by POST, completion and recovery.
func (p *Service) ensureSummary(ctx context.Context, tx *sql.Tx, plan *Plan, d testcase.DraftState, s testcase.EditingSession, manual bool) (rundomain.Run, error) {
	var empty rundomain.Run
	id := plan.ID
	batch, err := p.buildPlanBatch(ctx, tx, plan, d, s)
	if err != nil {
		return empty, err
	}
	if external, e := externalPlan(ctx, tx, id); e != nil {
		return empty, e
	} else if external {
		if manual {
			return empty, core.ErrConflict
		}
		_, err = tx.ExecContext(ctx, `UPDATE interactive_execution SET state='waiting_summary',assignment_id=$2,bundle_hash=$3,expires_at=now()+interval '24 hours' WHERE plan_id=$1 AND state='validating' AND plan_revision=$4`, id, core.NewID(), batch.BatchHash, plan.Revision)
		return empty, err
	}
	var existing, status string
	var released bool
	var raw, output []byte
	var binding author.EnqueueBinding
	var input author.AuthorInput
	err = readLatestSummary(ctx, tx, id).Scan(&existing, &status, &released, &raw, &output)
	if err == nil {
		if json.Unmarshal(raw, &input) != nil || input.Batch == nil {
			return empty, core.ErrConflict
		}
		if input.Batch.PlanRevision == plan.Revision {
			hash, e := input.Batch.Hash()
			if e != nil || hash != batch.BatchHash || input.Batch.BatchHash != hash {
				return empty, core.ErrConflict
			}
			if !manual || status == "succeeded" || !core.Terminal(status) {
				slog.DebugContext(ctx, "reuse plan summary", "workspace", s.WorkspaceID, "plan", id, "run", existing, "status", status)
				return p.runs.ReadRun(ctx, tx, existing)
			}
			if !released || !retryFailure(status) {
				return empty, core.ErrConflict
			}
			binding.ChainBudget, err = summaryRetry(ctx, tx, existing, &input)
			if err != nil {
				return empty, core.ErrConflict
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	active, err := p.runs.HasPlanSummaryWork(ctx, tx, s.ID)
	if err != nil {
		return rundomain.Run{}, err
	}
	if active {
		return rundomain.Run{}, core.ErrConflict
	}
	if binding.ChainBudget == nil {
		input = author.EditingAuthorInput(s, d, "acceptance-summary", []core.ChatMessage{{Role: "user", Content: "Summarize this verified Use Case and the complete reused/new/modified Module batch, including coverage and limitations. Do not claim untested behavior."}})
		input.Batch = batch
		input.ValidationEvidence = &batch.UseCase.ValidationEvidence
		if err = author.SnapshotAuthor(&input); err != nil {
			return empty, err
		}
	}
	run, err := p.authors.EnqueueAuthorSnapshot(ctx, tx, d, input, binding)
	if err != nil {
		return rundomain.Run{}, err
	}
	if err = insertSummary(ctx, tx, run.ID, id, batch.BatchHash); err != nil {
		return rundomain.Run{}, err
	}
	retry := 0
	if binding.ChainBudget != nil {
		retry = binding.ChainBudget.Ordinal - 1
	}
	slog.InfoContext(ctx, "stage plan summary", "workspace", s.WorkspaceID, "plan", id, "revision", plan.Revision, "validation", batch.UseCase.ValidationEvidence.RunID, "attempt", batch.UseCase.ValidationEvidence.AttemptID, "run", run.ID, "manual", manual, "retry", retry)
	return run, nil
}

func (p *Service) CompleteSummary(ctx context.Context, tx *sql.Tx, run, attempt string, input author.AuthorInput, d testcase.DraftState, s testcase.EditingSession, externalOutput []byte) error {
	if input.Batch == nil || input.SkillID != "acceptance-summary" || input.Platform != nil || len(input.AllowedTools) != 0 {
		return core.ErrInvalid
	}
	plan, err := lockForSummary(ctx, tx, input.Batch.PlanID, d.TestID)
	if err != nil {
		return err
	}
	current, err := p.buildPlanBatch(ctx, tx, plan, d, s)
	if err != nil {
		return err
	}
	hash, err := input.Batch.Hash()
	if err != nil || hash != input.Batch.BatchHash || hash != current.BatchHash {
		return core.ErrConflict
	}
	data := externalOutput
	if data == nil {
		data, err = p.runs.ReadArtifactBytes(ctx, tx, run, attempt, "author.json", rundomain.MaxAuthorArtifactBytes)
		if err != nil {
			return err
		}
	}
	var out author.SummaryOutput
	if externalOutput != nil {
		out, err = author.DecodeExternalSummaryOutput(data)
	} else {
		out, err = author.DecodeSummaryOutput(data)
	}
	if err != nil {
		return err
	}
	result, err := saveSummaryOutput(ctx, tx, run, core.JSONText(out), plan.ID, hash)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return core.ErrConflict
	}
	return nil
}
func (p *Service) PlanSummary(ctx context.Context, id string) (*PlanSummary, error) {
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Deliberately not lockPlan: GET must not reconcile or mutate Plan state.
	plan, err := readByID(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return p.planSummaryInTx(ctx, tx, plan)
}
func (p *Service) planSummaryInTx(ctx context.Context, tx *sql.Tx, plan *Plan) (*PlanSummary, error) {
	id := plan.ID
	var err error
	var raw, output []byte
	var run, status string
	var released bool
	err = readLatestSummary(ctx, tx, id).Scan(&run, &status, &released, &raw, &output)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var input author.AuthorInput
	if json.Unmarshal(raw, &input) != nil || input.Batch == nil {
		return nil, core.ErrConflict
	}
	batch := input.Batch
	result := &PlanSummary{RunID: run, PlanID: id, PlanRevision: batch.PlanRevision, BatchHash: batch.BatchHash, Status: status, Stale: true, Candidates: []PlanSummaryCandidate{}}
	for _, m := range batch.Modules {
		if m.Mode == "candidate" {
			result.Candidates = append(result.Candidates, PlanSummaryCandidate{m.TestID, m.VersionID, m.Name, m.Module.Slug, m.Module.ModuleKind, m.Revision, m.BundleHash})
		}
	}
	if status == "succeeded" && len(output) > 0 {
		out, e := author.DecodeSummaryOutput(output)
		if e != nil {
			return nil, core.ErrConflict
		}
		result.Message = &out.Message
		result.Description = &out.Description
		result.BackgroundSummary = &out.BackgroundSummary
		result.Name = out.Name
		result.SuggestedTags = out.SuggestedTags
	}
	d, s, err := p.tests.RequireEditingDraft(ctx, tx, plan.TestID, plan.EditingSessionID, testcase.ExistingWorkspaceWork)
	if err == nil {
		current, e := p.buildPlanBatch(ctx, tx, plan, d, s)
		if e == nil {
			hash, e := batch.Hash()
			result.Stale = e != nil || hash != batch.BatchHash || current.BatchHash != hash
		}
	}
	if !result.Stale && released && checkPlanActor(ctx, tx, s.WorkspaceID) == nil {
		switch status {
		case "succeeded":
			err = checkBatchReports(ctx, tx, batch)
			result.PublishReady = err == nil && result.Description != nil
		case "failed", "timed_out":
			_, err = summaryRetry(ctx, tx, run, &input)
			result.retryReady = err == nil
		}
	}
	return result, nil
}
