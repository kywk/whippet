package manager

import (
	"encoding/json"
	"os"
	"testing"
)

// The Server and Worker run the same cases against their own validators.
func TestSharedSchemaCases(t *testing.T) {
	raw, err := os.ReadFile("../../../../contracts/testdata/tool-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name           string
			Schema         json.RawMessage
			Accept, Reject []any
		}
	}
	if err = json.Unmarshal(raw, &file); err != nil || len(file.Cases) == 0 {
		t.Fatal("unreadable cases", err)
	}
	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			schema, err := parseToolSchema(c.Schema)
			if err != nil {
				t.Fatal(err)
			}
			for want, values := range map[bool][]any{true: c.Accept, false: c.Reject} {
				for _, value := range values {
					if got := schema.matches(value); got != want {
						text, _ := json.Marshal(value)
						t.Errorf("%s: got %v, want %v", text, got, want)
					}
				}
			}
		})
	}
}
