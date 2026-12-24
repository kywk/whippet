package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	sdk "github.com/kywk/corgi/sdks/go"
	"github.com/kywk/rudy"
	"github.com/kywk/rudy/rudytest"
)

func fixture(t *testing.T) (*rudytest.Corgi, ParentSettings, Progress, managedLease) {
	t.Helper()
	g := rudytest.NewCorgi(t)
	s := g.Source()
	key, err := s.Runtime.Credentials.Resolve(t.Context(), s.CredentialRef)
	if err != nil {
		t.Fatal(err)
	}
	settings := ParentSettings{SourceID: s.ID, Version: 1, Endpoint: s.Endpoint, APIKey: key}
	p := Progress{SourceID: s.ID, SourceVersion: 1, ProjectID: s.Corgi.ProjectID, Alias: s.Corgi.Alias, MessageID: "fixed", Input: []byte(`{"prompt":"test"}`)}
	l, err := resolveAgent(t.Context(), settings, p, true)
	if err != nil {
		t.Fatal(err)
	}
	return g, settings, p, l.(managedLease)
}

func TestRudyPinnedTarget(t *testing.T) {
	g, s, p, l := fixture(t)
	ctx := t.Context()
	result, err := l.client.Send(ctx, rudy.Request{MessageID: p.MessageID, Input: rudy.Input{JSON: p.Input}})
	if err != nil || result.Task == nil || result.TaskID == "" || g.Count(rudytest.Send) != 1 {
		t.Fatal(err)
	}
	p.TaskID = result.TaskID
	if result.Task.Target != taskRecord(s, p).Target {
		t.Fatal("target drift")
	}
}

func TestRudyDispatch(t *testing.T) {
	g, _, p, l := fixture(t)
	task, err := l.SendMessage(t.Context(), p)
	if err != nil || task.ID == "" || task.ContextID != "" || g.Count(rudytest.Send) != 1 {
		t.Fatal("initial send", err)
	}
	req := g.Requests(rudytest.Send)[0]
	if req.Header.Get("A2A-Version") != "1.0" || req.Header.Get("A2A-Extensions") != sdk.ReceiptURI+", "+sdk.ResourcesURI+", "+sdk.UsageURI {
		t.Fatal("missing extensions")
	}
	var wire struct {
		Configuration struct{ ReturnImmediately bool }
		Message       struct {
			MessageID, Role string
			Parts           []map[string]json.RawMessage
		}
	}
	if json.Unmarshal(req.Body, &wire) != nil || !wire.Configuration.ReturnImmediately || wire.Message.MessageID != p.MessageID || wire.Message.Role != "ROLE_USER" || len(wire.Message.Parts) != 1 || len(wire.Message.Parts[0]) != 1 || string(wire.Message.Parts[0]["data"]) != string(p.Input) {
		t.Fatal("unexpected submission")
	}
}

func TestRudyRecoverLost(t *testing.T) {
	g, s, p, l := fixture(t)
	ctx := t.Context()
	g.Fail(rudytest.Send, rudytest.LoseResponse())
	task, err := l.SendMessage(ctx, p)
	if task != nil || err == nil || classifySend(err).Kind != sendUnknown {
		t.Fatal("unsafe resend", err)
	}
	g.Pause()
	p.Exposed = true
	resumed, err := resolveAgent(ctx, s, p, false)
	if err != nil {
		t.Fatal(err)
	}
	task, err = resumed.(RecoveryLease).GetTaskByMessageID(ctx, p.MessageID)
	if err != nil || task.ID != g.TaskIDs()[0] || !task.Executor.Verified || g.Count(rudytest.Send) != 1 || g.Count(rudytest.Lookup) != 1 {
		t.Fatal("recovery", err)
	}
}

