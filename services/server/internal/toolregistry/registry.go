package toolregistry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/whippet/whippet/services/server/internal/core"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

type ToolLimits struct {
	TimeoutMS      int `json:"timeoutMs"`
	MaxInputBytes  int `json:"maxInputBytes"`
	MaxOutputBytes int `json:"maxOutputBytes"`
}
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Side        string          `json:"side"`
	Effect      string          `json:"effect"`
	Limits      ToolLimits      `json:"limits"`
}
type ToolRegistry struct {
	SchemaVersion int              `json:"schemaVersion"`
	Version       string           `json:"version"`
	Tools         []ToolDefinition `json:"tools"`
	SHA256        string           `json:"-"`
}

func RepositoryFile(parts ...string) string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	return filepath.Join(append([]string{filepath.Dir(file), "../../../.."}, parts...)...)
}
func Load() (*ToolRegistry, error) {
	path := os.Getenv("WHIPPET_TOOL_REGISTRY_PATH")
	if path == "" {
		path = RepositoryFile("contracts", "tools", "registry.json")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("tool registry unavailable")
	}
	return Decode(data)
}
func Decode(data []byte) (*ToolRegistry, error) {
	var r ToolRegistry
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || r.SchemaVersion != 1 || r.Version == "" || len(r.Tools) == 0 {
		return nil, core.ErrInvalid
	}
	seen := map[string]bool{}
	for _, t := range r.Tools {
		if t.Name == "" || seen[t.Name] || (t.Side != "server" && t.Side != "worker") || (t.Effect != "read" && t.Effect != "candidate" && t.Effect != "browser" && t.Effect != "queue") || t.Limits.TimeoutMS < 1 || t.Limits.MaxInputBytes < 1 || t.Limits.MaxOutputBytes < 1 || !json.Valid(t.InputSchema) {
			return nil, core.ErrInvalid
		}
		seen[t.Name] = true
	}
	r.SHA256 = core.ScriptHash(string(data))
	return &r, nil
}
func (r *ToolRegistry) Tool(name string) (ToolDefinition, bool) {
	for _, t := range r.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return ToolDefinition{}, false
}
