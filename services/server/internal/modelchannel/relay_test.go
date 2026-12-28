package modelchannel

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	runID     = "11111111-1111-4111-8111-111111111111"
	attemptID = "22222222-2222-4222-8222-222222222222"
	managerID = "manager-1"
	req1      = "33333333-3333-4333-8333-333333333333"
	req2      = "44444444-4444-4444-8444-444444444444"
)

type fakeStore struct {
	f       *fake
	proto   string
	active  bool
	limits  Limits
	policy  Policy
	sources int
}

func (s *fakeStore) Active(_ context.Context, run, attempt, manager string) (Attempt, error) {
	if !s.active || run != runID || attempt != attemptID || manager != managerID {
		return Attempt{}, errors.New("no")
	}
	return Attempt{RunID: run, AttemptID: attempt, ManagerID: manager, SourceID: "s", SourceVersion: 1}, nil
}
func (s *fakeStore) Limits(context.Context, string) (Limits, error) { return s.limits, nil }
func (s *fakeStore) Source(context.Context, string, int) (SourceVersion, error) {
	s.sources++
	return SourceVersion{BaseURL: s.f.srv.URL + "/v1", Protocol: s.proto, Model: "m-1", APIKey: fakeKey}, nil
}
func (s *fakeStore) Policy(context.Context) (Policy, error) { return s.policy, nil }

func newRelay(t *testing.T, proto string) (*Relay, *fakeStore, *fake) {
	f := newFake(t)
	st := &fakeStore{f: f, proto: proto, active: true, policy: f.pol(),
		limits: Limits{AllowedTools: []string{"browser_navigate"}, MaxModelRequests: 2, MaxToolCalls: 1, MaxOutputTokens: 4096}}
	return &Relay{Store: st}, st, f
}

const chatBody = `{"messages":[{"role":"system","content":"s"},{"role":"user","content":"u"}],"stream":false,"store":false,"max_completion_tokens":512,
 "tools":[{"type":"function","function":{"name":"browser_navigate","parameters":{"type":"object"}}}],"parallel_tool_calls":false}`

func TestRelayModelBothProtocols(t *testing.T) {
	for _, p := range protocols {
		t.Run(p, func(t *testing.T) {
			r, st, f := newRelay(t, p)
			out, err := r.Model(context.Background(), managerID, runID, attemptID, req1, json.RawMessage(chatBody))
			if err != nil {
				t.Fatal(err)
			}
			var env struct {
				Choices []struct {
					FinishReason string `json:"finish_reason"`
					Message      struct {
						ToolCalls []ToolCall `json:"tool_calls"`
					} `json:"message"`
				} `json:"choices"`
			}
			if json.Unmarshal(out, &env) != nil || len(env.Choices) != 1 || env.Choices[0].FinishReason != "tool_calls" || env.Choices[0].Message.ToolCalls[0].Function.Name != "browser_navigate" {
				t.Fatalf("envelope: %s", out)
			}
			if strings.Contains(string(out), fakeKey) {
				t.Fatal("key leaked to the Worker")
			}
			// Replay of the same request id is served from cache, not upstream or budget.
			hits := f.hits.Load()
			again, err := r.Model(context.Background(), managerID, runID, attemptID, req1, json.RawMessage(chatBody))
			if err != nil || string(again) != string(out) || f.hits.Load() != hits || st.sources != 1 {
				t.Fatalf("replay err=%v hits=%d", err, f.hits.Load())
			}
		})
	}
}