func TestRudyReceipt(t *testing.T) {
	for _, state := range []rudytest.ReceiptState{rudytest.ReceiptMissing, rudytest.ReceiptTampered, rudytest.ReceiptValid} {
		g, s, p, l := fixture(t)
		g.Reply(rudytest.CorgiReply{Receipt: state})
		task, err := l.SendMessage(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		p.TaskID = task.ID
		resumed, err := resolveAgent(t.Context(), s, p, false)
		if err != nil {
			t.Fatal(err)
		}
		task, err = resumed.Snapshot(t.Context(), p, false)
		if err != nil || task.State != "TASK_STATE_COMPLETED" {
			t.Fatal(err)
		}
		x := task.Executor
		if state == rudytest.ReceiptValid {
			if !x.Verified || x.NodeID == "" || x.AttemptID == "" || len(x.ResultDigest) != 64 || task.Output == nil {
				t.Fatal("missing verified evidence")
			}
		} else if x.Verified || task.Output != nil {
			t.Fatal("unverified output accepted", state)
		}
	}
}

func TestRudyDelivery(t *testing.T) {
	for _, tc := range []struct {
		op     rudytest.Operation
		fault  rudytest.Fault
		kind   string
		status int
	}{
		{rudytest.Send, rudytest.RateLimited(4 * time.Second), sendRetry, 429},
		{rudytest.Send, rudytest.Forbidden(), sendRejected, 403},
		{rudytest.Send, rudytest.Unauthorized(), sendRejected, 401},
		{rudytest.GetAgent, rudytest.Unavailable(), sendRetry, 503},
	} {
		g, _, p, l := fixture(t)
		g.Fail(tc.op, tc.fault)
		_, err := l.SendMessage(t.Context(), p)
		f := classifySend(err)
		if f.Kind != tc.kind || f.HTTPStatus != tc.status {
			t.Fatal(tc.status, f, err)
		}
		if tc.status == 429 && f.RetryAfter != 4*time.Second {
			t.Fatal(f)
		}
		if (tc.status == 401 || tc.status == 403) && f.Reason != ReasonNoAccess {
			t.Fatal(f)
		}
		if tc.op == rudytest.GetAgent && g.Count(rudytest.Send) != 0 {
			t.Fatal("sent after discovery failure")
		}
	}
	g, _, p, l := fixture(t)
	g.SetInputContract([]byte(`{"type":"object","required":["missing"]}`))
	_, err := l.SendMessage(t.Context(), p)
	if !errors.Is(err, rudy.InvalidRequest) || classifySend(err).Kind != sendRejected || g.Count(rudytest.Send) != 0 {
		t.Fatal(err)
	}
}

func TestRudySubscriptionAndAction(t *testing.T) {
	for state, want := range map[string]Phase{"TASK_STATE_INPUT_REQUIRED": PhaseInputRequired, "TASK_STATE_AUTH_REQUIRED": PhaseAuthRequired, "TASK_STATE_COMPLETED": PhaseCompleted} {
		g, s, p, l := fixture(t)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		g.Reply(rudytest.CorgiReply{TaskReply: rudytest.TaskReply{State: state}})
		task, err := l.SendMessage(ctx, p)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		p.TaskID = task.ID
		resumed, err := resolveAgent(ctx, s, p, false)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if want == PhaseCompleted {
			g.Fail(rudytest.Subscribe, rudytest.Interrupt(1))
			wakes := 0
			err = resumed.(RecoveryLease).Subscribe(ctx, func(context.Context) error { wakes++; return nil })
			if err == nil || wakes == 0 || g.Count(rudytest.Get) != 0 {
				cancel()
				t.Fatal(wakes, err)
			}
		}
		task, err = resumed.Snapshot(ctx, p, false)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if phase, ok := A2APhase(task.State); !ok || phase != want {
			t.Fatal(state, phase)
		}
	}
}

func TestRudyStop(t *testing.T) {
	g, s, p, l := fixture(t)
	task, err := l.SendMessage(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	p.TaskID = task.ID
	resumed, err := resolveAgent(t.Context(), s, p, false)
	if err != nil {
		t.Fatal(err)
	}
	task, err = resumed.Snapshot(t.Context(), p, true)
	if err != nil || task.snapshot != nil {
		t.Fatal("cancel acknowledgement used as proof", err)
	}
	g.ConfirmStop(p.TaskID, true)
	task, err = resumed.Snapshot(t.Context(), p, false)
	if err != nil {
		t.Fatal(err)
	}
	p.Binding = &ExecutionBinding{NodeID: "agent-1", AttemptID: "attempt-1"}
	if c, why := checkStop(task.snapshot, p); c.Released == 0 {
		t.Fatal(why)
	}
	for _, field := range []string{"task", "attempt", "node"} {
		q := p
		binding := *p.Binding
		q.Binding = &binding
		switch field {
		case "task":
			q.TaskID += "x"
		case "node":
			binding.NodeID += "x"
		case "attempt":
			binding.AttemptID += "x"
		}
		if c, why := checkStop(task.snapshot, q); c.Released != 0 || why != "corgi_stop_mismatch" {
			t.Fatal(field, why)
		}
	}
}

func TestRudyRecoveryKeepsIDOnReadFailure(t *testing.T) {
	g, s, p, l := fixture(t)
	ctx := t.Context()
	g.Fail(rudytest.Send, rudytest.LoseResponse())
	if _, err := l.SendMessage(ctx, p); !errors.Is(err, rudy.UnknownOutcome) {
		t.Fatal(err)
	}
	g.Fail(rudytest.Get, rudytest.Disconnect())
	task, err := l.GetTaskByMessageID(ctx, p.MessageID)
	if err != nil || task == nil || task.ID != g.TaskIDs()[0] || task.Output != nil || task.Executor.Verified {
		t.Fatal("lost recovered ID", err)
	}
	p.TaskID = task.ID
	resumed, err := resolveAgent(ctx, s, p, false)
	if err != nil {
		t.Fatal(err)
	}
	task, err = resumed.Snapshot(ctx, p, false)
	if err != nil || !task.Executor.Verified || g.Count(rudytest.Send) != 1 || g.Count(rudytest.Lookup) != 1 {
		t.Fatal("resume by task ID", err)
	}
}

func TestRudySendKeepsIDWhenFinalReadFails(t *testing.T) {
	result := rudy.Result{Status: rudy.StatusCompleted, TaskID: "accepted", Metadata: map[string]json.RawMessage{"a2a.state": []byte(`"TASK_STATE_COMPLETED"`)}}
	task, err := identified(result, context.DeadlineExceeded)
	if err != nil || task.ID != result.TaskID || task.State != "" || task.Output != nil {
		t.Fatal("premature settlement", err)
	}
}
