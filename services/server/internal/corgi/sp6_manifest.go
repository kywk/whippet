package corgi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	corgisdk "github.com/whippet/corgi/sdks/go"
)

// SP6Namespace is Whippet's resource namespace in Corgi. Full names are whippet.<skill>.
const SP6Namespace = "whippet"

// SP6SkillIDs are the eight skills declared with the two requirements.
var SP6SkillIDs = []string{
	"workspace-author", "usecase-planner", "catalog-reuse", "test-author",
	"playwright-authoring", "module-authoring", "usecase-healer", "acceptance-summary",
}

// SP6Requirements are the requirement names that role routing uses (AA-13).
var SP6Requirements = []string{"workspace-setup", "qa-author"}

type sp6SkillManifest struct {
	References []struct{ ID, Path, SHA256 string } `json:"references"`
}

// SP6SkillBody flattens SKILL.md and its references into the single UTF-8 body
// Manifest 1.0 allows (≤32768 bytes; no bundles). Every reference sha256 listed
// in manifest.json is verified first, so a drifted file is refused.
func SP6SkillBody(skillsRoot, id string) (string, error) {
	dir := filepath.Join(skillsRoot, id)
	main, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", err
	}
	var m sp6SkillManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	var b strings.Builder
	b.Write(main)
	for _, r := range m.References {
		data, err := os.ReadFile(filepath.Join(dir, r.Path))
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != r.SHA256 {
			return "", fmt.Errorf("skill %s reference %s sha256 mismatch", id, r.ID)
		}
		fmt.Fprintf(&b, "\n\n<!-- reference:%s path:%s sha256:%s -->\n", r.ID, r.Path, r.SHA256)
		b.Write(data)
	}
	return b.String(), nil
}

func sp6Refs(ids ...string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = SP6Namespace + "." + id
	}
	return out
}

// SP6Manifest builds the Manifest 1.0 document: two requirements, eight skills.
// project is the parent project (slug or prj_ id); accessClient, when set, makes
// the handshake fail with access_client_mismatch on a different lineage.
func SP6Manifest(skillsRoot, project, accessClient string) (*corgisdk.ManifestDocument, error) {
	doc := &corgisdk.ManifestDocument{ManifestVersion: "1.0", Project: project, AccessClient: accessClient, Namespace: SP6Namespace}
	for _, id := range SP6SkillIDs {
		body, err := SP6SkillBody(skillsRoot, id)
		if err != nil {
			return nil, err
		}
		doc.Skills = append(doc.Skills, corgisdk.ManifestResource{Name: id, Version: "1.0.0", Content: body})
	}
	str := map[string]any{"type": "string"}
	object := map[string]any{"type": "object"}
	schema := func(props map[string]any, required ...string) map[string]any {
		o := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(required) > 0 {
			o["required"] = required
		}
		return o
	}
	input := schema(map[string]any{"task": str, "context": object}, "task")
	doc.Agents = []corgisdk.ManifestAgent{
		{
			Name: "workspace-setup", RequiredSkills: sp6Refs("workspace-author"),
			InputSchema: input, OutputSchema: schema(map[string]any{"proposal": object}, "proposal"),
		},
		{
			Name:           "qa-author",
			RequiredSkills: sp6Refs("usecase-planner", "test-author", "module-authoring", "acceptance-summary", "playwright-authoring"),
			OptionalSkills: sp6Refs("catalog-reuse", "usecase-healer"),
			InputSchema:    input, OutputSchema: schema(map[string]any{"candidate": object}, "candidate"),
		},
	}
	return doc, nil
}
