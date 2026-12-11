package author

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

type AuthorPlatform struct {
	PlanID  *string          `json:"planId"`
	StageID *string          `json:"stageId"`
	Module  *testcase.Module `json:"module"`
}

type ModuleAuthorOutput struct {
	Partial             *AuthorPartialOutput `json:"partial,omitempty"`
	Message             *string              `json:"message"`
	Script              *string              `json:"script"`
	Module              *testcase.Module     `json:"module"`
	RequestValidation   *bool                `json:"requestValidation"`
	ConversationSummary *string              `json:"conversationSummary,omitempty"`
}
type PlannerAuthorOutput struct {
	Message       *string `json:"message"`
	PlanCandidate *struct {
		CandidateRef string `json:"candidateRef"`
	} `json:"planCandidate"`
	ConversationSummary *string `json:"conversationSummary,omitempty"`
}

func decodePlatformFinal(data []byte, limit int64, out any) error {
	if int64(len(data)) > limit || !utf8.Valid(data) || core.StrictJSONNoDuplicates(data) != nil {
		return core.ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return core.ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return core.ErrInvalid
	}
	for _, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return core.ErrInvalid
		}
	}
	return nil
}
func validAuthorText(message, summary *string) bool {
	return message != nil && ValidateUserMessage(*message) == nil && !strings.ContainsRune(*message, 0) && (summary == nil || (len(*summary) <= 8192 && utf8.ValidString(*summary) && !strings.ContainsRune(*summary, 0)))
}
func DecodeModuleAuthorOutput(data []byte, input AuthorInput, registry *toolregistry.ToolRegistry) (ModuleAuthorOutput, error) {
	var out ModuleAuthorOutput
	if input.SkillID != "module-authoring" || input.Platform == nil || input.Platform.Module == nil || decodePlatformFinal(data, MaxModuleAuthorArtifactBytes, &out) != nil || out.Script == nil || out.Module == nil || out.RequestValidation == nil || !validAuthorText(out.Message, out.ConversationSummary) {
		return out, core.ErrInvalid
	}
	if ValidateToolSnapshot(input, registry, "update_module_candidate") != nil && ValidateToolSnapshot(input, registry, "commit_module_candidate") != nil {
		return out, core.ErrInvalid
	}
	if *out.RequestValidation && ValidateToolSnapshot(input, registry, "request_module_validation") != nil {
		return out, core.ErrInvalid
	}
	tool, ok := registry.Tool("update_module_candidate")
	if !ok {
		return out, core.ErrInvalid
	}
	raw, err := json.Marshal(struct {
		Script string           `json:"script"`
		Module *testcase.Module `json:"module"`
	}{*out.Script, out.Module})
	if err != nil {
		return out, core.ErrInvalid
	}
	if _, err = toolregistry.ValidateArguments(tool, raw); err != nil {
		return out, err
	}
	if strings.TrimSpace(*out.Script) == "" || strings.ContainsRune(*out.Script, 0) || testcase.ValidateModule(out.Module, input.Platform.Module.Slug, ValidateModuleArguments) != nil {
		return out, core.ErrInvalid
	}
	if err := ValidateModulePartial(out, input, registry); err != nil {
		return out, err
	}
	return out, nil
}
func DecodePlannerAuthorOutput(data []byte, input AuthorInput, registry *toolregistry.ToolRegistry) (PlannerAuthorOutput, error) {
	var out PlannerAuthorOutput
	if input.SkillID != "usecase-planner" || input.Platform == nil || input.Platform.Module != nil || input.Platform.StageID != nil || decodePlatformFinal(data, MaxAuthorArtifactBytes, &out) != nil || !validAuthorText(out.Message, out.ConversationSummary) || (out.PlanCandidate != nil && !core.ValidID(out.PlanCandidate.CandidateRef)) || ValidateToolSnapshot(input, registry, "propose_plan") != nil {
		return out, core.ErrInvalid
	}
	// Ownership and last-successful-candidate checks require the completion transaction.
	return out, nil
}
func ValidateAuthorPlatform(input AuthorInput, kind string) error {
	p := input.Platform
	switch input.SkillID {
	case "module-authoring":
		if kind != "module" || p == nil || p.Module == nil || (p.PlanID == nil) != (p.StageID == nil) || !testcase.ValidModuleSlug(p.Module.Slug) || !testcase.ValidExportName(p.Module.ExportName) {
			return core.ErrInvalid
		}
		if p.PlanID != nil && (!core.ValidID(*p.PlanID) || strings.TrimSpace(*p.StageID) == "") {
			return core.ErrInvalid
		}
		if p.Module.ModuleKind != "setup" && p.Module.ModuleKind != "step" && p.Module.ModuleKind != "page" {
			return core.ErrInvalid
		}
	case "usecase-planner":
		if kind != "usecase" || p == nil || p.Module != nil || p.StageID != nil || (p.PlanID != nil && !core.ValidID(*p.PlanID)) {
			return core.ErrInvalid
		}
	default:
		if p != nil {
			return core.ErrInvalid
		}
	}
	return nil
}

func ValidateModuleArguments(module *testcase.Module) error {
	registry, err := toolregistry.Load()
	if err != nil {
		return ErrSkillUnavailable
	}
	tool, ok := registry.Tool("update_module_candidate")
	if !ok {
		return core.ErrInvalid
	}
	raw, err := json.Marshal(map[string]any{"script": "", "module": module})
	if err != nil {
		return core.ErrInvalid
	}
	_, err = toolregistry.ValidateArguments(tool, raw)
	return err
}

func DecodeAssignment(payload string) (*AuthorInput, error) {
	var input AuthorInput
	if json.Unmarshal([]byte(payload), &input) != nil || !core.ValidID(input.ConversationID) || input.BaseRevision < 1 {
		return nil, fmt.Errorf("invalid author input snapshot")
	}
	if !ValidSkillFiles(input) {
		return nil, fmt.Errorf("invalid author skill files snapshot")
	}
	if input.Budget != nil && (!ValidPrimaryBudget(*input.Budget, input.SkillID) || (input.Budget.EffectiveMaxOutputTokens() > 8192 && (len(input.Skills) == 0 || input.Skills[0].ID != "module-authoring"))) {
		return nil, fmt.Errorf("invalid author budget snapshot")
	}
	return &input, nil
}
