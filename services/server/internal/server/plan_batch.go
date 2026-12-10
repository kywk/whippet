package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"

	"github.com/whippet/whippet/services/server/internal/testcase"
)

func (p *Postgres) batchEvidence(ctx context.Context, tx *sql.Tx, d draftState) (ValidationEvidence, string, error) {
	proof, err := p.validationProof(ctx, tx, d)
	if err != nil {
		return ValidationEvidence{}, "", err
	}
	if checkPublication(d.Revision, true, d, proof) != nil || proof.Bundle == nil {
		return ValidationEvidence{}, "", ErrConflict
	}
	execution := d
	execution.ScriptOrigin = proof.Bundle.Origin()
	if _, _, err = executionForDraft(ctx, tx, execution); err != nil {
		return ValidationEvidence{}, "", err
	}

	var released bool
	if err = tx.QueryRowContext(ctx, `SELECT slot_released FROM runs WHERE id=$1`, proof.ID).Scan(&released); err != nil || !released {
		return ValidationEvidence{}, "", ErrConflict
	}
	data, err := p.ReadArtifactBytes(ctx, tx, proof.ID, proof.AttemptID, "results.json", MaxArtifactBytes)
	if err != nil {
		return ValidationEvidence{}, "", ErrConflict
	}
	var report struct {
		Stats  *ValidationStats  `json:"stats"`
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(data, &report) != nil || report.Stats == nil || report.Stats.Expected < 1 || report.Stats.Unexpected != 0 || report.Stats.Flaky < 0 || report.Stats.Skipped < 0 || report.Stats.Duration < 0 || report.Errors == nil || len(report.Errors) != 0 {
		return ValidationEvidence{}, "", ErrConflict
	}
	hash, err := proof.Bundle.Hash()
	if err != nil {
		return ValidationEvidence{}, "", err
	}
	return ValidationEvidence{RunID: proof.ID, AttemptID: proof.AttemptID, DraftRevision: d.Revision, ScriptHash: proof.Hash, TimeoutMS: proof.TimeoutMS, Status: "succeeded", ReportsReady: true, Stats: *report.Stats}, hash, nil
}
func (p *Postgres) buildPlanBatch(ctx context.Context, tx *sql.Tx, plan *Plan, d draftState, s EditingSession) (*AuthorBatch, error) {
	if plan.Status != "composed" || plan.BaseRevision != d.Revision || plan.ContextRevision != s.ContextRevision || plan.ValidationRunID == nil || d.ValidationRunID == nil || *plan.ValidationRunID != *d.ValidationRunID {
		return nil, ErrConflict
	}
	evidence, hash, err := p.batchEvidence(ctx, tx, d)
	if err != nil {
		return nil, err
	}
	b := &AuthorBatch{SchemaVersion: 1, PlanID: plan.ID, PlanRevision: plan.Revision, UseCase: BatchUseCase{TestID: d.TestID, EditingSessionID: s.ID, Revision: d.Revision, ContextRevision: s.ContextRevision, BundleHash: hash, ValidationEvidence: evidence}, Modules: []BatchModule{}}
	seen := map[string]string{}
	// Stable Module lock order avoids cross-batch lock inversion.
	stages := append([]PlanStage{}, plan.Stages...)
	sort.Slice(stages, func(i, j int) bool { return stages[i].ModuleTestID < stages[j].ModuleTestID })
	for _, stage := range stages {
		version := stage.ModuleVersionID
		mode := "reuse"
		if stage.Action != "reuse" {
			mode = "candidate"
			if stage.CandidateVersionID == nil {
				return nil, ErrConflict
			}
			version = *stage.CandidateVersionID
		}
		if prior := seen[stage.ModuleTestID]; prior != "" {
			if prior != version {
				return nil, ErrConflict
			}
			continue
		}
		seen[stage.ModuleTestID] = version
		if stage.Status != "ready" {
			return nil, ErrConflict
		}
		var md draftState
		var contextRevision int64
		var editing *string
		if mode == "candidate" {
			var revision int
			var boundHash string
			var session string
			if err = tx.QueryRowContext(ctx, `SELECT editing_session_id,revision,context_revision,bundle_hash FROM plan_module_candidates WHERE id=$1 AND plan_id=$2 AND test_id=$3`, version, plan.ID, stage.ModuleTestID).Scan(&session, &revision, &contextRevision, &boundHash); err != nil {
				return nil, err
			}
			var ms EditingSession
			md, ms, err = requireEditingDraft(ctx, tx, stage.ModuleTestID, session, existingWorkspaceWork)
			if err != nil || md.Revision != revision || ms.ContextRevision != contextRevision {
				return nil, ErrConflict
			}
			editing = &session
			current, err := bundleForDraft(ctx, tx, md)
			if err != nil {
				return nil, err
			}
			currentHash, err := current.Hash()
			if err != nil || currentHash != boundHash {
				return nil, ErrConflict
			}
		} else {
			v, e := testcase.ReadFrozenVersion(ctx, tx, stage.ModuleTestID, version)
			if e != nil {
				return nil, e
			}
			var timeout int
			if err = tx.QueryRowContext(ctx, `SELECT context_revision,timeout_ms FROM test_versions WHERE id=$1`, version).Scan(&contextRevision, &timeout); err != nil {
				return nil, err
			}
			md = draftState{Draft: Draft{TestID: v.TestID, Revision: v.Revision, Script: v.Script, EditingSessionID: stringValue(v.EditingSessionID), ValidationRunID: v.ValidationRunID, Module: v.Module, Stages: v.Stages, WorkspaceSettings: v.WorkspaceSettings, WorkspaceContext: v.WorkspaceContext, ScriptOrigin: v.ScriptOrigin}, Hash: scriptHash(v.Script), TimeoutMS: timeout}
		}
		proof, bundleHash, err := p.batchEvidence(ctx, tx, md)
		if err != nil {
			return nil, err
		}
		if md.Module == nil {
			return nil, ErrConflict
		}
		m := md.Module
		entry := BatchModule{TestID: stage.ModuleTestID, VersionID: version, Mode: mode, EditingSessionID: editing, Revision: md.Revision, ContextRevision: contextRevision, BundleHash: bundleHash, HarnessHash: scriptHash(m.Harness), ValidationEvidence: proof, Module: BatchModuleMetadata{Slug: m.Slug, ModuleKind: m.ModuleKind, ExportName: m.ExportName, Signature: m.Signature, Inputs: m.Inputs, Returns: m.Returns, Preconditions: m.Preconditions, Postconditions: m.Postconditions}}
		if err = tx.QueryRowContext(ctx, `SELECT name,description FROM tests WHERE id=$1`, stage.ModuleTestID).Scan(&entry.Name, &entry.Description); err != nil {
			return nil, err
		}
		// Reuse description is version-pinned; mutable current test text is not used.
		if mode == "reuse" {
			if err = tx.QueryRowContext(ctx, `SELECT COALESCE(published_name,module->>'slug'),description FROM test_versions WHERE id=$1`, version).Scan(&entry.Name, &entry.Description); err != nil {
				return nil, err
			}
		}
		b.Modules = append(b.Modules, entry)
	}
	sort.Slice(b.Modules, func(i, j int) bool { return b.Modules[i].VersionID < b.Modules[j].VersionID })
	b.BatchHash, err = b.Hash()
	return b, err
}
