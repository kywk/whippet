package modelchannel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

type ProbeKind string

const (
	ProbeModel ProbeKind = "model"
	ProbeTool  ProbeKind = "tool"
)

// ProbeResult is safe to return to a management UI: classification, trace id
// and time only. It never carries an upstream body, URL query or the key.
type ProbeResult struct {
	Kind      ProbeKind `json:"kind"`
	OK        bool      `json:"ok"`
	ErrorKind Kind      `json:"errorKind,omitempty"`
	Protocol  string    `json:"protocol"`
	TraceID   string    `json:"traceId"`
	CheckedAt time.Time `json:"checkedAt"`
	LatencyMS int64     `json:"latencyMs"`
}

const probeTool = "whippet_probe"

// Probe runs one fixed, side-effect free check against cfg. Callers must
// supply the decrypted key; no URL or prompt can be chosen by the caller.
func Probe(ctx context.Context, cfg Config, pol Policy, kind ProbeKind) ProbeResult {
	var id [8]byte
	_, _ = rand.Read(id[:])
	res := ProbeResult{Kind: kind, Protocol: cfg.Protocol, TraceID: hex.EncodeToString(id[:]), CheckedAt: time.Now().UTC()}
	start := time.Now()
	defer func() { res.LatencyMS = time.Since(start).Milliseconds() }()
	if cfg.Timeout <= 0 || cfg.Timeout > 30*time.Second {
		cfg.Timeout = 30 * time.Second
	}
	c, err := New(cfg, pol)
	if err != nil {
		res.ErrorKind = KindOf(err)
		return res
	}
	text := func(s string) *string { return &s }
	var req Request
	switch kind {
	case ProbeModel:
		req = Request{Messages: []Message{{Role: "user", Content: text("Reply with the single word OK.")}}, MaxOutputTokens: 64}
	case ProbeTool:
		req = Request{
			Messages: []Message{{Role: "user", Content: text("Call the " + probeTool + " function with {\"ok\":true}. Do not answer in text.")}},
			Tools: []Tool{{Type: "function", Function: ToolDefinition{Name: probeTool, Description: "Connectivity check.",
				Parameters: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)}}},
			MaxOutputTokens: 256,
		}
	default:
		res.ErrorKind = KindInvalidRequest
		return res
	}
	reply, err := c.Complete(ctx, req)
	if err != nil {
		res.ErrorKind = KindOf(err)
		return res
	}
	switch kind {
	case ProbeModel:
		if reply.Text == "" && len(reply.ToolCalls) == 0 {
			res.ErrorKind = KindInvalidResponse
			return res
		}
	case ProbeTool:
		var args struct {
			OK bool `json:"ok"`
		}
		if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Function.Name != probeTool || json.Unmarshal([]byte(reply.ToolCalls[0].Function.Arguments), &args) != nil || !args.OK {
			res.ErrorKind = KindToolUnsupported
			return res
		}
	}
	res.OK = true
	return res
}
