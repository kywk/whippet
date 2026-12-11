package manager

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func actualSkillPin(t *testing.T, a *AuthorTask) {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(source), "../../../../runtimes/worker/skills", *a.SkillID)
	raw, err := os.ReadFile(filepath.Join(root, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	main, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Budget     json.RawMessage `json:"budget"`
		Model      json.RawMessage `json:"model"`
		References []struct {
			ID     string `json:"id"`
			SHA256 string `json:"sha256"`
		} `json:"references"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		t.Fatal("invalid manifest")
	}
	refs := map[string]string{}
	for _, ref := range manifest.References {
		refs[ref.ID] = ref.SHA256
	}
	a.Skills, _ = json.Marshal([]skillPin{{ID: *a.SkillID, Version: *a.SkillVersion, SHA256: fmt.Sprintf("%x", sha256.Sum256(main)), ManifestSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), ReferenceHashes: refs}})
	a.Budget = manifest.Budget
	a.Model = manifest.Model
}
