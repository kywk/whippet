package modelchannel

import (
	"encoding/json"
)

type wire = map[string]any

func chatRequest(model string, r Request) wire {
	out := wire{"model": model, "messages": r.Messages, "stream": false, "max_completion_tokens": r.MaxOutputTokens}
	if len(r.Tools) > 0 {
		out["tools"] = r.Tools
		out["parallel_tool_calls"] = false
	}
	if r.ReasoningEffort != "" {
		out["reasoning_effort"] = r.ReasoningEffort
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// responsesRequest maps the canonical chat transcript onto the Responses API:
// system text becomes instructions, tool calls and results become items.
func responsesRequest(model string, r Request) wire {
	var instructions string
	var input []wire
	for _, m := range r.Messages {
		switch m.Role {
		case "system", "developer":
			if instructions != "" {
				instructions += "\n"
			}
			instructions += deref(m.Content)
		case "user":
			input = append(input, wire{"type": "message", "role": "user", "content": deref(m.Content)})
		case "assistant":
			if m.Content != nil && *m.Content != "" {
				input = append(input, wire{"type": "message", "role": "assistant", "content": *m.Content})
			}
			for _, c := range m.ToolCalls {
				input = append(input, wire{"type": "function_call", "call_id": c.ID, "name": c.Function.Name, "arguments": c.Function.Arguments})
			}
		case "tool":
			input = append(input, wire{"type": "function_call_output", "call_id": m.ToolCallID, "output": deref(m.Content)})
		}
	}
	out := wire{"model": model, "input": input, "store": false, "stream": false, "max_output_tokens": r.MaxOutputTokens}
	if instructions != "" {
		out["instructions"] = instructions
	}
	if len(r.Tools) > 0 {
		tools := make([]wire, 0, len(r.Tools))
		for _, t := range r.Tools {
			def := wire{"type": "function", "name": t.Function.Name}
			if t.Function.Description != "" {
				def["description"] = t.Function.Description
			}
			if len(t.Function.Parameters) > 0 {
				def["parameters"] = t.Function.Parameters
			}
			tools = append(tools, def)
		}
		out["tools"] = tools
		out["parallel_tool_calls"] = false
	}
	if r.ReasoningEffort != "" {
		out["reasoning"] = wire{"effort": r.ReasoningEffort}
	}
	return out
}

func parseChat(raw []byte) (Reply, error) {
	var v struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   *string    `json:"content"`
				ToolCalls []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage Usage `json:"usage"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Choices) != 1 || v.ID == "" {
		return Reply{}, &Error{Kind: KindProtocol}
	}
	c := v.Choices[0]
	return Reply{ID: v.ID, Model: v.Model, Text: deref(c.Message.Content), ToolCalls: c.Message.ToolCalls, FinishReason: c.FinishReason, Usage: v.Usage}, nil
}

func parseResponses(raw []byte) (Reply, error) {
	var v struct {
		ID                string `json:"id"`
		Model             string `json:"model"`
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &v) != nil || v.ID == "" || v.Output == nil && v.Status != "incomplete" {
		return Reply{}, &Error{Kind: KindProtocol}
	}
	r := Reply{ID: v.ID, Model: v.Model, FinishReason: "stop",
		Usage: Usage{PromptTokens: v.Usage.InputTokens, CompletionTokens: v.Usage.OutputTokens, TotalTokens: v.Usage.TotalTokens}}
	for _, o := range v.Output {
		switch o.Type {
		case "message":
			for _, p := range o.Content {
				if p.Type == "output_text" {
					r.Text += p.Text
				}
			}
		case "function_call":
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: o.CallID, Type: "function", Function: ToolFunction{Name: o.Name, Arguments: o.Arguments}})
		}
	}
	switch {
	case v.Status == "incomplete":
		r.FinishReason = "length"
		if v.IncompleteDetails != nil && v.IncompleteDetails.Reason == "content_filter" {
			r.FinishReason = "content_filter"
		}
	case v.Status != "completed" && v.Status != "":
		return Reply{}, &Error{Kind: KindInvalidResponse}
	case len(r.ToolCalls) > 0:
		r.FinishReason = "tool_calls"
	}
	return r, nil
}

// ChatEnvelope renders a Reply as a Chat Completions body. The Worker relay
// already converts this shape to its internal Responses envelope.
func (r Reply) ChatEnvelope() wire {
	msg := wire{"role": "assistant", "content": nil}
	if r.Text != "" {
		msg["content"] = r.Text
	}
	if len(r.ToolCalls) > 0 {
		msg["tool_calls"] = r.ToolCalls
	}
	return wire{
		"id": r.ID, "object": "chat.completion", "model": r.Model,
		"choices": []wire{{"index": 0, "message": msg, "finish_reason": r.FinishReason}},
		"usage":   r.Usage,
	}
}
