package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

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
	batch, err := p.buildPlanBatch(ctx, tx, plan, d, s)
	if err != nil {
		return rundomain.Run{}, err
	}
	var existing string
	err = readReusableSummary(ctx, tx, id, batch.BatchHash).Scan(&existing)
	if err == nil {
		return p.runs.ReadRun(ctx, tx, existing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return rundomain.Run{}, err
	}
	active, err := p.runs.HasPlanSummaryWork(ctx, tx, s.ID)
	if err != nil {
		return rundomain.Run{}, err
	}
	if active {
		return rundomain.Run{}, core.ErrConflict
	}
	input := author.EditingAuthorInput(s, d, "acceptance-summary", []core.ChatMessage{{Role: "user", Content: "Summarize this verified Use Case and the complete reused/new/modified Module batch, including coverage and limitations. Do not claim untested behavior."}})
	input.Batch = batch
	input.ValidationEvidence = &batch.UseCase.ValidationEvidence
	run, err := p.authors.EnqueueAuthor(ctx, tx, d, input)
	if err != nil {
		return rundomain.Run{}, err
	}
	if err = insertSummary(ctx, tx, run.ID, id, batch.BatchHash); err != nil {
		return rundomain.Run{}, err
	}
	return run, tx.Commit()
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
	tx, err := p.db.BeginTx(ctx, nil)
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
		var out author.SummaryOutput
		if json.Unmarshal(output, &out) != nil {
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
	result.PublishReady = status == "succeeded" && !result.Stale && released && result.Description != nil && plan.Status == "composed"
	return result, nil
}
