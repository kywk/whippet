package plan

import (
	"encoding/json"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func ModuleSummarySnapshot(d testcase.DraftState) (*author.ModuleSummarySnapshot, error) {
	if d.Module == nil || testcase.ValidateModule(d.Module, d.Module.Slug, author.ValidateModuleArguments) != nil || len(d.Script) > testcase.MaxScriptBytes {
		return nil, core.ErrInvalid
	}
	origin := d.ScriptOrigin
	hash, err := run.ModuleBundleHash(d.Module, d.Script, origin, author.ValidateModuleArguments)
	if err != nil {
		return nil, err
	}
	snapshot := &author.ModuleSummarySnapshot{SchemaVersion: 1, Module: *d.Module, BundleHash: hash, BodyHash: core.ScriptHash(d.Script), HarnessHash: core.ScriptHash(d.Module.Harness)}
	raw, err := json.Marshal(snapshot)
	if err != nil || int64(len(raw)) > run.MaxAuthorArtifactBytes {
		return nil, core.ErrInvalid
	}
	return snapshot, nil
}
func ModuleSummaryMatches(d testcase.DraftState, input author.AuthorInput) bool {
	if input.Batch != nil || input.Platform != nil {
		return false
	}
	if d.Module == nil {
		return input.ModuleSummary == nil
	}
	expected, err := ModuleSummarySnapshot(d)
	if err != nil || input.ModuleSummary == nil {
		return false
	}
	return core.JSONText(expected) == core.JSONText(input.ModuleSummary)
}
