package assembly

import (
	"errors"
	"slices"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestModuleEditorSnapshotAndRemainingBudget(t *testing.T) {
	m10SkillRoot(t)
	input, registry := m10PlatformInput(t, "module-authoring")
	input.Platform.Module = &testcase.Module{Slug: "payment", ModuleKind: "step", ExportName: "run"}
	input.AllowedTools = []string{"stage_module_candidate_part", "commit_module_candidate", "read_module_candidate_part", "edit_module_candidate"}
	if err := author.SnapshotAuthor(&input); err != nil {
		t.Fatal(err)
	}
	if !author.HasBrowserTools(&author.AuthorInput{AllowedTools: []string{"edit_module_candidate"}}) {
		t.Fatal("local self-test bypassed scope gate")
	}
	for _, name := range []string{"read_module_candidate_part", "edit_module_candidate"} {
		if !slices.Contains(input.AllowedTools, name) {
			t.Fatal("missing editor capability")
		}
		if author.PlatformServerTool(name) || slices.Contains(author.ExternalTools(input), name) {
			t.Fatal("local editor exposed to MCP/server")
		}
		tool, ok := registry.Tool(name)
		if !ok || tool.Side != "worker" {
			t.Fatal("not registered locally")
		}
	}
	chain := author.ChainBudget{RootRunID: core.NewID(), Ordinal: 2, MaxRuns: 3, Limit: *input.Budget, Spent: author.AuthorUsage{ModelRequests: 7, ToolCalls: 11, DurationMS: 1}}
	legacy := input
	legacy.AllowedTools = []string{"stage_module_candidate_part", "commit_module_candidate"}
	if err := chain.Constrain(&legacy); !errors.Is(err, author.ErrContinuationBudget) {
		t.Fatal("legacy staging cannot finish in one slot", err)
	}
	if err := chain.Constrain(&input); err != nil || input.Budget.MaxModelRequests != 1 || input.Budget.MaxToolCalls != 1 || effectiveOutputTokens(input.Budget) != 16384 {
		t.Fatal("editor did not preserve one-slot allocation", err)
	}
}
