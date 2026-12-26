package plan

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

// All transitions run under LockPlan. Recovery must never replace or extend an
// assignment, including after the external profile has been disabled.
func externalPlan(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var active bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM interactive_execution WHERE plan_id=$1 AND state!='cancelled')", id).Scan(&active)
	return active, err
}

func snapshotHash(pl *Plan) string { return core.ScriptHash(core.JSONText(pl.Stages)) }

func waitModule(ctx context.Context, tx *sql.Tx, pl *Plan, stage *PlanStage) error {
	changed, err := tx.ExecContext(ctx, `UPDATE interactive_execution SET state='waiting_module',assignment_id=$2,stage_id=$3,
 snapshot_hash=$4,expires_at=now()+interval '24 hours',candidate_id=NULL,validation_run_id=NULL
 WHERE plan_id=$1 AND plan_revision=$5 AND state='validating'`, pl.ID, core.NewID(), stage.ID, snapshotHash(pl), pl.Revision)
	if err != nil {
		return err
	}
	if n, e := changed.RowsAffected(); e != nil || n == 0 {
		return e
	}
	return saveStages(ctx, tx, pl.ID, pl.Stages)
}

type ExternalModule struct {
	Script  string
	Harness testcase.Module
}

func (p *Service) SubmitModule(ctx context.Context, tx *sql.Tx, pl *Plan, w, stage, hash string, m ExternalModule) (string, error) {
	if pl.Status != "running" || snapshotHash(pl) != hash {
		return "", core.ErrConflict
	}
	for i, s := range pl.Stages {
		if s.ID == stage {
			if s.CandidateVersionID != nil {
				d, editing, err := p.lockPriorSubmission(ctx, tx, pl, &s, w)
				if err != nil {
					return "", err
				}
				// Repair may change the implementation, never the original test harness or contract.
				if d.Module == nil || *d.Module != m.Harness {
					return "", core.ErrInvalid
				}
				return p.receiveModule(ctx, tx, pl, &pl.Stages[i], d, editing, &m)
			}
			return p.prepareModule(ctx, tx, pl, w, i, &m)
		}
	}
	return "", core.ErrConflict
}

// A completed submission is an author record, never a queued job. Only its
// independently queued validation may provide evidence for publication.
func (p *Service) submittedAuthor(ctx context.Context, tx *sql.Tx, d testcase.DraftState, s testcase.EditingSession, input *author.AuthorInput) (string, error) {
	auth, proposal, err := p.authors.PrepareAuthor(ctx, tx, d, input)
	if err != nil {
		return "", err
	}
	if err = author.SnapshotAuthor(input); err != nil {
		return "", err
	}
	id := core.NewID()
	_, err = tx.ExecContext(ctx, `INSERT INTO runs(id,test_id,workspace_id,editing_session_id,kind,draft_revision,script_snapshot,script_hash,timeout_ms,
 workspace_settings,workspace_context,script_origin,author_payload,authorization_revision,scope_proposal_id,status,started_at,finished_at)
 VALUES($1,$2,$3,$4,'author',$5,$6,$7,$8,$9,$10,'ai',$11,$12,$13,'succeeded',now(),now())`,
		id, d.TestID, s.WorkspaceID, s.ID, d.Revision, d.Script, d.Hash, d.TimeoutMS, core.JSONText(d.WorkspaceSettings), core.JSONText(d.WorkspaceContext), core.JSONText(input), auth, proposal)
	return id, err
}

