package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func (p *Service) CheckBinding(ctx context.Context, tx *sql.Tx, input author.AuthorInput, test, session, run string) error {
	plan, e := readByID(ctx, tx, *input.Platform.PlanID)
	if e != nil {
		return author.ErrHistoryUnavailable
	}
	if input.SkillID == "usecase-planner" {
		if plan.TestID != test || plan.EditingSessionID != session {
			return author.ErrHistoryUnavailable
		}
	} else {
		bound := false
		for _, s := range plan.Stages {
			if s.ID == *input.Platform.StageID && s.ModuleTestID == test && s.AuthorRunID != nil && *s.AuthorRunID == run && s.Status == "authoring" {
				bound = true
			}
		}
		if !bound || plan.Status != "running" {
			return author.ErrHistoryUnavailable
		}
	}
	return nil
}
func (p *Service) ReadForTool(ctx context.Context, tx *sql.Tx, test, session string) (any, error) {
	plan, e := readByEditingSession(ctx, tx, test, session)
	if e != nil && !errors.Is(e, core.ErrNotFound) {
		return nil, e
	}
	return map[string]any{"plan": plan}, nil
}
func (p *Service) Propose(ctx context.Context, tx *sql.Tx, input author.AuthorInput, workspace, run, attempt, session string, canonical []byte) (any, error) {
	var args struct {
		Stages []PlanStageInput `json:"stages"`
	}
	if json.Unmarshal(canonical, &args) != nil {
		return nil, core.ErrInvalid
	}
	prepared, e := p.PrepareStages(ctx, tx, workspace, args.Stages)
	if e != nil {
		return nil, e
	}
	stages := make([]PlanStageInput, len(prepared))
	for i, s := range prepared {
		stages[i] = s.PlanStageInput
	}
	encoded, e := json.Marshal(stages)
	if e != nil {
		return nil, e
	}
	ref := core.NewID()
	if e = insertPlanCandidate(ctx, tx, ref, run, attempt, session, input.BaseRevision, input.ContextRevision, core.ScriptHash(string(encoded)), string(encoded)); e != nil {
		return nil, e
	}
	return map[string]any{"candidate": true, "candidateRef": ref, "stages": stages}, nil
}

func (p *Service) ForEditingSession(ctx context.Context, tx *sql.Tx, session string) (string, string, error) {
	plan, err := readBySessionID(ctx, tx, session)
	if err != nil {
		return "", "", err
	}
	return plan.ID, plan.Status, nil
}

func (p *Service) ModuleSummarySnapshot(d testcase.DraftState) (*author.ModuleSummarySnapshot, error) {
	return ModuleSummarySnapshot(d)
}

func (p *Service) ModuleSummaryMatches(d testcase.DraftState, input author.AuthorInput) bool {
	return ModuleSummaryMatches(d, input)
}
