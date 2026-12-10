package author

import (
	"context"
	"database/sql"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func ModuleCheckpointAuthor(input AuthorInput) bool {
	return input.SkillID == "module-authoring" && input.Platform != nil && input.Platform.Module != nil && (input.Platform.PlanID == nil) == (input.Platform.StageID == nil)
}

func StandaloneModule(input AuthorInput) bool {
	return input.SkillID == "module-authoring" && input.Platform != nil && input.Platform.Module != nil && input.Platform.PlanID == nil && input.Platform.StageID == nil
}

func ValidateModulePartial(out ModuleAuthorOutput, input AuthorInput, registry *toolregistry.ToolRegistry) error {
	if out.Partial == nil {
		return nil
	}
	p := out.Partial
	if !ModuleCheckpointAuthor(input) || ValidateToolSnapshot(input, registry, "commit_module_candidate") != nil ||
		p.Reason != "checkpoint_saved" || !validOutputText(p.NextStep, 8192) ||
		out.RequestValidation == nil || *out.RequestValidation || out.Script == nil || out.Module == nil ||
		p.Checkpoint == nil || !p.Checkpoint.SelfTestPassed || !Sha256Hex(p.Checkpoint.ScriptHash) || p.Checkpoint.ScriptHash != core.ScriptHash(*out.Script) ||
		p.Checkpoint.ModuleHash == nil || !Sha256Hex(*p.Checkpoint.ModuleHash) || *p.Checkpoint.ModuleHash != testcase.ModuleCheckpointHash(out.Module) || !ValidAuthorUsage(p.Usage, input.Budget) {
		return core.ErrInvalid
	}
	return nil
}

// Both standalone and Stage continuation compare the persisted assignments.
func SameModuleContinuationSnapshot(ctx context.Context, tx *sql.Tx, sourceID, childID string) error {
	var same bool
	if err := compareContinuationSnapshots(ctx, tx, sourceID, childID).Scan(&same); err != nil {
		return err
	}
	if !same {
		return core.ErrConflict
	}
	return nil
}
