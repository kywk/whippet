package sp6

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	corgi "github.com/whippet/corgi/sdks/go"
)

// Namespace 為 Whippet 在 Corgi 的資源命名空間。完整名稱為 whippet.<skill>。
const Namespace = "whippet"

var SkillIDs = []string{
	"workspace-author", "usecase-planner", "catalog-reuse", "test-author",
	"playwright-authoring", "module-authoring", "usecase-healer", "acceptance-summary",
}

type skillManifest struct {
	References []struct{ ID, Path, SHA256 string } `json:"references"`
}

// SkillBody 把 SKILL.md 與 references 攤平成單一純文字。Manifest 1.0 禁止套件、
// 腳本與附件，資源只有一個 ≤32768 bytes 的 UTF-8 正文，因此 references 只能內嵌。
// 同時核對 manifest.json 記錄的每份 reference sha256。
func SkillBody(root, id string) (string, error) {
	dir := filepath.Join(root, "runtimes", "worker", "skills", id)
	main, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", err
	}
	var m skillManifest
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
			return "", fmt.Errorf("%s reference %s sha256 mismatch", id, r.ID)
		}
		fmt.Fprintf(&b, "\n\n<!-- reference:%s path:%s sha256:%s -->\n", r.ID, r.Path, r.SHA256)
		b.Write(data)
	}
	return b.String(), nil
}

func full(id string) string { return Namespace + "." + id }

func refs(ids ...string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = full(id)
	}
	return out
}

// Document 產生兩個需求與八份技能的 Manifest 1.0 文件。
func Document(root, project string) (*corgi.ManifestDocument, error) {
	doc := &corgi.ManifestDocument{ManifestVersion: "1.0", Project: project, Namespace: Namespace}
	for _, id := range SkillIDs {
		body, err := SkillBody(root, id)
		if err != nil {
			return nil, err
		}
		doc.Skills = append(doc.Skills, corgi.ManifestResource{Name: id, Version: "1.0.0", Content: body})
	}
	obj := map[string]any{"type": "object", "additionalProperties": false}
	with := func(props map[string]any, req ...string) map[string]any {
		o := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(req) > 0 {
			o["required"] = req
		}
		return o
	}
	_ = obj
	str := map[string]any{"type": "string"}
	doc.Agents = []corgi.ManifestAgent{
		{
			Name: "workspace-setup", RequiredSkills: refs("workspace-author"),
			InputSchema:  with(map[string]any{"task": str}, "task"),
			OutputSchema: with(map[string]any{"proposal": map[string]any{"type": "object"}}, "proposal"),
		},
		{
			Name:           "qa-author",
			RequiredSkills: refs("usecase-planner", "test-author", "module-authoring", "acceptance-summary", "playwright-authoring"),
			OptionalSkills: refs("catalog-reuse", "usecase-healer"),
			InputSchema:    with(map[string]any{"task": str}, "task"),
			OutputSchema:   with(map[string]any{"candidate": map[string]any{"type": "object"}}, "candidate"),
		},
	}
	return doc, nil
}
