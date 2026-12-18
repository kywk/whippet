package corgi

import (
	"errors"
	"fmt"
	"testing"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
)

func TestTaskStateVocabulariesStayApart(t *testing.T) {
	for state, want := range map[string]Phase{"cancelling": PhaseAccepted, "working": PhaseAccepted, "completed": PhaseCompleted, "failed": PhaseFailed, "canceled": PhaseCancelled, "rejected": PhaseRejected, "input_required": PhaseInputRequired} {
		native, a2a, got := taskPhase(state)
		if got != want || native != state || a2a != "" {
			t.Errorf("native %s → %s/%s/%s", state, native, a2a, got)
		}
	}
	for state, want := range map[corgisdk.TaskState]Phase{corgisdk.TaskStateWorking: PhaseAccepted, corgisdk.TaskStateCompleted: PhaseCompleted, corgisdk.TaskStateCanceled: PhaseCancelled, corgisdk.TaskStateAuthRequired: PhaseAuthRequired} {
		native, a2a, got := taskPhase(string(state))
		if got != want || a2a != string(state) || native != "" {
			t.Errorf("a2a %s → %s/%s/%s", state, native, a2a, got)
		}
	}
	// Neither converter accepts the other's names; an unknown state is never a success.
	if _, ok := NativePhase("TASK_STATE_COMPLETED"); ok {
		t.Error("native converter accepted an A2A state")
	}
	if _, ok := A2APhase("completed"); ok {
		t.Error("A2A converter accepted a native state")
	}
	if _, _, p := taskPhase("mystery"); p.Terminal() {
		t.Error("unknown state became terminal")
	}
}

func TestClassifySend(t *testing.T) {
	api := func(status int, code string, retry time.Duration) error {
		return errors.Join(&corgisdk.SDKError{Code: code, HTTPStatus: status, TraceID: "trace_x"}, &corgisdk.APIError{StatusCode: status, Code: code, RetryAfter: retry})
	}
	cases := []struct {
		name     string
		err      error
		kind     string
		reason   string
		trace    string
		resend   bool
		retryFor time.Duration
	}{
		{"budget", api(409, "task_budget_exhausted", 0), sendRejected, ReasonBudget, "trace_x", false, 0},
		{"price", api(403, "task_price_unavailable", 0), sendRejected, ReasonPrice, "trace_x", false, 0},
		{"rate limit", api(429, "rate_limited", 3*time.Second), sendRetry, "rate_limited", "trace_x", true, 3 * time.Second},
		{"server error", api(503, "transport_error", 0), sendUnknown, "unknown_result", "trace_x", false, 0},
		{"transport", &corgisdk.SDKError{Code: "transport_error"}, sendUnknown, "unknown_result", "", false, 0},
		{"plain network error", fmt.Errorf("connection reset"), sendUnknown, "unknown_result", "", false, 0},
		{"binding moved before sending", &corgisdk.SDKError{Code: "version_conflict"}, sendNotSent, ReasonBindingChanged, "", false, 0},
		{"unassigned before sending", &corgisdk.SDKError{Code: "unassigned"}, sendNotSent, ReasonUnavailable, "", false, 0},
		{"action denied", api(403, "task_action_denied", 0), sendRejected, "task_action_denied", "trace_x", false, 0},
		{"other 4xx", api(403, "permission_denied", 0), sendRejected, ReasonRejected, "trace_x", false, 0},
		{"conflict", api(409, "revision_conflict", 0), sendRejected, ReasonRejected, "trace_x", false, 0},
	}
	for _, c := range cases {
		f := classifySend(c.err)
		if f.Kind != c.kind || f.Reason != c.reason || f.TraceID != c.trace || f.RetryAfter != c.retryFor {
			t.Errorf("%s: %+v", c.name, f)
		}
		if resend := f.Kind == sendRetry; resend != c.resend {
			t.Errorf("%s: resend=%v", c.name, resend)
		}
	}
}

func TestCandidateOf(t *testing.T) {
	ok := map[string]any{"candidate": map[string]any{"a": 1}}
	if raw, err := candidateOf("qa-author", ok); err != nil || string(raw) != `{"a":1}` {
		t.Fatalf("%s %v", raw, err)
	}
	if raw, err := candidateOf("workspace-setup", map[string]any{"proposal": map[string]any{"b": 2}}); err != nil || string(raw) != `{"b":2}` {
		t.Fatalf("%s %v", raw, err)
	}
	for name, out := range map[string]any{"nil": nil, "string": "text", "wrong role": map[string]any{"proposal": map[string]any{}}, "none": map[string]any{"x": 1}, "both": map[string]any{"candidate": map[string]any{}, "proposal": map[string]any{}}, "not object": map[string]any{"candidate": "x"}} {
		if _, err := candidateOf("qa-author", out); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestBlockedPaths(t *testing.T) {
	for _, err := range []error{RefuseCredentials(), RefuseEvidence()} {
		if b, ok := IsBlocked(err); !ok || b.Gap != GapG4 || b.Reason == "" {
			t.Errorf("%v", err)
		}
	}
	if _, ok := IsBlocked(errors.New("other")); ok {
		t.Error("plain error reported as blocked")
	}
}

func TestRefusalReason(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		prefix string
		ok     bool
	}{
		"unavailable":  {&UnavailableError{Reason: "SUSPENDED"}, ReasonUnavailable + ":SUSPENDED", true},
		"inaccessible": {&corgisdk.SDKError{Category: "AuthorizationError", Code: "project_inaccessible"}, ReasonNoAccess, true},
		"api 404":      {&corgisdk.APIError{StatusCode: 404}, ReasonNoAccess, true},
		"transport":    {&corgisdk.SDKError{Category: "TransportError", Code: "transport_error"}, "", false},
		"plain":        {errors.New("boom"), "", false},
	} {
		got, ok := refusalReason(tc.err)
		if ok != tc.ok || (ok && len(got) < len(tc.prefix)) || (ok && got[:len(tc.prefix)] != tc.prefix) {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
}
