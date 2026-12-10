package server

import (
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/run"
)

func moduleSummarySnapshot(d draftState) (*ModuleSummarySnapshot, error) {
	if d.Module == nil || validateModule(d.Module, d.Module.Slug) != nil || len(d.Script) > MaxScriptBytes {
		return nil, ErrInvalid
	}
	origin := d.ScriptOrigin
	hash, err := run.ModuleBundleHash(d.Module, d.Script, origin, validateModuleArguments)
	if err != nil {
		return nil, err
	}
	snapshot := &ModuleSummarySnapshot{SchemaVersion: 1, Module: *d.Module, BundleHash: hash, BodyHash: scriptHash(d.Script), HarnessHash: scriptHash(d.Module.Harness)}
	raw, err := json.Marshal(snapshot)
	if err != nil || int64(len(raw)) > MaxAuthorArtifactBytes {
		return nil, ErrInvalid
	}
	return snapshot, nil
}
func moduleSummaryMatches(d draftState, input AuthorInput) bool {
	if input.Batch != nil || input.Platform != nil {
		return false
	}
	if d.Module == nil {
		return input.ModuleSummary == nil
	}
	expected, err := moduleSummarySnapshot(d)
	if err != nil || input.ModuleSummary == nil {
		return false
	}
	return jsonText(expected) == jsonText(input.ModuleSummary)
}
