package assembly

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func TestM10RegistryAndHarnessRequest(t *testing.T) {
	registry, err := toolregistry.Load()
	if err != nil {
		t.Fatal(err)
	}
	if registry.Version == "" || !author.Sha256Hex(registry.SHA256) {
		t.Fatal("missing registry snapshot")
	}
	request := author.HarnessToolRequest{CallID: core.NewID(), Name: "read_conversation_history", Arguments: json.RawMessage(`{"cursor":null}`)}
	data, _ := json.Marshal(request)
	if _, _, err := author.DecodeHarnessRequest(data, registry); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{}`, `{"cursor":null,"workspaceId":"other"}`, `{"cursor":42}`, `null`} {
		request.Arguments = json.RawMessage(args)
		data, _ = json.Marshal(request)
		if _, _, err := author.DecodeHarnessRequest(data, registry); err == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	request.Name = "update_draft"
	request.Arguments = json.RawMessage(`{}`)
	data, _ = json.Marshal(request)
	if _, _, err := author.DecodeHarnessRequest(data, registry); err == nil {
		t.Fatal("worker tool accepted")
	}
	request.Name = "catalog_search"
	data, _ = json.Marshal(request)
	if _, _, err := author.DecodeHarnessRequest(data, registry); err == nil {
		t.Fatal("invalid platform arguments accepted")
	}
}
func TestM10HarnessSnapshotCannotDowngrade(t *testing.T) {
	r, err := toolregistry.Load()
	if err != nil {
		t.Fatal(err)
	}
	input := author.AuthorInput{SkillID: "test-author", SkillVersion: "1", Skills: []author.SkillSnapshot{{ID: "test-author", Version: "1", SHA256: strings.Repeat("a", 64), ManifestSHA256: strings.Repeat("b", 64), ReferenceHashes: map[string]string{}}}, Budget: &author.AuthorBudget{MaxModelRequests: 1, MaxToolCalls: 1, MaxDurationMS: 1000}, Model: &author.AuthorModel{Provider: "opencode", Model: "configured-model"}, AllowedTools: []string{"read_conversation_history"}, ToolRegistryVersion: r.Version, ToolRegistrySHA256: r.SHA256}
	if err := author.ValidateToolSnapshot(input, r, "read_conversation_history"); err != nil {
		t.Fatal(err)
	}
	input.ToolRegistrySHA256 = ""
	if author.ValidateToolSnapshot(input, r, "read_conversation_history") == nil {
		t.Fatal("partial snapshot accepted")
	}
	input.ToolRegistrySHA256 = r.SHA256
	input.AllowedTools = []string{}
	if author.ValidateToolSnapshot(input, r, "read_conversation_history") == nil {
		t.Fatal("ungranted capability accepted")
	}
}