func (p *Service) receiveModule(ctx context.Context, tx *sql.Tx, pl *Plan, stage *PlanStage, d testcase.DraftState, s testcase.EditingSession, m *ExternalModule) (string, error) {
	if d.Module == nil || m.Harness.ModuleKind != d.Module.ModuleKind {
		return "", core.ErrInvalid
	}
	input := author.EditingAuthorInput(s, d, "module-authoring", nil)
	input.Platform = &author.AuthorPlatform{PlanID: &pl.ID, StageID: &stage.ID, Module: d.Module}
	input.AllowedTools = []string{"commit_module_candidate"}
	id, err := p.submittedAuthor(ctx, tx, d, s, &input)
	if err != nil {
		return "", err
	}
	stage.ValidationRunID = nil
	stage.AuthorRunID = &id
	stage.Status = "authoring"
	if err = savePlanStageBinding(ctx, tx, pl, stage, d.TestID, id); err != nil {
		return "", err
	}
	if err = saveStages(ctx, tx, pl.ID, pl.Stages); err != nil {
		return "", err
	}
	data := core.JSONText(map[string]any{"message": "External module candidate", "module": m.Harness, "script": m.Script, "requestValidation": false})
	if err = p.completeModule(ctx, tx, id, "", input, d, s, []byte(data), true); err != nil {
		return "", err
	}
	var candidate string
	var revision int
	err = tx.QueryRowContext(ctx, `SELECT id,revision FROM plan_module_candidates WHERE source_run_id=$1`, id).Scan(&candidate, &revision)
	if err != nil {
		return "", err
	}
	stage.CandidateVersionID = &candidate
	stage.DraftRevision = &revision
	stage.Status = "pending"
	if err = saveStages(ctx, tx, pl.ID, pl.Stages); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `UPDATE interactive_execution SET state='waiting_approval',candidate_id=$2,assignment_id=NULL,
 expires_at=now()+interval '24 hours',snapshot_hash=$3 WHERE plan_id=$1`, pl.ID, candidate, snapshotHash(pl))
	return candidate, err
}

func (p *Service) ValidateCandidate(ctx context.Context, tx *sql.Tx, pl *Plan, w, candidate, hash string) (string, error) {
	if pl.Status != "running" || snapshotHash(pl) != hash {
		return "", core.ErrConflict
	}
	for i := range pl.Stages {
		stage := &pl.Stages[i]
		if stage.Status != "pending" || core.StringValue(stage.CandidateVersionID) != candidate {
			continue
		}
		source := core.StringValue(stage.AuthorRunID)
		var session, bound string
		var revision int
		var cr int64
		if err := readPriorCandidate(ctx, tx, candidate, pl.ID, stage.ID, stage.ModuleTestID, source, w).Scan(&session, &revision, &cr, &bound); err != nil {
			return "", err
		}
		d, s, err := p.tests.RequireEditingDraft(ctx, tx, stage.ModuleTestID, session)
		if err != nil {
			return "", err
		}
		if d.Revision != revision || s.ContextRevision != cr || d.ScriptOrigin != "ai" {
			return "", core.ErrConflict
		}
		bundle, err := p.runs.BuildValidationBundle(ctx, tx, d)
		if err != nil {
			return "", err
		}
		digest, err := bundle.Hash()
		if err != nil || digest != bound {
			return "", core.ErrConflict
		}
		validation := core.StringValue(d.ValidationRunID)
		if validation == "" {
			validation, err = p.tests.EnqueueValidationSnapshot(ctx, tx, d, bundle, testcase.ValidationSource{AuthorRunID: source})
			if err != nil {
				return "", err
			}
		}
		if err = insertModuleValidation(ctx, tx, source, d.TestID, session, revision, cr, true); err != nil {
			return "", err
		}
		if err = resolveModuleValidation(ctx, tx, source, &validation); err != nil {
			return "", err
		}
		stage.Status = "validating"
		stage.ValidationRunID = &validation
		if err = saveStages(ctx, tx, pl.ID, pl.Stages); err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, `UPDATE interactive_execution SET state='validating',validation_run_id=$2,expires_at=NULL WHERE plan_id=$1`, pl.ID, validation)
		return validation, err
	}
	return "", core.ErrConflict
}

