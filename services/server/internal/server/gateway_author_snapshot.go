package server

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/whippet/whippet/services/server/internal/agentgateway"
	"github.com/whippet/whippet/services/server/internal/corgi"
)

// The enqueue-time author_payload still owns all Whippet policy and is shared
// with completion and continuation. Only the attempt's author receives this overlay.
type gatewayAuthorSnapshot struct {
	SourceSHA256  string                 `json:"sourceSha256"`
	CompanyAgent  *CompanyAuthorSettings `json:"companyAgent,omitempty"`
	Skills        []SkillSnapshot        `json:"skills,omitempty"`
	SkillFiles    SkillFileSnapshot      `json:"skillFiles,omitempty"`
	ExternalTools *[]string              `json:"externalTools,omitempty"`
}

func gatewayAuthorSkill(primary, id string) (known, supplemental bool) {
	switch id {
	case "test-author", "workspace-author", "acceptance-summary", "module-authoring", "usecase-planner", "playwright-authoring":
		return true, false
	case "usecase-healer":
		return true, primary == "test-author" || primary == "module-authoring"
	case "catalog-reuse":
		return true, primary == "usecase-planner"
	}
	return false, false
}

func freezeGatewayAuthor(a agentgateway.Assignment, input *AuthorInput) (*gatewayAuthorSnapshot, error) {
	frozen := &gatewayAuthorSnapshot{SourceSHA256: corgi.AuthorSource(a)}
	if a.Capability == gatewayAuthorCapability && !slices.Contains([]string{"builtin", "vercel", "pi"}, a.Harness) {
		return nil, ErrSkillUnavailable
	}
	if a.Capability == gatewayExternalCapability && a.Tools != nil {
		frozen.ExternalTools = &a.Tools
	}
	if a.Harness == "" && a.DomainInstructions == "" && a.Skills == nil {
		return frozen, nil // Corgi v1 also omits an explicitly empty selection.
	}
	if !agentgateway.ValidID(a.AgentID) || !corgi.ValidCompanyAuthorText(a.Harness) || !corgi.ValidCompanyAuthorText(a.DomainInstructions) ||
		input == nil || len(input.Skills) == 0 || input.Skills[0].ID != input.SkillID {
		return nil, ErrSkillUnavailable
	}
	frozen.CompanyAgent = &CompanyAuthorSettings{ID: a.AgentID, Harness: a.Harness, DomainInstructions: a.DomainInstructions}
	if a.Skills == nil {
		return frozen, nil
	}

	selected := make(map[string]bool, len(a.Skills))
	for _, id := range a.Skills {
		if selected[id] {
			return nil, ErrSkillUnavailable
		}
		selected[id] = true
	}
	for _, pin := range input.Skills {
		if !selected[pin.ID] {
			return nil, ErrSkillUnavailable
		}
		delete(selected, pin.ID)
	}
	for id := range selected {
		known, supplemental := gatewayAuthorSkill(input.SkillID, id)
		if !known {
			return nil, ErrSkillUnavailable
		}
		if !supplemental {
			delete(selected, id)
		}
	}
	if len(selected) == 0 {
		return frozen, nil
	}
	registry, err := loadToolRegistry()
	if err != nil || registry.Version != input.ToolRegistryVersion || registry.SHA256 != input.ToolRegistrySHA256 {
		return nil, ErrSkillUnavailable
	}
	root := authorSkillRoot()
	frozen.Skills = slices.Clone(input.Skills)
	frozen.SkillFiles = maps.Clone(input.SkillFiles)
	if frozen.SkillFiles == nil {
		return nil, ErrSkillUnavailable
	}
	for id := range selected {
		_, pin, files, err := loadSkill(root, id, registry)
		if err != nil {
			return nil, err
		}
		frozen.SkillFiles[id] = files
		frozen.Skills = append(frozen.Skills, pin)
	}
	// The primary controls model, budget and output; auxiliaries are ordered by ID.
	slices.SortFunc(frozen.Skills[1:], func(a, b SkillSnapshot) int { return strings.Compare(a.ID, b.ID) })
	effective := *input
	if err := applyGatewayAuthorSnapshot(&effective, frozen); err != nil {
		return nil, err
	}
	return frozen, nil
}

func applyGatewayAuthorSnapshot(input *AuthorInput, frozen *gatewayAuthorSnapshot) error {
	if frozen == nil {
		return nil
	}
	if input == nil || !sha256Hex(frozen.SourceSHA256) {
		return ErrSkillUnavailable
	}
	if frozen.Skills != nil {
		input.Skills, input.SkillFiles = frozen.Skills, frozen.SkillFiles
		if input.SkillFiles == nil || len(input.Skills) == 0 || input.Skills[0].ID != input.SkillID ||
			input.Skills[0].Version != input.SkillVersion || !validSkillFiles(*input) {
			return ErrSkillUnavailable
		}
	}
	input.CompanyAgent = frozen.CompanyAgent
	if agent := frozen.CompanyAgent; agent != nil && input.Runtime != nil && slices.Contains([]string{"builtin", "vercel", "pi"}, agent.Harness) {
		runtime := *input.Runtime
		runtime.Engine = agent.Harness
		if runtime.Engine != "builtin" && runtime.ContextWindowTokens == 0 {
			runtime.ContextWindowTokens = runtime.ContextInputTokens
		}
		runtime.SHA256 = runtimeDigest(runtime.AuthorRuntimeData)
		input.Runtime = &runtime
	}
	return nil
}

func decodeGatewayAuthorSnapshot(input *AuthorInput, raw []byte) error {
	if raw == nil {
		return nil
	}
	var snapshot gatewayAuthorSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return ErrSkillUnavailable
	}
	return applyGatewayAuthorSnapshot(input, &snapshot)
}
