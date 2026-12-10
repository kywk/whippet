package author

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type SkillSnapshot struct {
	ID              string            `json:"id"`
	Version         string            `json:"version"`
	SHA256          string            `json:"sha256"`
	ManifestSHA256  string            `json:"manifestSha256"`
	ReferenceHashes map[string]string `json:"referenceHashes"`
}
type AuthorBudget struct {
	MaxModelRequests int  `json:"maxModelRequests"`
	MaxToolCalls     int  `json:"maxToolCalls"`
	MaxDurationMS    int  `json:"maxDurationMs"`
	MaxOutputTokens  *int `json:"maxOutputTokens,omitempty"`
}

// The output-token cap is optional in the current skill manifest.
// Missing stays missing in stored/forwarded snapshots; null is never a default.
func (b *AuthorBudget) UnmarshalJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return core.ErrInvalid
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return core.ErrInvalid
		}
		key, ok := token.(string)
		if !ok {
			return core.ErrInvalid
		}
		if _, exists := fields[key]; exists {
			return core.ErrInvalid
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return core.ErrInvalid
		}
		fields[key] = value
	}
	if _, err := dec.Token(); err != nil || dec.Decode(new(any)) != io.EOF {
		return core.ErrInvalid
	}
	if len(fields) != 3 && len(fields) != 4 {
		return core.ErrInvalid
	}
	for _, key := range []string{"maxModelRequests", "maxToolCalls", "maxDurationMs"} {
		if _, ok := fields[key]; !ok {
			return core.ErrInvalid
		}
	}
	type plain AuthorBudget
	var next plain
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if strict.Decode(&next) != nil || !validSkillBudget(AuthorBudget(next)) {
		return core.ErrInvalid
	}
	*b = AuthorBudget(next)
	return nil
}
func (b AuthorBudget) EffectiveMaxOutputTokens() int {
	if b.MaxOutputTokens == nil {
		return 8192
	}
	return *b.MaxOutputTokens
}
func ValidPrimaryBudget(b AuthorBudget, skill string) bool {
	return validSkillBudget(b) && (b.EffectiveMaxOutputTokens() <= 8192 || skill == "module-authoring")
}

type AuthorModel struct {
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort"`
}

// No fallback on partial snapshots. Loading references is a separate Worker
// responsibility, but Server binds capabilities to the exact packaged registry.
func ValidateToolSnapshot(input AuthorInput, registry *toolregistry.ToolRegistry, name string) error {
	if registry == nil || input.ToolRegistryVersion != registry.Version || input.ToolRegistrySHA256 != registry.SHA256 || len(input.Skills) == 0 || input.Budget == nil || input.Model == nil {
		return ErrHistoryUnavailable
	}
	if !ValidPrimaryBudget(*input.Budget, input.SkillID) || input.Model.Provider != "opencode" || input.Model.Model == "" {
		return ErrHistoryUnavailable
	}
	if input.Skills[0].ID != input.SkillID || input.Skills[0].Version != input.SkillVersion {
		return ErrHistoryUnavailable
	}
	seen := map[string]bool{}
	for _, skill := range input.Skills {
		if skill.ID == "" || skill.Version == "" || !Sha256Hex(skill.SHA256) || !Sha256Hex(skill.ManifestSHA256) || skill.ReferenceHashes == nil || seen[skill.ID] {
			return ErrHistoryUnavailable
		}
		seen[skill.ID] = true
		for _, hash := range skill.ReferenceHashes {
			if !Sha256Hex(hash) {
				return ErrHistoryUnavailable
			}
		}
	}
	for i := 2; i < len(input.Skills); i++ {
		if input.Skills[i-1].ID >= input.Skills[i].ID {
			return ErrHistoryUnavailable
		}
	}
	allowed := false
	for _, tool := range input.AllowedTools {
		if _, ok := registry.Tool(tool); !ok {
			return ErrHistoryUnavailable
		}
		if tool == name {
			allowed = true
		}
	}
	if !allowed {
		return ErrHistoryUnavailable
	}
	return nil
}
func Sha256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
