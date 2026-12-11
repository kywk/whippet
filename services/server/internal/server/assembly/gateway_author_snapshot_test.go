package assembly

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

func TestGatewayCompanySkillSelection(t *testing.T) {
	base := author.AuthorInput{SkillID: "test-author", AllowedTools: []string{"read_draft"}}
	if err := author.SnapshotAuthor(&base); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		skills []string
	}{
		{"empty", []string{}},
		{"missing-primary", []string{"playwright-authoring"}},
		{"missing-required-helper", []string{"test-author", "usecase-healer"}},
		{"unknown", []string{"test-author", "playwright-authoring", "../local"}},
		{"wrong-role", []string{"playwright-authoring", "usecase-planner"}},
		{"duplicate", []string{"test-author", "playwright-authoring", "test-author"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := author.FreezeGatewayAuthor(agentgateway.Assignment{AgentID: "fixture", Capability: corgi.AuthorCapability, Harness: "builtin", Skills: test.skills}, &base); !errors.Is(err, author.ErrSkillUnavailable) {
				t.Fatalf("skill selection should be rejected: %v", err)
			}
		})
	}
	company := agentgateway.Assignment{AgentID: "fixture", Harness: "builtin", Capability: corgi.AuthorCapability, DomainInstructions: "Use the workspace terms."}
	fallback, err := author.FreezeGatewayAuthor(company, &base)
	if err != nil || fallback.CompanyAgent == nil || fallback.Skills != nil {
		t.Fatalf("omitted selection should use the required packaged skills: %v", err)
	}
	// Adding auxiliary skills preserves the frozen primary files.
	input := base
	company.Skills = []string{"usecase-healer", "test-author", "playwright-authoring", "acceptance-summary"}
	frozen, err := author.FreezeGatewayAuthor(company, &input)
	if err != nil {
		t.Fatal(err)
	}
	if err := author.DecodeGatewayAuthorSnapshot(&input, []byte(core.JSONText(frozen))); err != nil {
		t.Fatal(err)
	}
	if len(frozen.Skills) != 3 || frozen.Skills[0].ID != "test-author" || frozen.Skills[1].ID != "playwright-authoring" ||
		frozen.Skills[2].ID != "usecase-healer" || !author.ValidSkillFiles(input) || input.Budget != base.Budget ||
		input.Model != base.Model || !slices.Equal(input.AllowedTools, base.AllowedTools) {
		t.Fatal("effective user skill changed the Whippet author policy or lost frozen pins")
	}
	slices.Reverse(company.Skills)
	if gatewayAuthorSource(company) != frozen.SourceSHA256 {
		t.Fatal("reordering an otherwise equal skill set should not change its source")
	}
	company.DomainInstructions = "Different workspace terms."
	if gatewayAuthorSource(company) == frozen.SourceSHA256 {
		t.Fatal("instruction drift should change the source")
	}
	for _, harness := range []string{"", "unrecognized"} {
		company.Harness = harness
		if _, err := author.FreezeGatewayAuthor(company, &base); !errors.Is(err, author.ErrSkillUnavailable) {
			t.Fatalf("accepted unavailable harness %q", harness)
		}
	}
	company.Harness = strings.Repeat("測", 10923)
	if _, err := author.FreezeGatewayAuthor(company, &base); !errors.Is(err, author.ErrSkillUnavailable) {
		t.Fatal("overlong company harness was accepted")
	}

	var empty, omitted agentgateway.Assignment
	if json.Unmarshal([]byte(`{"agent_id":"fixture","skills":[]}`), &empty) != nil ||
		json.Unmarshal([]byte(`{"agent_id":"fixture"}`), &omitted) != nil ||
		gatewayAuthorSource(empty) == gatewayAuthorSource(omitted) {
		t.Fatal("Whippet must distinguish an explicit wire array from an omitted field")
	}
}

var gatewayAuthorSource = corgi.AuthorSource
