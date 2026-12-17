package modelchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	ProtocolResponses       = "responses"
	ProtocolChatCompletions = "chat_completions"

	maxUpstreamBody = 4 << 20
	// MaxReplyBytes keeps a reply inside the Manager/Worker frame limit.
	MaxReplyBytes  = 900 << 10
	defaultTimeout = 70 * time.Second
)

// Config is one approved source version plus its decrypted key.
type Config struct {
	BaseURL  string
	Protocol string
	Model    string
	APIKey   string // never logged or returned
	Timeout  time.Duration
}

// Client calls one approved endpoint. Create one per request or per attempt.
type Client struct {
	cfg Config
	pol Policy
	ep  endpoint
}

func New(cfg Config, pol Policy) (*Client, error) {
	if cfg.Protocol != ProtocolResponses && cfg.Protocol != ProtocolChatCompletions {
		return nil, &Error{Kind: KindProtocol}
	}
	if cfg.Model == "" || len(cfg.Model) > 256 || cfg.APIKey == "" {
		return nil, &Error{Kind: KindInvalidRequest}
	}
	ep, err := pol.Approve(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	return &Client{cfg: cfg, pol: pol, ep: ep}, nil
}

// Message and ToolCall use Chat Completions shapes: this is the one canonical
// transcript the Worker relay speaks, whichever protocol the source uses.
type Message struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Tool struct {
	Type     string         `json:"type"`
	Function ToolDefinition `json:"function"`
}

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type Request struct {
	Messages        []Message `json:"messages"`
	Tools           []Tool    `json:"tools,omitempty"`
	MaxOutputTokens int       `json:"max_completion_tokens"`
	ReasoningEffort string    `json:"reasoning_effort,omitempty"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type Reply struct {
	ID           string
	Model        string
	Text         string
	ToolCalls    []ToolCall
	FinishReason string // stop | tool_calls | length | content_filter
	Usage        Usage
}

func (r Request) validate() error {
	if len(r.Messages) == 0 || len(r.Messages) > 4096 || r.MaxOutputTokens < 1 || r.MaxOutputTokens > 65536 {
		return &Error{Kind: KindInvalidRequest}
	}
	names := map[string]bool{}
	for _, t := range r.Tools {
		if t.Type != "function" || t.Function.Name == "" || names[t.Function.Name] {
			return &Error{Kind: KindInvalidRequest}
		}
		names[t.Function.Name] = true
	}
	return nil
}

// Complete sends one turn and returns the inspected reply.
func (c *Client) Complete(ctx context.Context, req Request) (Reply, error) {
	if err := req.validate(); err != nil {
		return Reply{}, err
	}
	var path string
	var body []byte
	var err error
	switch c.cfg.Protocol {
	case ProtocolResponses:
		path = "/responses"
		body, err = json.Marshal(responsesRequest(c.cfg.Model, req))
	default:
		path = "/chat/completions"
		body, err = json.Marshal(chatRequest(c.cfg.Model, req))
	}
	if err != nil {
		return Reply{}, &Error{Kind: KindInvalidRequest}
	}
	raw, err := c.post(ctx, path, body, len(req.Tools) > 0)
	if err != nil {
		return Reply{}, err
	}
	var reply Reply
	if c.cfg.Protocol == ProtocolResponses {
		reply, err = parseResponses(raw)
	} else {
		reply, err = parseChat(raw)
	}
	if err != nil {
		return Reply{}, err
	}
	return inspect(reply, req)
}

func (c *Client) post(ctx context.Context, path string, body []byte, withTools bool) ([]byte, error) {
	if err := c.pol.resolveCheck(ctx, c.ep); err != nil {
		return nil, err
	}
	target := c.ep.URL.String() + path
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, &Error{Kind: KindEndpointNotApproved}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	hr.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	res, err := c.pol.httpClient(c.ep, c.cfg.Timeout).Do(hr)
	if err != nil {
		var e *Error
		switch {
		case errors.As(err, &e):
			return nil, e
		case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
			return nil, &Error{Kind: KindTimeout}
		case errors.Is(err, context.Canceled):
			return nil, &Error{Kind: KindUnavailable}
		}
		return nil, &Error{Kind: KindUnavailable}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxUpstreamBody+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return nil, &Error{Kind: KindTimeout}
		}
		return nil, &Error{Kind: KindUnavailable}
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return nil, &Error{Kind: KindRedirect, Status: res.StatusCode}
	}
	if res.StatusCode != http.StatusOK {
		return nil, classifyStatus(res.StatusCode, raw, withTools)
	}
	if len(raw) > maxUpstreamBody {
		return nil, &Error{Kind: KindInvalidResponse}
	}
	return raw, nil
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

// classifyStatus inspects the upstream error body only to pick a Kind.
func classifyStatus(status int, raw []byte, withTools bool) error {
	text := strings.ToLower(string(raw[:min(len(raw), 8192)]))
	var parsed struct {
		Error struct {
			Code, Type, Message, Param any
		} `json:"error"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		text = strings.ToLower(strings.Join([]string{str(parsed.Error.Code), str(parsed.Error.Type), str(parsed.Error.Message), str(parsed.Error.Param)}, " "))
	}
	kind := KindUnavailable
	switch {
	case status == 401 || status == 403:
		kind = KindCredential
	case status == 408 || status == 504:
		kind = KindTimeout
	case status == 429:
		kind = KindRateLimited
	case status >= 500:
		kind = KindUnavailable
	case status == 404 || status == 400 || status == 422:
		switch {
		case strings.Contains(text, "model") && (status == 404 || strings.Contains(text, "not found") || strings.Contains(text, "does not exist") || strings.Contains(text, "invalid model") || strings.Contains(text, "unknown model") || strings.Contains(text, "model_not_found")):
			kind = KindModel
		case withTools && (strings.Contains(text, "tool") || strings.Contains(text, "function")):
			kind = KindToolUnsupported
		default:
			kind = KindProtocol
		}
	default:
		kind = KindProtocol
	}
	return &Error{Kind: kind, Status: status}
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// inspect rejects replies that break the request contract.
func inspect(r Reply, req Request) (Reply, error) {
	allowed := map[string]bool{}
	for _, t := range req.Tools {
		allowed[t.Function.Name] = true
	}
	size := len(r.Text)
	seen := map[string]bool{}
	for i := range r.ToolCalls {
		call := &r.ToolCalls[i]
		if call.ID == "" || seen[call.ID] || call.Type != "function" || !allowed[call.Function.Name] || !json.Valid([]byte(call.Function.Arguments)) {
			return Reply{}, &Error{Kind: KindInvalidResponse}
		}
		seen[call.ID] = true
		size += len(call.Function.Arguments) + len(call.Function.Name) + len(call.ID)
	}
	if size > MaxReplyBytes {
		return Reply{}, &Error{Kind: KindInvalidResponse}
	}
	switch r.FinishReason {
	case "stop", "tool_calls", "length", "content_filter":
	default:
		return Reply{}, &Error{Kind: KindInvalidResponse}
	}
	if r.FinishReason == "length" || r.FinishReason == "content_filter" {
		r.ToolCalls = nil // never hand a truncated tool call to the Worker
	}
	if r.Usage.PromptTokens < 0 || r.Usage.CompletionTokens < 0 {
		r.Usage = Usage{}
	}
	return r, nil
}
