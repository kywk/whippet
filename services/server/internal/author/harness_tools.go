package author

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

const MaxHarnessFrameBytes = 14 << 20

type HarnessToolRequest struct {
	CallID    string          `json:"callId"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func DecodeHarnessRequest(data []byte, registry *toolregistry.ToolRegistry) (HarnessToolRequest, toolregistry.ToolDefinition, error) {
	var request HarnessToolRequest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if len(data) > MaxHarnessFrameBytes || dec.Decode(&request) != nil || dec.Decode(new(any)) != io.EOF || !core.ValidID(request.CallID) {
		return request, toolregistry.ToolDefinition{}, core.ErrInvalid
	}
	if request.Name == "read_conversation_history" && len(data) > 64<<10 {
		return request, toolregistry.ToolDefinition{}, core.ErrInvalid
	}
	tool, ok := registry.Tool(request.Name)
	if !ok || tool.Side != "server" || (request.Name != "read_conversation_history" && !PlatformServerTool(request.Name)) {
		return request, tool, ErrHistoryUnavailable
	}
	canonical, err := toolregistry.ValidateArguments(tool, request.Arguments)
	if err != nil {
		return request, tool, core.ErrInvalid
	}
	if request.Name == "read_conversation_history" {
		if _, err := HarnessCursor(request.Arguments); err != nil {
			return request, tool, err
		}
	}
	request.Arguments = canonical
	return request, tool, nil
}
func HarnessCursor(args []byte) (*string, error) {
	var body struct {
		Cursor json.RawMessage `json:"cursor"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	var cursor *string
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || len(body.Cursor) == 0 || json.Unmarshal(body.Cursor, &cursor) != nil {
		return nil, core.ErrInvalid
	}
	if _, _, err := historyCursor(cursor, 9223372036854775807); err != nil {
		return nil, err
	}
	return cursor, nil
}
func (p *Service[R]) HarnessHistory(ctx context.Context, manager, run, attempt string, request HarnessToolRequest, registry *toolregistry.ToolRegistry) (HistoryPage, error) {
	if !core.ValidID(request.CallID) || request.Name != "read_conversation_history" {
		return HistoryPage{}, core.ErrInvalid
	}
	cursor, err := HarnessCursor(request.Arguments)
	if err != nil {
		return HistoryPage{}, err
	}
	return p.ConversationHistory(ctx, manager, run, attempt, cursor, request, registry)
}
