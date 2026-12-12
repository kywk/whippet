package plan

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type Revalidation struct {
	PlanRevision int    `json:"planRevision"`
	Source       string `json:"sourceValidationRunId"`
	Candidate    string `json:"candidateVersionId,omitempty"`
	Bundle       string `json:"bundleHash,omitempty"`
	Confirmed    bool   `json:"confirmed"`
}

type recoveryTarget struct {
	stage  *PlanStage
	draft  testcase.DraftState
	bundle testcase.ValidationBundle
	source testcase.ValidationSource
}

// Both projection and POST use the same evidence. The POST holds the
// Use Case, Plan and ordered module locks until all bindings are committed.
func (p *Service) target(ctx context.Context, tx *sql.Tx, pl *Plan, d testcase.DraftState, s testcase.EditingSession, stage string, r Revalidation, lock bool) (*recoveryTarget, error) {
	if pl.Status != "stopped" || pl.Revision != r.PlanRevision || s.Status != "active" || d.Revision != pl.BaseRevision || s.ContextRevision != pl.ContextRevision || d.EditingSessionID != pl.EditingSessionID || core.StringValue(pl.Error) == "cancelled" {
		return nil, core.ErrConflict
	}
	var cancelled bool
	if err := checkPlanCancellation(ctx, tx, pl.ID).Scan(&cancelled); err != nil {
		return nil, err
	}
	if cancelled {
		return nil, core.ErrConflict
	}
	state, err := p.runs.RecoveryState(ctx, tx, r.Source)
	if err != nil || state.Kind != "validation" || state.Status != "cancelled" || state.Reason != "lease_expired" || state.Worker != "succeeded" || !state.Released || state.Pending || state.Attempt == "" || state.Task == "" || state.Bundle == "" {
		return nil, core.ErrConflict
	}
	if err = corgi.CheckRevalidationScope(ctx, tx, r.Source, s.WorkspaceID); err != nil {
		return nil, err
	}
	t := &recoveryTarget{draft: d, source: testcase.ValidationSource{PlanID: pl.ID}}
	if stage == "" {
		if r.Candidate != "" || r.Bundle != state.Bundle || core.StringValue(pl.ValidationRunID) != r.Source {
			return nil, core.ErrConflict
		}
	} else if pl.ValidationRunID != nil || r.Bundle != "" {
		return nil, core.ErrConflict
	}
	for i := range pl.Stages {
		st := &pl.Stages[i]
		if stage != "" && st.ID == stage {
			if st.Status != "failed" || st.Action == "reuse" || core.StringValue(st.ValidationRunID) != r.Source || core.StringValue(st.CandidateVersionID) != r.Candidate || st.AuthorRunID == nil || st.DraftRevision == nil {
				return nil, core.ErrConflict
			}
			var rev int
			var cr int64
			var hash, status string
			var released, stop bool
			err = readRetryCandidate(ctx, tx, r.Candidate, pl.ID, stage, *st.AuthorRunID, st.ModuleTestID, state.Session, r.Source).Scan(&rev, &cr, &hash, &status, &released, &stop)
			if err != nil || hash != state.Bundle || rev != *st.DraftRevision {
				return nil, core.ErrConflict
			}
			a, e := p.runs.ReadPlanAuthorProgress(ctx, tx, *st.AuthorRunID)
			if e != nil || !a.Released || a.Status != "succeeded" {
				return nil, core.ErrConflict
			}
			ms, e := p.tests.ReadEditing(ctx, tx, st.ModuleTestID, state.Session)
			if e != nil || ms.WorkspaceID != s.WorkspaceID || ms.Status != "active" || ms.ContextRevision != cr {
				return nil, core.ErrConflict
			}
			t.draft, err = p.tests.ReadDraftState(ctx, tx, st.ModuleTestID)
			if err != nil || t.draft.Revision != rev {
				return nil, core.ErrConflict
			}
			t.stage = st
			t.source = testcase.ValidationSource{AuthorRunID: *st.AuthorRunID}
		} else if t.stage != nil {
			if st.Status != "pending" {
				return nil, core.ErrConflict
			}
		} else if st.Status != "ready" || p.retryPriorStage(ctx, tx, pl, *st, s.WorkspaceID) != nil {
			return nil, core.ErrConflict
		}
	}
	if stage != "" && t.stage == nil || t.draft.EditingSessionID != state.Session || core.StringValue(t.draft.ValidationRunID) != r.Source {
		return nil, core.ErrConflict
	}
	busy, err := p.runs.HasPlanContinuationWork(ctx, tx, state.Session, s.ID, pl.ID)
	if err != nil || busy {
		return nil, core.ErrConflict
	}
	var classifying bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM message_requests WHERE editing_session_id IN ($1,$2) AND state IN ('accepted','classifying'))`, s.ID, state.Session).Scan(&classifying)
	if err != nil || classifying {
		return nil, core.ErrConflict
	}
	proof, err := p.runs.ReadValidationProof(ctx, tx, t.draft, lock)
	if err != nil || proof.ExpectedBundle == nil || proof.Bundle == nil || !proof.ReportReady || proof.TestID != t.draft.TestID || proof.Revision != t.draft.Revision || proof.TimeoutMS != t.draft.TimeoutMS || !workspace.SameSettings(proof.Settings, t.draft.WorkspaceSettings) || !workspace.SameContext(proof.WorkspaceContext, t.draft.WorkspaceContext) {
		return nil, core.ErrConflict
	}
	t.bundle = proof.ExpectedBundle
	hash, err := t.bundle.Hash()
	if err != nil || hash != state.Bundle || proof.Script != t.bundle.Entry() || proof.ScriptOrigin != t.bundle.Origin() {
		return nil, core.ErrConflict
	}
	execution := t.draft
	execution.ScriptOrigin = t.bundle.Origin()
	if p.checkExecutionScope(ctx, tx, execution) != nil {
		return nil, core.ErrConflict
	}
	data, err := p.runs.ReadArtifactBytes(ctx, tx, r.Source, state.Attempt, "results.json", run.MaxArtifactBytes)
	var report struct {
		Stats  *author.ValidationStats
		Errors []json.RawMessage
	}
	if err != nil || json.Unmarshal(data, &report) != nil || report.Stats == nil || report.Stats.Duration < 0 || report.Stats.Expected < 1 || report.Stats.Unexpected != 0 || report.Stats.Flaky != 0 || report.Stats.Skipped != 0 || report.Errors == nil || len(report.Errors) > 0 {
		return nil, core.ErrConflict
	}
	return t, nil
}

func (p *Service) Revalidate(ctx context.Context, id, stage, key string, r Revalidation) (run.Run, error) {
	var result run.Run
	_, hashErr := hex.DecodeString(r.Bundle)
	if hashErr != nil || !core.ValidID(key) || !core.ValidID(r.Source) || r.PlanRevision < 1 || !r.Confirmed || stage != "" && (!core.ValidID(r.Candidate) || r.Bundle != "") || stage == "" && (len(r.Bundle) != 64 || r.Candidate != "") {
		return result, core.ErrInvalid
	}
	actor := core.ActorFromContext(ctx).User.ID
	grant := core.WorkspaceGrantFromContext(ctx)
	if actor == "" || core.AgentTokenFromContext(ctx).ID != "" || (grant.WorkspaceID != "" && !grant.Permissions.ManageTests) {
		return result, core.ErrForbidden
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	pl, d, s, err := p.LockPlan(ctx, tx, id)
	if err != nil {
		return result, err
	}
	if err = core.AuthorizeWorkspace(ctx, s.WorkspaceID); err != nil {
		return result, err
	}
	roles := access.RoleStore{}
	site, err := roles.LockActorSiteRole(ctx, tx, core.ActorFromContext(ctx))
	if err != nil {
		return result, err
	}
	member, err := roles.ReadMemberRole(ctx, tx, s.WorkspaceID, actor)
	if err != nil {
		return result, err
	}
	if !access.PermissionsForWorkspace(site, member).ManageTests {
		return result, core.ErrForbidden
	}
	var bound string
	var same bool
	err = tx.QueryRowContext(ctx, `SELECT run_id,stage_id=$4 AND request=$5::jsonb FROM plan_revalidations WHERE plan_id=$1 AND actor_id=$2 AND request_id=$3`, id, actor, key, stage, core.JSONText(r)).Scan(&bound, &same)
	if err == nil {
		if !same {
			return result, core.ErrConflict
		}
		return p.runs.ReadRun(ctx, tx, bound)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if err = p.lockModules(ctx, tx, pl); err != nil {
		return result, err
	}
	t, err := p.target(ctx, tx, pl, d, s, stage, r, true)
	if err != nil {
		return result, err
	}
	bound, err = p.tests.EnqueueValidationSnapshot(ctx, tx, t.draft, t.bundle, t.source)
	if err != nil {
		return result, err
	}
	if err = corgi.CheckDispatchActor(ctx, tx, bound); err != nil {
		return result, core.ErrConflict
	}
	if err = p.runs.SameValidation(ctx, tx, r.Source, bound); err != nil {
		return result, err
	}
	if err = p.tests.ClearDraftSummary(ctx, tx, d.TestID); err != nil {
		return result, err
	}
	if t.stage != nil {
		if err = p.tests.ClearDraftSummary(ctx, tx, t.draft.TestID); err != nil {
			return result, err
		}
		t.stage.Status = "validating"
		t.stage.ValidationRunID = &bound
		t.stage.Error = nil
		var updated string
		if err = tx.QueryRowContext(ctx, `UPDATE module_validation_requests SET validation_run_id=$2 WHERE source_run_id=$1 AND validation_run_id=$3 RETURNING validation_run_id`, *t.stage.AuthorRunID, bound, r.Source).Scan(&updated); err != nil {
			return result, err
		}
		err = restartPlan(ctx, tx, id, pl.Revision+1, pl.Stages)
	} else {
		_, err = saveComposition(ctx, tx, id, d.Revision, pl.Stages, bound)
	}
	if err != nil {
		return result, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO plan_revalidations(plan_id,actor_id,request_id,stage_id,request,source_run_id,run_id) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, actor, key, stage, core.JSONText(r), r.Source, bound)
	if err != nil {
		return result, err
	}
	result, err = p.runs.ReadRun(ctx, tx, bound)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
