package modelchannel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kywk/rudy"
	"github.com/kywk/rudy/model"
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
func Probe(ctx context.Context, cfg Config, pol Policy, kind ProbeKind) (res ProbeResult) {
	var id [8]byte
	_, _ = rand.Read(id[:])
	res = ProbeResult{Kind: kind, Protocol: cfg.Protocol, TraceID: hex.EncodeToString(id[:]), CheckedAt: time.Now().UTC()}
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
		res.ErrorKind = c.discoverModel(ctx)
		res.OK = res.ErrorKind == ""
		return res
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
	var args struct {
		OK bool `json:"ok"`
	}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Function.Name != probeTool || json.Unmarshal([]byte(reply.ToolCalls[0].Function.Arguments), &args) != nil || !args.OK {
		res.ErrorKind = KindToolUnsupported
		return res
	}
	res.OK = true
	return res
}

// Discovery checks visibility only. Never infer or fall back on a missing list.
func (c *Client) discoverModel(ctx context.Context) Kind {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	if err := c.pol.resolveCheck(ctx, c.ep); err != nil {
		return KindOf(err)
	}
	endpoint := c.ep.URL.String()
	network := rudy.NetworkPolicy{MaxResponseBytes: maxUpstreamBody}
	if c.ep.Internal {
		if c.ep.URL.Scheme == "http" {
			network.PrivateHTTPEndpoints = []string{endpoint}
		} else {
			network.Allowlist = []string{c.ep.URL.Hostname()}
		}
	}
	name := strings.TrimSpace(c.cfg.Model)
	if name == "" {
		return KindModel
	}
	retries := 0
	client, err := model.New(rudy.Source{
		ID: "whippet-model-probe", Version: "1", Kind: rudy.SourceModel, Protocol: rudy.Protocol(c.cfg.Protocol),
		Endpoint: endpoint, Model: name, Network: network, MaxReadRetries: &retries,
		CredentialRef: "provider", Runtime: rudy.Runtime{Credentials: rudy.MemoryResolver{"provider": c.cfg.APIKey}},
	})
	if err != nil {
		return discoveryFailure(err)
	}
	models, err := client.Discover(ctx)
	if err != nil {
		return discoveryFailure(err)
	}
	for _, item := range models {
		if item.ID == name {
			return ""
		}
	}
	return KindModel
}

func discoveryFailure(err error) Kind {
	var detail *rudy.Error
	if errors.As(err, &detail) {
		if detail.SourceCode == "model_not_found" {
			return KindModel
		}
	}
	switch {
	case errors.Is(err, rudy.AuthenticationFailed), errors.Is(err, rudy.PermissionDenied):
		return KindCredential
	case errors.Is(err, rudy.EndpointDenied), errors.Is(err, rudy.InvalidConfig):
		return KindEndpointNotApproved
	case errors.Is(err, rudy.Timeout), errors.Is(err, context.DeadlineExceeded):
		return KindTimeout
	case errors.Is(err, rudy.RateLimited), errors.Is(err, rudy.QuotaExceeded):
		return KindRateLimited
	case errors.Is(err, rudy.InvalidResponse):
		return KindInvalidResponse
	case errors.Is(err, rudy.UnsupportedCapability), errors.Is(err, rudy.InvalidRequest):
		return KindProtocol
	default:
		return KindUnavailable
	}
}
