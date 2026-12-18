package author

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// CompanyAuthorSettings pins the harness engine (and optional company text) a
// managed author attempt runs with.
type CompanyAuthorSettings struct {
	ID                 string `json:"id"`
	Harness            string `json:"harness"`
	DomainInstructions string `json:"domainInstructions"`
}

func ValidCompanyAuthorText(value string) bool {
	return len(value) <= 32768 && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// The enqueue-time author_payload still owns all Whippet policy and is shared
// with completion and continuation. Only the attempt's author receives this overlay.
type GatewayAuthorSnapshot struct {
	SourceSHA256  string                 `json:"sourceSha256"`
	CompanyAgent  *CompanyAuthorSettings `json:"companyAgent,omitempty"`
	Skills        []SkillSnapshot        `json:"skills,omitempty"`
	SkillFiles    SkillFileSnapshot      `json:"skillFiles,omitempty"`
	ExternalTools *[]string              `json:"externalTools,omitempty"`
}

func ApplyGatewayAuthorSnapshot(input *AuthorInput, frozen *GatewayAuthorSnapshot) error {
	if frozen == nil {
		return nil
	}
	if input == nil || !Sha256Hex(frozen.SourceSHA256) {
		return ErrSkillUnavailable
	}
	if frozen.Skills != nil {
		input.Skills, input.SkillFiles = frozen.Skills, frozen.SkillFiles
		if input.SkillFiles == nil || len(input.Skills) == 0 || input.Skills[0].ID != input.SkillID ||
			input.Skills[0].Version != input.SkillVersion || !ValidSkillFiles(*input) {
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
		runtime.SHA256 = RuntimeDigest(runtime.AuthorRuntimeData)
		input.Runtime = &runtime
	}
	return nil
}

func DecodeGatewayAuthorSnapshot(input *AuthorInput, raw []byte) error {
	if raw == nil {
		return nil
	}
	var snapshot GatewayAuthorSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return ErrSkillUnavailable
	}
	return ApplyGatewayAuthorSnapshot(input, &snapshot)
}
