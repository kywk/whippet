package assembly

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

func m10SkillRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	source := toolregistry.RepositoryFile("runtimes", "worker", "skills")
	for _, id := range []string{"test-author", "workspace-author", "acceptance-summary", "playwright-authoring", "module-authoring", "usecase-planner"} {
		err := filepath.WalkDir(filepath.Join(source, id), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			dest := filepath.Join(root, relative)
			if entry.IsDir() {
				return os.MkdirAll(dest, 0700)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(dest, data, 0600)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WHIPPET_SKILLS_PATH", root)
	t.Setenv("WHIPPET_AI_MODEL", "muse-spark-1.3-contributor")
	return root
}
func TestM10SkillSnapshotPolicyAndDrift(t *testing.T) {
	root := m10SkillRoot(t)
	input := author.AuthorInput{SkillID: "test-author", AllowedTools: []string{"read_draft", "read_conversation_history", "unknown_tool"}}
	if err := author.SnapshotAuthor(&input); err != nil {
		t.Fatal(err)
	}
	if len(input.Skills) != 2 || input.Skills[0].ID != "test-author" || input.Skills[1].ID != "playwright-authoring" || input.Skills[1].ReferenceHashes["recipe"] == "" {
		t.Fatal("recipe pins missing")
	}
	if input.Model.Provider != "opencode" || input.Budget.MaxModelRequests != 8 {
		t.Fatal("primary policy missing")
	}
	if strings.Join(input.AllowedTools, ",") != "read_author_snapshot,read_conversation_history,read_draft,read_skill_reference" {
		t.Fatalf("policy widened %v", input.AllowedTools)
	}
	for _, pin := range input.Skills {
		f, ok := input.SkillFiles[pin.ID]
		if !ok || core.ScriptHash(f.Main) != pin.SHA256 || core.ScriptHash(f.Manifest) != pin.ManifestSHA256 || len(f.References) != len(pin.ReferenceHashes) {
			t.Fatal("snapshot lacks verified file bytes")
		}
		for id, hash := range pin.ReferenceHashes {
			if core.ScriptHash(f.References[id]) != hash {
				t.Fatal("snapshot reference hash mismatch")
			}
		}
	}
	prior := input.Skills[0].SHA256
	path := filepath.Join(root, "test-author", "SKILL.md")
	if err := os.WriteFile(path, []byte("new valid skill"), 0600); err != nil {
		t.Fatal(err)
	}
	next := author.AuthorInput{SkillID: "test-author", AllowedTools: []string{}}
	if err := author.SnapshotAuthor(&next); err != nil {
		t.Fatal(err)
	}
	if next.Skills[0].SHA256 == prior || input.Skills[0].SHA256 != prior || next.SkillFiles["test-author"].Main != "new valid skill" || core.ScriptHash(input.SkillFiles["test-author"].Main) != prior {
		t.Fatal("enqueue did not snapshot new bytes independently")
	}
	data, _ := json.Marshal(input)
	if strings.Contains(string(data), "apiKey") || strings.Contains(string(data), "baseURL") {
		t.Fatal("provider secrets leaked")
	}
	if err := os.WriteFile(filepath.Join(root, "playwright-authoring", "references", "recipe.md"), []byte("drift"), 0600); err != nil {
		t.Fatal(err)
	}
	if author.SnapshotAuthor(&next) == nil {
		t.Fatal("mismatched reference accepted")
	}
}
func TestM10SkillLimitsAndSummaryZeroTools(t *testing.T) {
	root := m10SkillRoot(t)
	input := author.AuthorInput{SkillID: "acceptance-summary", AllowedTools: []string{}}
	if err := author.SnapshotAuthor(&input); err != nil {
		t.Fatal(err)
	}
	if len(input.Skills) != 1 || input.Budget.MaxToolCalls != 0 || len(input.AllowedTools) != 0 {
		t.Fatal("summary gained tools")
	}
	path := filepath.Join(root, "test-author", "SKILL.md")
	for _, size := range []int{8192, 8193} {
		if err := os.WriteFile(path, []byte(strings.Repeat("a", size)), 0600); err != nil {
			t.Fatal(err)
		}
		input = author.AuthorInput{SkillID: "test-author"}
		err := author.SnapshotAuthor(&input)
		if (size == 8192) != (err == nil) {
			t.Fatalf("size %d: %v", size, err)
		}
	}
	t.Setenv("WHIPPET_AI_MODEL", "different-model")
	input = author.AuthorInput{SkillID: "acceptance-summary"}
	if author.SnapshotAuthor(&input) == nil {
		t.Fatal("backend model mismatch accepted")
	}
}
func TestM10SkillPathEscapeAndSymlink(t *testing.T) {
	root := m10SkillRoot(t)
	for _, path := range []string{"../outside", "/etc/passwd", "test-author/../SKILL.md", "test-author\\SKILL.md"} {
		if _, err := author.ReadSkillFile(root, path, 8192); err == nil {
			t.Fatal("escape accepted", path)
		}
	}
	if err := os.Symlink(filepath.Join(root, "test-author", "SKILL.md"), filepath.Join(root, "link.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := author.ReadSkillFile(root, "link.md", 8192); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestSkillFilesDispatchAndBounds(t *testing.T) {
	root := m10SkillRoot(t)
	original := author.AuthorInput{SkillID: "usecase-planner", ConversationID: core.NewID(), BaseRevision: 1}
	if err := author.SnapshotAuthor(&original); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		alter func(*author.AuthorInput)
		valid bool
	}{
		{"verified", func(*author.AuthorInput) {}, true},
		{"missing files", func(a *author.AuthorInput) { a.SkillFiles = nil }, false},
		{"wrong skill", func(a *author.AuthorInput) { a.SkillFiles["extra"] = a.SkillFiles[a.SkillID] }, false},
		{"missing reference", func(a *author.AuthorInput) { delete(a.SkillFiles[a.SkillID].References, "stages") }, false},
		{"modified reference", func(a *author.AuthorInput) { a.SkillFiles[a.SkillID].References["stages"] += "!" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a author.AuthorInput
			if err := json.Unmarshal([]byte(core.JSONText(original)), &a); err != nil {
				t.Fatal(err)
			}
			tc.alter(&a)
			dest := rundomain.Assignment{Run: rundomain.Run{Kind: "author"}}
			err := rundomain.DecodeAssignmentAuthor(&dest, core.JSONText(a))
			if (err == nil) != tc.valid {
				t.Fatal("unexpected dispatch result", err)
			}
		})
	}
	var nullPacket map[string]json.RawMessage
	if err := json.Unmarshal([]byte(core.JSONText(original)), &nullPacket); err != nil {
		t.Fatal(err)
	}
	nullPacket["skillFiles"] = json.RawMessage(`null`)
	if err := rundomain.DecodeAssignmentAuthor(&rundomain.Assignment{Run: rundomain.Run{Kind: "author"}}, core.JSONText(nullPacket)); err == nil {
		t.Fatal("explicit null must not dispatch")
	}
	// An independently valid, bounded reference can exceed the packet cap once JSON escaped.
	dir := filepath.Join(root, "usecase-planner")
	var m author.SkillManifest
	if err := json.Unmarshal([]byte(original.SkillFiles[original.SkillID].Manifest), &m); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("\x01", 128<<10)
	m.References[0].SHA256 = core.ScriptHash(long)
	if err := os.WriteFile(filepath.Join(dir, m.References[0].Path), []byte(long), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(core.JSONText(m)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := author.SnapshotAuthor(&original); err != author.ErrSkillUnavailable {
		t.Fatal("oversize serialized packet accepted", err)
	}
}