func (p *Service) SubmitSummary(ctx context.Context, tx *sql.Tx, pl *Plan, d testcase.DraftState, s testcase.EditingSession, validation, hash string, raw json.RawMessage) (string, error) {
	if core.StringValue(pl.ValidationRunID) != validation {
		return "", core.ErrConflict
	}
	batch, err := p.buildPlanBatch(ctx, tx, pl, d, s)
	if err != nil {
		return "", err
	}
	if hash != batch.BatchHash {
		return "", core.ErrConflict
	}
	input := author.EditingAuthorInput(s, d, "acceptance-summary", nil)
	input.Batch = batch
	input.ValidationEvidence = &batch.UseCase.ValidationEvidence
	id, err := p.submittedAuthor(ctx, tx, d, s, &input)
	if err != nil {
		return "", err
	}
	if err = insertSummary(ctx, tx, id, pl.ID, hash); err != nil {
		return "", err
	}
	if err = p.CompleteSummary(ctx, tx, id, "", input, d, s, raw); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `UPDATE interactive_execution SET state='completed',assignment_id=NULL,expires_at=NULL WHERE plan_id=$1`, pl.ID)
	return id, err
}

func (p *Service) ResumeBackground(ctx context.Context, tx *sql.Tx, pl *Plan, d testcase.DraftState, s testcase.EditingSession) error {
	if pl.Status == "running" {
		// A repair already owns an editing session. Never create a second module
		// or switch to another candidate when the reviewer changes source.
		for i := range pl.Stages {
			stage := &pl.Stages[i]
			if stage.Status != "pending" || stage.CandidateVersionID == nil {
				continue
			}
			md, ms, err := p.lockPriorSubmission(ctx, tx, pl, stage, s.WorkspaceID)
			if err != nil {
				return err
			}
			run, err := p.enqueuePlanModuleAuthor(ctx, tx, pl, stage, md, ms, "Repair the failed module and keep the original assertions.")
			if err != nil {
				return err
			}
			stage.AuthorRunID = &run.ID
			stage.Status = "authoring"
			stage.CandidateVersionID = nil
			stage.ValidationRunID = nil
			return saveStages(ctx, tx, pl.ID, pl.Stages)
		}
		return p.advancePlanInTx(ctx, tx, pl, d, s)
	}
	if pl.Status == "composed" {
		_, err := p.ensureSummary(ctx, tx, pl, d, s, true)
		return err
	}
	return core.ErrConflict
}

// Reuse the normal failure and evidence checks. Keep the prior candidate pinned
// until its replacement passes the same module contract.
func (p *Service) ReopenExternal(ctx context.Context, tx *sql.Tx, pl *Plan) error {
	if err := p.lockModules(ctx, tx, pl); err != nil {
		return err
	}
	for i := range pl.Stages {
		stage := &pl.Stages[i]
		if stage.CandidateVersionID == nil || !(stage.Status == "failed" || i == len(pl.Stages)-1 && pl.ValidationRunID != nil) {
			continue
		}
		r, err := p.inspectStageRetry(ctx, tx, pl, stage.ID)
		if err != nil {
			return err
		}
		if !r.Eligible {
			return core.ErrConflict
		}
		stage.Status = "pending"
		pl.Revision++
		if err = restartPlan(ctx, tx, pl.ID, pl.Revision, pl.Stages); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE interactive_execution SET plan_revision=$2 WHERE plan_id=$1", pl.ID, pl.Revision); err != nil {
			return err
		}
		return waitModule(ctx, tx, pl, stage)
	}
	return core.ErrConflict
}

func (p *Service) lockPriorSubmission(ctx context.Context, tx *sql.Tx, pl *Plan, s *PlanStage, w string) (testcase.DraftState, testcase.EditingSession, error) {
	var session string
	var rev int
	var cr int64
	var bound string
	if err := readPriorCandidate(ctx, tx, *s.CandidateVersionID, pl.ID, s.ID, s.ModuleTestID, core.StringValue(s.AuthorRunID), w).Scan(&session, &rev, &cr, &bound); err != nil {
		return testcase.DraftState{}, testcase.EditingSession{}, err
	}
	d, editing, err := p.tests.RequireEditingDraft(ctx, tx, s.ModuleTestID, session)
	if err != nil {
		return testcase.DraftState{}, testcase.EditingSession{}, err
	}
	if d.Revision != rev || editing.ContextRevision != cr {
		return d, editing, core.ErrConflict
	}
	return d, editing, nil
}
