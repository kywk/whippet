package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestChatWorkerRequiresSnapshotAndCurrentToolAuthorization(t *testing.T) {
	for _, name := range []string{"delete_note", "read_note"} {
		t.Run(name, func(t *testing.T) {
			grants := 0
			node := testNode(t, func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/tool-grants") {
					grants++
					return respond(403, json.RawMessage(`{"error":{"code":"policy_denied"}}`))
				}
				var body struct {
					Request chatRequest `json:"request"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Request.Tools) != 1 || body.Request.Tools[0].Function.Name != "read_note" {
					t.Errorf("model did not receive only its permitted tools: %v", err)
				}
				return respond(200, map[string]any{"choices": []any{map[string]any{
					"finish_reason": "tool_calls", "message": map[string]any{
						"role": "assistant", "tool_calls": []any{map[string]any{
							"type": "function", "id": "the-call", "function": map[string]string{"name": name, "arguments": `{"id":"note"}`},
						}},
					},
				}}})
			})
			worker, err := NewChatWorker(node, []ToolDefinition{
				{ID: "notes.read", Name: "read_note", Parameters: json.RawMessage(`{"type":"object"}`)},
				{ID: "notes.delete", Name: "delete_note", Parameters: json.RawMessage(`{"type":"object"}`)},
			}, func(context.Context, ToolGrant, json.RawMessage) (json.RawMessage, error) {
				t.Error("executed a tool without an authorized grant")
				return nil, nil
			}, func(context.Context, Assignment, string) (string, error) {
				t.Error("stored a result from a denied task")
				return "", nil
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = worker(context.Background(), Assignment{
				Lease: Lease{AttemptID: "attempt", LeaseVersion: 2}, Input: json.RawMessage(`{"task":"read"}`),
				Tools: []string{"notes.read"}, ModelID: "model", ModelRequests: 2,
			})
			if err == nil || name == "read_note" && (grants != 1 || !hasCode(err, "policy_denied")) || name != "read_note" && grants != 0 {
				t.Fatalf("unexpected authorization outcome: %d grants, error %v", grants, err)
			}
		})
	}
}