func TestRelayBudgetAndLimits(t *testing.T) {
	r, _, f := newRelay(t, ProtocolChatCompletions)
	ctx := context.Background()
	for _, id := range []string{req1, req2} {
		if _, err := r.Model(ctx, managerID, runID, attemptID, id, json.RawMessage(chatBody)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Model(ctx, managerID, runID, attemptID, "55555555-5555-4555-8555-555555555555", json.RawMessage(chatBody)); !errors.Is(err, ErrBudget) {
		t.Fatalf("third request: %v", err)
	}
	if f.hits.Load() != 2 {
		t.Fatalf("hits=%d", f.hits.Load())
	}
	big := strings.Replace(chatBody, `"max_completion_tokens":512`, `"max_completion_tokens":9000`, 1)
	r2, _, _ := newRelay(t, ProtocolChatCompletions)
	if _, err := r2.Model(ctx, managerID, runID, attemptID, req1, json.RawMessage(big)); KindOf(err) != KindInvalidRequest {
		t.Fatalf("over output cap: %v", err)
	}
}

func TestRelayRefusesInactiveOrForeignAttempt(t *testing.T) {
	r, st, f := newRelay(t, ProtocolChatCompletions)
	ctx := context.Background()
	if _, err := r.Model(ctx, "other-manager", runID, attemptID, req1, json.RawMessage(chatBody)); !errors.Is(err, ErrNoAttempt) {
		t.Fatalf("foreign manager: %v", err)
	}
	st.active = false // grant revoked, source disabled or attempt ended
	if _, err := r.Model(ctx, managerID, runID, attemptID, req1, json.RawMessage(chatBody)); !errors.Is(err, ErrNoAttempt) {
		t.Fatalf("revoked: %v", err)
	}
	if _, err := r.ToolGrant(ctx, managerID, runID, attemptID, req1, "browser_navigate", argumentDigest([]byte("{}"))); !errors.Is(err, ErrNoAttempt) {
		t.Fatalf("tool after revoke: %v", err)
	}
	if err := r.Check(ctx, managerID, runID, attemptID); !errors.Is(err, ErrNoAttempt) {
		t.Fatal(err)
	}
	if f.hits.Load() != 0 {
		t.Fatal("refused calls must not reach the provider")
	}
}

func TestRelayUpstreamFailureIsClassifiedWithoutBody(t *testing.T) {
	r, _, f := newRelay(t, ProtocolResponses)
	f.mode = "nomodel"
	_, err := r.Model(context.Background(), managerID, runID, attemptID, req1, json.RawMessage(chatBody))
	if KindOf(err) != KindModel || strings.Contains(err.Error(), leak) {
		t.Fatalf("err=%v", err)
	}
}

func TestRelayToolGrant(t *testing.T) {
	r, _, _ := newRelay(t, ProtocolChatCompletions)
	ctx := context.Background()
	d := argumentDigest([]byte(`{"url":"x"}`))
	if out, err := r.ToolGrant(ctx, managerID, runID, attemptID, req1, "browser_navigate", d); err != nil || string(out) != `{"authorized":true}` {
		t.Fatalf("%s %v", out, err)
	}
	// Same call replays without consuming the one-call budget.
	if _, err := r.ToolGrant(ctx, managerID, runID, attemptID, req1, "browser_navigate", d); err != nil {
		t.Fatal(err)
	}
	// Same id with different arguments is refused.
	if _, err := r.ToolGrant(ctx, managerID, runID, attemptID, req1, "browser_navigate", argumentDigest([]byte(`{}`))); KindOf(err) != KindInvalidRequest {
		t.Fatalf("changed digest: %v", err)
	}
	// A second distinct call exceeds the budget.
	if _, err := r.ToolGrant(ctx, managerID, runID, attemptID, req2, "browser_navigate", d); !errors.Is(err, ErrBudget) {
		t.Fatalf("budget: %v", err)
	}
	// Tools outside the task's allowed list are refused.
	if _, err := r.ToolGrant(ctx, managerID, runID, attemptID, "55555555-5555-4555-8555-555555555555", "browser_click", d); KindOf(err) != KindInvalidRequest {
		t.Fatalf("not allowed: %v", err)
	}
	if _, err := r.ToolGrant(ctx, managerID, runID, attemptID, "bad", "browser_navigate", d); KindOf(err) != KindInvalidRequest {
		t.Fatalf("bad id: %v", err)
	}
}

func TestPolicyFromOrigins(t *testing.T) {
	p := PolicyFromOrigins([]string{"https://api.example.com/v1", "http://127.0.0.1:8080/v1", "internal:https://llm.corp.example.com", "http://models.lan:9000"})
	if len(p.ApprovedBaseURLs) != 4 {
		t.Fatalf("%v", p.ApprovedBaseURLs)
	}
	want := map[string]bool{"127.0.0.1:8080": true, "llm.corp.example.com:443": true, "models.lan:9000": true}
	if len(p.InternalHosts) != 3 {
		t.Fatalf("%v", p.InternalHosts)
	}
	for _, h := range p.InternalHosts {
		if !want[h] {
			t.Fatalf("unexpected internal %s", h)
		}
	}
}

// The Worker sends the SHA-256 of the tool arguments with each grant request.
func argumentDigest(arguments []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(arguments))
}
