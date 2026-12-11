package assembly

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/testcase"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func m10PlatformInput(t *testing.T, role string) (author.AuthorInput, *toolregistry.ToolRegistry) {
	t.Helper()
	r, e := toolregistry.Load()
	if e != nil {
		t.Fatal(e)
	}
	m, p, files, e := author.LoadSkill(toolregistry.RepositoryFile("runtimes", "worker", "skills"), role, r)
	if e != nil {
		t.Fatal(e)
	}
	return author.AuthorInput{SkillID: role, SkillVersion: p.Version, Skills: []author.SkillSnapshot{p}, SkillFiles: author.SkillFileSnapshot{p.ID: files}, Budget: &m.Budget, Model: &m.Model, ToolRegistryVersion: r.Version, ToolRegistrySHA256: r.SHA256, AllowedTools: []string{"update_module_candidate", "request_module_validation", "propose_plan"}, Platform: &author.AuthorPlatform{}}, r
}
func TestM10PlatformFinalGuards(t *testing.T) {
	input, r := m10PlatformInput(t, "module-authoring")
	metadata := &testcase.Module{Slug: "setup", ModuleKind: "setup", ExportName: "prepare", Harness: strings.Repeat("\x01", testcase.MaxScriptBytes)}
	input.Platform.Module = metadata
	script := strings.Repeat("\x01", testcase.MaxScriptBytes)
	raw, _ := json.Marshal(author.ModuleAuthorOutput{Message: core.StringPointer("candidate"), Script: &script, Module: metadata, RequestValidation: new(bool)})
	if len(raw) <= int(rundomain.MaxAuthorArtifactBytes) {
		t.Fatal("fixture does not exercise module exception")
	}
	if _, e := author.DecodeModuleAuthorOutput(raw, input, r); e != nil {
		t.Fatal(e)
	}
	if _, e := author.DecodeModuleAuthorOutput(append(raw, []byte(strings.Repeat(" ", int(rundomain.MaxModuleAuthorArtifactBytes)))...), input, r); e == nil {
		t.Fatal("oversized module accepted")
	}
	if rundomain.RunArtifactLimit("author.json", "author", "test-author") != rundomain.MaxAuthorArtifactBytes || rundomain.RunArtifactLimit("author.json", "run", "module-authoring") != rundomain.MaxAuthorArtifactBytes || rundomain.RunArtifactLimit("author.json", "author", "module-authoring") != rundomain.MaxModuleAuthorArtifactBytes {
		t.Fatal("authority exception wrong")
	}
	planner, r := m10PlatformInput(t, "usecase-planner")
	valid := `{"message":"plan","planCandidate":{"candidateRef":"` + core.NewID() + `"}}`
	if _, e := author.DecodePlannerAuthorOutput([]byte(valid), planner, r); e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{`{"message":"plan","planCandidate":{"stages":[]}}`, `{"message":"plan","planCandidate":{"candidateRef":"opaque"}}`, strings.TrimSuffix(valid, "}") + `,"requestValidation":false}`, strings.TrimSuffix(valid, "}") + `,"partial":{}}`} {
		if _, e := author.DecodePlannerAuthorOutput([]byte(raw), planner, r); e == nil {
			t.Fatal("invalid planner final accepted")
		}
	}
	planner.Platform.StageID = core.StringPointer("stage")
	if author.ValidateAuthorPlatform(planner, "usecase") == nil {
		t.Fatal("planner Stage accepted")
	}
	input.SkillID = "test-author"
	if author.ValidateAuthorPlatform(input, "test") == nil {
		t.Fatal("ordinary primary platform accepted")
	}
}

func TestPlannerBlockerOutputWithoutCandidate(t *testing.T) {
	input, r := m10PlatformInput(t, "usecase-planner")
	if _, err := author.DecodePlannerAuthorOutput([]byte(`{"message":"請先設定角色；尚未建立 Plan。"}`), input, r); err != nil {
		t.Fatal("valid blocker rejected", err)
	}
	for _, raw := range []string{`{"message":"blocker","planCandidate":null}`, `{"message":"blocker","script":"fake"}`, `{"message":"blocker","requestValidation":true}`} {
		if _, err := author.DecodePlannerAuthorOutput([]byte(raw), input, r); err == nil {
			t.Fatal("unsafe blocker accepted")
		}
	}
}
