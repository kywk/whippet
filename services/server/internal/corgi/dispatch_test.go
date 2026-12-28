package corgi

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kywk/rudy"
)

func TestTaskState(t *testing.T) {
	for state, want := range map[string]Phase{"TASK_STATE_WORKING": PhaseAccepted, "TASK_STATE_COMPLETED": PhaseCompleted, "TASK_STATE_CANCELED": PhaseCancelled, "TASK_STATE_AUTH_REQUIRED": PhaseAuthRequired, "TASK_STATE_REJECTED": PhaseRejected} {
		if got, ok := A2APhase(state); !ok || got != want {
			t.Error(state, got)
		}
	}
	if _, ok := A2APhase("completed"); ok {
		t.Fatal("unexpected state")
	}
}

func TestClassifySend(t *testing.T) {
	api := func(status int, code string, retry time.Duration) error {
		return &rudy.Error{HTTPStatus: status, SourceCode: code, TraceID: "trace_x", RetryAfter: &retry}
	}
	cases := []struct {
		name     string
		err      error
		kind     string
		reason   string
		trace    string
		retryFor time.Duration
	}{
		{"A2A internal error", &rudy.Error{HTTPStatus: 500}, sendUnknown, "unknown_result", "", 0},
		{"rate limit", api(429, "rate_limited", 3*time.Second), sendRetry, "rate_limited", "trace_x", 3 * time.Second},
		{"server error", api(503, "transport_error", 0), sendUnknown, "unknown_result", "trace_x", 0},
		{"plain network error", fmt.Errorf("connection reset"), sendUnknown, "unknown_result", "", 0},
		{"action denied", api(403, "task_action_denied", 0), sendRejected, "task_action_denied", "trace_x", 0},
		{"other 4xx", api(403, "permission_denied", 0), sendRejected, ReasonRejected, "trace_x", 0},
		{"conflict", api(409, "revision_conflict", 0), sendRejected, ReasonRejected, "trace_x", 0},
	}
	for _, c := range cases {
		f := classifySend(c.err)
		if f.Kind != c.kind || f.Reason != c.reason || f.TraceID != c.trace || f.RetryAfter != c.retryFor {
			t.Errorf("%s: %+v", c.name, f)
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
	err := fmt.Errorf("dispatch: %w", &BlockedError{Gap: GapG4, Reason: ReasonCredentialsBlocked})
	if b, ok := IsBlocked(err); !ok || b.Gap != GapG4 || b.Reason != ReasonCredentialsBlocked {
		t.Errorf("%v", err)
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
		"unavailable":           {&UnavailableError{Reason: "SUSPENDED"}, ReasonUnavailable + ":SUSPENDED", true},
		"local endpoint policy": {rudy.EndpointDenied, ReasonLocalRejected, true},
		"api 404":               {&rudy.Error{HTTPStatus: 404}, ReasonNoAccess, true},
		"plain":                 {errors.New("boom"), "", false},
	} {
		got, ok := refusalReason(tc.err)
		if ok != tc.ok || (ok && len(got) < len(tc.prefix)) || (ok && got[:len(tc.prefix)] != tc.prefix) {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
}

func TestDispatchRetrySchedule(t *testing.T) {
	now := time.Now()
	deadline := now.Add(time.Minute)
	for _, reason := range []string{ReasonNotSent, ReasonKeysUnavailable} {
		var p Progress
		for _, seconds := range []int{1, 2, 4, 8, 16, 32, 32} {
			p.scheduleRetry(now, deadline, reason, 0)
			if got := p.RetryAt.Sub(now); got != time.Duration(seconds)*time.Second {
				t.Fatal(reason, got)
			}
		}
		p.scheduleRetry(now, deadline, reason, 45*time.Second)
		if p.RetryAt.Sub(now) != 45*time.Second {
			t.Fatal("shortened Retry-After")
		}
		p.scheduleRetry(now, now.Add(time.Second), reason, 0)
		if p.RetryAt.Sub(now) != time.Second {
			t.Fatal("extended deadline")
		}
	}
}
