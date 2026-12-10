package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

func (a authorPlans) CheckBinding(ctx context.Context, tx *sql.Tx, input AuthorInput, test, session, run string) error {
	plan, e := scanPlan(tx.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE id=$1`, *input.Platform.PlanID))
	if e != nil {
		return ErrHistoryUnavailable
	}
	if input.SkillID == "usecase-planner" {
		if plan.TestID != test || plan.EditingSessionID != session {
			return ErrHistoryUnavailable
		}
	} else {
		bound := false
		for _, s := range plan.Stages {
			if s.ID == *input.Platform.StageID && s.ModuleTestID == test && s.AuthorRunID != nil && *s.AuthorRunID == run && s.Status == "authoring" {
				bound = true
			}
		}
		if !bound || plan.Status != "running" {
			return ErrHistoryUnavailable
		}
	}
	return nil
}
func (a authorPlans) ReadForTool(ctx context.Context, tx *sql.Tx, test, session string) (any, error) {
	plan, e := scanPlan(tx.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE test_id=$1 AND editing_session_id=$2`, test, session))
	if e != nil && !errors.Is(e, ErrNotFound) {
		return nil, e
	}
	return map[string]any{"plan": plan}, nil
}
func (a authorPlans) Propose(ctx context.Context, tx *sql.Tx, input AuthorInput, workspace, run, attempt, session string, canonical []byte) (any, error) {
	var args struct {
		Stages []PlanStageInput `json:"stages"`
	}
	if json.Unmarshal(canonical, &args) != nil {
		return nil, ErrInvalid
	}
	prepared, e := preparePlanStages(ctx, tx, workspace, args.Stages)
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
	ref := NewID()
	if _, e = tx.ExecContext(ctx, `INSERT INTO plan_candidates(id,run_id,attempt_id,editing_session_id,base_revision,context_revision,content_hash,stages) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, ref, run, attempt, session, input.BaseRevision, input.ContextRevision, scriptHash(string(encoded)), string(encoded)); e != nil {
		return nil, e
	}
	return map[string]any{"candidate": true, "candidateRef": ref, "stages": stages}, nil
}

type authorPlans struct{ store *Postgres }

func (a authorPlans) ForEditingSession(ctx context.Context, tx *sql.Tx, session string) (string, string, error) {
	plan, err := scanPlan(tx.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE editing_session_id=$1`, session))
	if err != nil {
		return "", "", err
	}
	return plan.ID, plan.Status, nil
}

func (a authorPlans) ModuleSummarySnapshot(d draftState) (*ModuleSummarySnapshot, error) {
	return moduleSummarySnapshot(d)
}

func (a authorPlans) ModuleSummaryMatches(d draftState, input AuthorInput) bool {
	return moduleSummaryMatches(d, input)
}

func (a authorPlans) BatchEvidence(ctx context.Context, tx *sql.Tx, d draftState) (ValidationEvidence, string, error) {
	return a.store.batchEvidence(ctx, tx, d)
}

func (a authorPlans) CompleteModule(ctx context.Context, tx *sql.Tx, run, attempt string, input AuthorInput, draft draftState, session EditingSession, raw []byte) error {
	return a.store.completeModule(ctx, tx, run, attempt, input, draft, session, raw)
}

func (a authorPlans) CompletePlanner(ctx context.Context, tx *sql.Tx, run, attempt string, input AuthorInput, draft draftState, session EditingSession, raw []byte) error {
	return a.store.completePlanner(ctx, tx, run, attempt, input, draft, session, raw)
}

func (a authorPlans) CompleteSummary(ctx context.Context, tx *sql.Tx, run, attempt string, input AuthorInput, draft draftState, session EditingSession, raw []byte) error {
	return a.store.completePlanSummary(ctx, tx, run, attempt, input, draft, session, raw)
}

type authorReports struct{ store *Postgres }

func (a authorReports) ReadSession(ctx context.Context, q queryDB, draft draftState) (customReportSession, error) {
	return readCustomReportSession(ctx, q, draft)
}

func (a authorReports) ApplyTool(ctx context.Context, tx *sql.Tx, draft draftState, report *customReportSession, run, name string, args []byte) (any, error) {
	return a.store.applyCustomReportTool(ctx, tx, draft, report, run, name, args)
}
