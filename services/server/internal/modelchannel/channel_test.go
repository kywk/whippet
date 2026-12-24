package modelchannel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fakeKey = "sk-fake-key"
const leak = "UPSTREAM-SECRET-BODY"

// fake is a minimal OpenAI-compatible server for both protocols.
type fake struct {
	t        *testing.T
	srv      *httptest.Server
	requests []map[string]any
	mode     string
	hits     atomic.Int32
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) pol() Policy {
	hp := strings.TrimPrefix(f.srv.URL, "http://")
	return Policy{ApprovedBaseURLs: []string{f.srv.URL + "/v1"}, InternalHosts: []string{"http://" + hp}}
}

func (f *fake) cfg(protocol string) Config {
	return Config{BaseURL: f.srv.URL + "/v1", Protocol: protocol, Model: "m-1", APIKey: fakeKey, Timeout: 2 * time.Second}
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	f.hits.Add(1)
	body, _ := io.ReadAll(r.Body)
	if r.Header.Get("Authorization") != "Bearer "+fakeKey {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"`+leak+`"}}`)
		return
	}
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	f.requests = append(f.requests, req)
	switch f.mode {
	case "redirect":
		http.Redirect(w, r, "/v1/elsewhere", http.StatusFound)
		return
	case "slow":
		time.Sleep(600 * time.Millisecond)
	case "nomodel":
		w.WriteHeader(404)
		io.WriteString(w, `{"error":{"code":"model_not_found","message":"The model m-1 does not exist `+leak+`"}}`)
		return
	case "notools":
		if req["tools"] != nil {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"tools are not supported `+leak+`"}}`)
			return
		}
	case "textonly":
		delete(req, "tools")
	case "rogue":
	case "wrongpath":
		w.WriteHeader(404)
		io.WriteString(w, `404 page not found`)
		return
	}
	switch {
	case r.Method == "GET" && r.URL.Path == "/v1/models" && len(body) == 0:
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"m-1"}]}`)
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		f.chat(w, req)
	case strings.HasSuffix(r.URL.Path, "/responses"):
		f.responses(w, req)
	default:
		w.WriteHeader(404)
	}
}

// wantsTool reports the tool to call: only on the first turn (no tool output yet).
func wantsTool(req map[string]any, hasResult bool) string {
	tools, _ := req["tools"].([]any)
	if len(tools) == 0 || hasResult {
		return ""
	}
	t := tools[0].(map[string]any)
	if fn, ok := t["function"].(map[string]any); ok {
		return fn["name"].(string)
	}
	return t["name"].(string)
}

func (f *fake) chat(w http.ResponseWriter, req map[string]any) {
	hasResult := false
	for _, m := range req["messages"].([]any) {
		if m.(map[string]any)["role"] == "tool" {
			hasResult = true
		}
	}
	msg := map[string]any{"role": "assistant", "content": "OK"}
	finish := "stop"
	if name := wantsTool(req, hasResult); name != "" {
		if f.mode == "rogue" {
			name = "not_declared"
		}
		msg = map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": name, "arguments": `{"ok":true}`}}}}
		finish = "tool_calls"
	}
	json.NewEncoder(w).Encode(map[string]any{"id": "c-1", "model": "m-1", "choices": []any{map[string]any{"message": msg, "finish_reason": finish}},
		"usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 2, "total_tokens": 7}})
}

func (f *fake) responses(w http.ResponseWriter, req map[string]any) {
	hasResult := false
	for _, i := range req["input"].([]any) {
		if i.(map[string]any)["type"] == "function_call_output" {
			hasResult = true
		}
	}
	out := []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": "OK"}}}}
	if name := wantsTool(req, hasResult); name != "" {
		if f.mode == "rogue" {
			name = "not_declared"
		}
		out = []any{map[string]any{"type": "function_call", "call_id": "call_1", "name": name, "arguments": `{"ok":true}`}}
	}
	json.NewEncoder(w).Encode(map[string]any{"id": "r-1", "model": "m-1", "status": "completed", "output": out,
		"usage": map[string]any{"input_tokens": 5, "output_tokens": 2, "total_tokens": 7}})
}

var protocols = []string{ProtocolChatCompletions, ProtocolResponses}

func TestProbeModelAndToolBothProtocols(t *testing.T) {
	for _, p := range protocols {
		t.Run(p, func(t *testing.T) {
			f := newFake(t)
			for _, k := range []ProbeKind{ProbeModel, ProbeTool} {
				res := Probe(context.Background(), f.cfg(p), f.pol(), k)
				if !res.OK || res.TraceID == "" || res.CheckedAt.IsZero() || res.Protocol != p {
					t.Fatalf("%s %s: %+v", p, k, res)
				}
			}
			if f.hits.Load() != 2 || f.requests[0] != nil || f.requests[1]["tools"] == nil {
				t.Fatalf("hits=%d", f.hits.Load())
			}
		})
	}
}

func TestProbeErrorClassification(t *testing.T) {
	cases := []struct {
		name, mode string
		kind       ProbeKind
		mutate     func(*Config)
		want       Kind
	}{
		{"unlisted", "", ProbeModel, func(c *Config) { c.Model = "m-2" }, KindModel},
		{"credential", "", ProbeModel, func(c *Config) { c.APIKey = "wrong" }, KindCredential},
		{"model", "nomodel", ProbeModel, nil, KindModel},
		{"tool 400", "notools", ProbeTool, nil, KindToolUnsupported},
		{"tool ignored", "textonly", ProbeTool, nil, KindToolUnsupported},
		{"timeout", "slow", ProbeModel, func(c *Config) { c.Timeout = 150 * time.Millisecond }, KindTimeout},
		{"redirect", "redirect", ProbeModel, nil, KindEndpointNotApproved},
		{"wrong path", "wrongpath", ProbeModel, nil, KindProtocol},
		{"undeclared tool", "rogue", ProbeTool, nil, KindInvalidResponse},
	}
	for _, p := range protocols {
		for _, tc := range cases {
			t.Run(p+"/"+tc.name, func(t *testing.T) {
				f := newFake(t)
				f.mode = tc.mode
				cfg := f.cfg(p)
				if tc.mutate != nil {
					tc.mutate(&cfg)
				}
				res := Probe(context.Background(), cfg, f.pol(), tc.kind)
				if res.OK || res.ErrorKind != tc.want || f.hits.Load() != 1 {
					t.Fatalf("want %s, got %+v", tc.want, res)
				}
				raw, _ := json.Marshal(res)
				if strings.Contains(string(raw), leak) || strings.Contains(string(raw), fakeKey) {
					t.Fatalf("result leaks upstream data: %s", raw)
				}
			})
		}
	}
}

func TestRedirectIsNeverFollowed(t *testing.T) {
	f := newFake(t)
	f.mode = "redirect"
	_, err := mustClient(t, f.cfg(ProtocolChatCompletions), f.pol()).Complete(context.Background(), simpleRequest())
	if KindOf(err) != KindRedirect || f.hits.Load() != 1 {
		t.Fatalf("err=%v hits=%d", err, f.hits.Load())
	}
}

func mustClient(t *testing.T, c Config, p Policy) *Client {
	cl, err := New(c, p)
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func simpleRequest() Request {
	s := "hello"
	return Request{Messages: []Message{{Role: "system", Content: &s}, {Role: "user", Content: &s}}, MaxOutputTokens: 100}
}

func TestToolLoopBothProtocols(t *testing.T) {
	for _, p := range protocols {
		t.Run(p, func(t *testing.T) {
			f := newFake(t)
			c := mustClient(t, f.cfg(p), f.pol())
			tools := []Tool{{Type: "function", Function: ToolDefinition{Name: "browser_navigate", Parameters: json.RawMessage(`{"type":"object"}`)}}}
			req := simpleRequest()
			req.Tools = tools
			first, err := c.Complete(context.Background(), req)
			if err != nil || first.FinishReason != "tool_calls" || len(first.ToolCalls) != 1 || first.ToolCalls[0].Function.Name != "browser_navigate" || first.Usage.TotalTokens != 7 {
				t.Fatalf("first: %+v %v", first, err)
			}
			empty := ""
			req.Messages = append(req.Messages,
				Message{Role: "assistant", Content: &empty, ToolCalls: first.ToolCalls},
				Message{Role: "tool", ToolCallID: "call_1", Content: &empty})
			second, err := c.Complete(context.Background(), req)
			if err != nil || second.FinishReason != "stop" || second.Text != "OK" {
				t.Fatalf("second: %+v %v", second, err)
			}
			last := f.requests[len(f.requests)-1]
			if last["model"] != "m-1" || last["stream"] != false {
				t.Fatalf("upstream request: %v", last)
			}
			if p == ProtocolResponses {
				if last["instructions"] != "hello" || last["max_output_tokens"] == nil {
					t.Fatalf("responses request: %v", last)
				}
				kinds := []string{}
				for _, i := range last["input"].([]any) {
					kinds = append(kinds, i.(map[string]any)["type"].(string))
				}
				if strings.Join(kinds, ",") != "message,function_call,function_call_output" {
					t.Fatalf("input items: %v", kinds)
				}
			} else if last["max_completion_tokens"] == nil || last["messages"] == nil {
				t.Fatalf("chat request: %v", last)
			}
		})
	}
}

func TestEndpointApproval(t *testing.T) {
	f := newFake(t)
	hp := strings.TrimPrefix(f.srv.URL, "http://")
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	good := Policy{ApprovedBaseURLs: []string{f.srv.URL + "/v1"}, InternalHosts: []string{hp}}
	for _, tc := range []struct {
		name, base string
		pol        Policy
		ok         bool
	}{
		{"exact", f.srv.URL + "/v1", good, true},
		{"deeper prefix", f.srv.URL + "/v1/team", good, true},
		{"sibling prefix", f.srv.URL + "/v10", good, false},
		{"outside prefix", f.srv.URL + "/other", good, false},
		{"traversal", f.srv.URL + "/v1/../x", good, false},
		{"other port", other.URL + "/v1", good, false},
		{"userinfo", strings.Replace(f.srv.URL, "http://", "http://u:p@", 1) + "/v1", good, false},
		{"query", f.srv.URL + "/v1?x=1", good, false},
		{"scheme downgrade", "https://" + hp + "/v1", good, false},
		{"empty approval", f.srv.URL + "/v1", Policy{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(Config{BaseURL: tc.base, Protocol: ProtocolChatCompletions, Model: "m", APIKey: "k"}, tc.pol)
			if (err == nil) != tc.ok {
				t.Fatalf("ok=%v err=%v", tc.ok, err)
			}
			if !tc.ok && KindOf(err) != KindEndpointNotApproved {
				t.Fatalf("kind=%s", KindOf(err))
			}
		})
	}
	if f.hits.Load() != 0 {
		t.Fatal("approval must not touch the network")
	}
}

type fixedResolver map[string]string

func (r fixedResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(r[host])}, nil
}

func TestInternalAddressNeedsExplicitListing(t *testing.T) {
	f := newFake(t)
	hp := strings.TrimPrefix(f.srv.URL, "http://")
	// Loopback literal approved as a base URL but not listed internal: refused.
	pol := Policy{ApprovedBaseURLs: []string{f.srv.URL + "/v1"}}
	if r := Probe(context.Background(), f.cfg(ProtocolResponses), pol, ProbeModel); r.ErrorKind != KindEndpointNotApproved || f.hits.Load() != 0 {
		t.Fatal(r)
	}
	_, err := mustClient(t, f.cfg(ProtocolChatCompletions), pol).Complete(context.Background(), simpleRequest())
	if KindOf(err) != KindEndpointNotApproved || f.hits.Load() != 0 {
		t.Fatalf("err=%v hits=%d", err, f.hits.Load())
	}
	// A public-looking name that resolves to a private address is refused at
	// resolution time, before any connection.
	pol = Policy{ApprovedBaseURLs: []string{"https://models.example.test/v1"}, Resolver: fixedResolver{"models.example.test": "10.1.2.3"}}
	c := mustClient(t, Config{BaseURL: "https://models.example.test/v1", Protocol: ProtocolChatCompletions, Model: "m", APIKey: "k", Timeout: time.Second}, pol)
	if _, err = c.Complete(context.Background(), simpleRequest()); KindOf(err) != KindEndpointNotApproved {
		t.Fatalf("rebinding err=%v", err)
	}
	// Explicit listing allows the same loopback address.
	pol.ApprovedBaseURLs, pol.InternalHosts = []string{f.srv.URL + "/v1"}, []string{hp}
	if _, err = mustClient(t, f.cfg(ProtocolChatCompletions), pol).Complete(context.Background(), simpleRequest()); err != nil {
		t.Fatal(err)
	}
}

func TestRequestValidation(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, f.cfg(ProtocolChatCompletions), f.pol())
	bad := simpleRequest()
	bad.MaxOutputTokens = 0
	if _, err := c.Complete(context.Background(), bad); KindOf(err) != KindInvalidRequest {
		t.Fatal(err)
	}
	if _, err := New(Config{BaseURL: f.srv.URL + "/v1", Protocol: "completions", Model: "m", APIKey: "k"}, f.pol()); KindOf(err) != KindProtocol {
		t.Fatal(err)
	}
	if f.hits.Load() != 0 {
		t.Fatal("invalid requests must not reach upstream")
	}
}
