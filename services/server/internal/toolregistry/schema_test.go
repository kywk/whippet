package toolregistry

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
)

// The Manager and Worker run the same cases against their own validators.
func TestSharedSchemaCases(t *testing.T) {
	raw, err := os.ReadFile("../../../../contracts/testdata/tool-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name           string
			Schema         map[string]any
			Accept, Reject []any
		}
	}
	if err = json.Unmarshal(raw, &file); err != nil || len(file.Cases) == 0 {
		t.Fatal("unreadable cases", err)
	}
	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			for want, values := range map[bool][]any{true: c.Accept, false: c.Reject} {
				for _, value := range values {
					if got := MatchesToolSchema(c.Schema, value); got != want {
						text, _ := json.Marshal(value)
						t.Errorf("%s: got %v, want %v", text, got, want)
					}
				}
			}
		})
	}
}

func TestValidateArgumentsGuards(t *testing.T) {
	tool := ToolDefinition{InputSchema: json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}},"required":["a"],"additionalProperties":false}`)}
	tool.Limits.MaxInputBytes = 16
	if out, err := ValidateArguments(tool, []byte(`{ "a": "x" }`)); err != nil || string(out) != `{"a":"x"}` {
		t.Fatalf("%s %v", out, err)
	}
	for _, raw := range []string{`{"a":"12345678901"}`, `{"a":1}`, `{`, `null`, "{\"a\":\"\xff\"}"} {
		if _, err := ValidateArguments(tool, []byte(raw)); err != core.ErrInvalid {
			t.Errorf("%q: %v", raw, err)
		}
	}
}
