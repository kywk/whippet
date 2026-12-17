package plan

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

func (p *Service) BatchEvidence(ctx context.Context, tx *sql.Tx, d testcase.DraftState) (author.ValidationEvidence, string, error) {
	proof, err := p.runs.ReadValidationProof(ctx, tx, d, true)
	if err != nil {
		return author.ValidationEvidence{}, "", err
	}
	if testcase.CheckPublication(d.Revision, true, d, proof) != nil || proof.Bundle == nil {
		return author.ValidationEvidence{}, "", core.ErrConflict
	}
	execution := d
	execution.ScriptOrigin = proof.Bundle.Origin()
	if err = p.checkExecutionScope(ctx, tx, execution); err != nil {
		return author.ValidationEvidence{}, "", err
	}

	released, err := p.runs.PlanSlotReleased(ctx, tx, proof.ID)
	if err != nil || !released {
		return author.ValidationEvidence{}, "", core.ErrConflict
	}
	data, err := p.runs.ReadArtifactBytes(ctx, tx, proof.ID, proof.AttemptID, "results.json", rundomain.MaxArtifactBytes)
	if err != nil {
		return author.ValidationEvidence{}, "", core.ErrConflict
	}
	var report struct {
		Stats  *author.ValidationStats `json:"stats"`
		Errors []json.RawMessage       `json:"errors"`
	}
	if json.Unmarshal(data, &report) != nil || report.Stats == nil || report.Stats.Expected < 1 || report.Stats.Unexpected != 0 || report.Stats.Flaky < 0 || report.Stats.Skipped < 0 || report.Stats.Duration < 0 || report.Errors == nil || len(report.Errors) != 0 {
		return author.ValidationEvidence{}, "", core.ErrConflict
	}
	hash, err := proof.Bundle.Hash()
	if err != nil {
		return author.ValidationEvidence{}, "", err
	}
	return author.ValidationEvidence{RunID: proof.ID, AttemptID: proof.AttemptID, DraftRevision: d.Revision, ScriptHash: proof.Hash, TimeoutMS: proof.TimeoutMS, Status: "succeeded", ReportsReady: true, Stats: *report.Stats}, hash, nil
}
func (p *Service) buildPlanBatch(ctx context.Context, tx *sql.Tx, plan *Plan, d testcase.DraftState, s testcase.EditingSession) (*author.AuthorBatch, error) {
	if plan.ThroughStageID != nil || len(plan.Stages) == 0 || len(plan.Stages) != len(d.Stages) || plan.Status != "composed" || plan.BaseRevision != d.Revision || plan.ContextRevision != s.ContextRevision || plan.ValidationRunID == nil || d.ValidationRunID == nil || *plan.ValidationRunID != *d.ValidationRunID {
		return nil, core.ErrConflict
	}
	for i, st := range plan.Stages {
		version := st.ModuleVersionID
		if st.Status != "ready" {
			return nil, core.ErrConflict
		}
		if st.Action != "reuse" {
			version = core.StringValue(st.CandidateVersionID)
		}
		expected := testcase.Stage{ID: st.ID, Title: st.Title, Kind: "module", ModuleTestID: st.ModuleTestID, ModuleVersionID: version, Args: st.Args, Bind: st.Bind}
		if core.JSONText(expected) != core.JSONText(d.Stages[i]) {
			return nil, core.ErrConflict
		}
	}
	w, err := p.workspaces.ForTest(ctx, tx, d.TestID)
	if err != nil {
		return nil, err
	}
	if err := p.validationSettled(ctx, tx, d, w); err != nil {
		return nil, err
	}
	evidence, hash, err := p.BatchEvidence(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	if evidence.Stats.Flaky != 0 || evidence.Stats.Skipped != 0 {
		return nil, core.ErrConflict
	}
	b := &author.AuthorBatch{SchemaVersion: 1, PlanID: plan.ID, PlanRevision: plan.Revision, UseCase: author.BatchUseCase{TestID: d.TestID, EditingSessionID: s.ID, Revision: d.Revision, ContextRevision: s.ContextRevision, BundleHash: hash, ValidationEvidence: evidence}, Modules: []author.BatchModule{}}
	seen := map[string]string{}
	// Stable Module lock order avoids cross-batch lock inversion.
	stages := append([]PlanStage{}, plan.Stages...)
	sort.Slice(stages, func(i, j int) bool { return stages[i].ModuleTestID < stages[j].ModuleTestID })
	for _, stage := range stages {
		version := stage.ModuleVersionID
		mode := "reuse"
		if stage.Action != "reuse" {
			mode = "candidate"
			if stage.CandidateVersionID == nil || stage.AuthorRunID == nil || stage.DraftRevision == nil || stage.ValidationRunID == nil {
				return nil, core.ErrConflict
			}
			version = *stage.CandidateVersionID
		}
		if prior := seen[stage.ModuleTestID]; prior != "" {
			if prior != version || mode == "candidate" {
				return nil, core.ErrConflict
			}
			continue
		}
		seen[stage.ModuleTestID] = version
		var md testcase.DraftState
		var contextRevision int64
		var editing *string
		if mode == "candidate" {
			var revision int
			var boundHash string
			var session string
			if err = readPriorCandidate(ctx, tx, version, plan.ID, stage.ID, stage.ModuleTestID, *stage.AuthorRunID, s.WorkspaceID).Scan(&session, &revision, &contextRevision, &boundHash); err != nil {
				return nil, core.DBError(err)
			}
			var ms testcase.EditingSession
			md, ms, err = p.tests.RequireEditingDraft(ctx, tx, stage.ModuleTestID, session, testcase.ExistingWorkspaceWork)
			if err != nil || md.Revision != revision || revision != *stage.DraftRevision || ms.ContextRevision != contextRevision || core.StringValue(md.ValidationRunID) != *stage.ValidationRunID || !p.runs.RunReclaimed(ctx, tx, *stage.AuthorRunID) {
				return nil, core.ErrConflict
			}
			if err = p.validationSettled(ctx, tx, md, w); err != nil {
				return nil, err
			}
			editing = &session
			current, err := p.runs.BuildValidationBundle(ctx, tx, md)
			if err != nil {
				return nil, err
			}
			currentHash, err := current.Hash()
			if err != nil || currentHash != boundHash {
				return nil, core.ErrConflict
			}
		} else {
			v, e := p.versions.ReadFrozenVersion(ctx, tx, stage.ModuleTestID, version)
			if e != nil {
				return nil, e
			}
			var timeout int
			contextRevision, timeout, err = p.versions.ReadBatchTiming(ctx, tx, version)
			if err != nil {
				return nil, err
			}
			md = testcase.DraftState{Draft: testcase.Draft{TestID: v.TestID, Revision: v.Revision, Script: v.Script, EditingSessionID: core.StringValue(v.EditingSessionID), ValidationRunID: v.ValidationRunID, Module: v.Module, Stages: v.Stages, WorkspaceSettings: v.WorkspaceSettings, WorkspaceContext: v.WorkspaceContext, ScriptOrigin: v.ScriptOrigin}, Hash: core.ScriptHash(v.Script), TimeoutMS: timeout}
		}
		proof, bundleHash, err := p.BatchEvidence(ctx, tx, md)
		if err != nil {
			return nil, err
		}
		if md.Module == nil || proof.Stats.Flaky != 0 || proof.Stats.Skipped != 0 {
			return nil, core.ErrConflict
		}
		m := md.Module
		entry := author.BatchModule{TestID: stage.ModuleTestID, VersionID: version, Mode: mode, EditingSessionID: editing, Revision: md.Revision, ContextRevision: contextRevision, BundleHash: bundleHash, HarnessHash: core.ScriptHash(m.Harness), ValidationEvidence: proof, Module: author.BatchModuleMetadata{Slug: m.Slug, ModuleKind: m.ModuleKind, ExportName: m.ExportName, Signature: m.Signature, Inputs: m.Inputs, Returns: m.Returns, Preconditions: m.Preconditions, Postconditions: m.Postconditions}}
		entry.Name, entry.Description, err = p.tests.ReadPlanTestMetadata(ctx, tx, stage.ModuleTestID)
		if err != nil {
			return nil, err
		}
		// Reuse description is version-pinned; mutable current test text is not used.
		if mode == "reuse" {
			entry.Name, entry.Description, err = p.versions.ReadBatchMetadata(ctx, tx, version)
			if err != nil {
				return nil, err
			}
		}
		b.Modules = append(b.Modules, entry)
	}
	sort.Slice(b.Modules, func(i, j int) bool { return b.Modules[i].VersionID < b.Modules[j].VersionID })
	b.BatchHash, err = b.Hash()
	return b, err
}

func (p *Service) validationSettled(ctx context.Context, tx *sql.Tx, d testcase.DraftState, w workspace.Workspace) error {
	if d.ValidationRunID == nil || !workspace.SameSettings(d.WorkspaceSettings, &w.WorkspaceSettings) || !workspace.SameContext(d.WorkspaceContext, workspace.ScopeContext(w)) {
		return core.ErrConflict
	}
	id := *d.ValidationRunID
	// A validation delegated to an Agent has no gateway dispatch or Worker task: its settlement is the accepted
	// evidence (the publication gate re-reads that in BatchEvidence) on a succeeded, released Run.
	if delegated, ok, err := delegatedValidationSettled(ctx, tx, id, w.AuthorizationRevision, workspace.OfflineManualExecution("manual", d.WorkspaceContext)); err != nil {
		return err
	} else if delegated {
		if !ok {
			return core.ErrConflict
		}
		return nil
	}
	valid, err := settledValidationScope(ctx, tx, id, w.AuthorizationRevision, workspace.OfflineManualExecution("manual", d.WorkspaceContext))
	if err != nil {
		return err
	}
	if !valid {
		return core.ErrConflict
	}
	state, err := p.runs.RecoveryState(ctx, tx, id)
	if err != nil {
		return err
	}
	if state.Kind != "validation" || state.Status != "succeeded" || state.Worker != "succeeded" || !state.Released || state.Pending || state.Task == "" || state.Attempt == "" || state.Bundle == "" {
		return core.ErrConflict
	}
	return corgi.CheckRevalidationScope(ctx, tx, id, w.ID)
}
