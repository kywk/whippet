package testcase

import (
	"fmt"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
)

// ModuleCheckpointHash uses the Worker and Manager’s ordered, length-prefixed UTF-8 fields.
func ModuleCheckpointHash(m *Module) string {
	var text strings.Builder
	for _, value := range []string{m.Slug, m.ModuleKind, m.ExportName, m.Signature, m.Inputs, m.Returns, m.Preconditions, m.Postconditions, m.Harness} {
		fmt.Fprintf(&text, "%d:%s", len(value), value)
	}
	return core.ScriptHash(text.String())
}
