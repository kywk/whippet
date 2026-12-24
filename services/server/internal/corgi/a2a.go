package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	sdk "github.com/kywk/corgi/sdks/go"
	"github.com/kywk/rudy"
	managed "github.com/kywk/rudy/corgi"
)

var errReceiptKeys = errors.New("corgi: receipt keys unavailable")

type RemoteTask struct {
	keysUnavailable bool
	snapshot        sdk.Object
	CancelAccepted  bool
	ID, State       string
	Output          any
	Executor        Executor
}

type RecoveryLease interface {
	GetTaskByMessageID(context.Context, string) (*RemoteTask, error)
	Subscribe(context.Context, func(context.Context) error) error
}

type managedLease struct {
	client *managed.Client
	record rudy.TaskRecord
}

func resolveAgent(ctx context.Context, s ParentSettings, p Progress, newSend bool) (DispatchLease, error) {
	c, err := s.managedClient(rudy.CorgiConfig{ProjectID: p.ProjectID, Alias: p.Alias})
	if err != nil {
		return nil, err
	}
	if newSend {
		if _, err = c.Resolve(ctx); err != nil {
			return nil, agentError(err)
		}
	}
	return managedLease{c, taskRecord(s, p)}, nil
}

func agentError(err error) error {
	var e *rudy.Error
	if errors.As(err, &e) {
		switch e.SourceCode {
		case managed.CodeAgentPaused:
			return &UnavailableError{Reason: "alias_paused"}
		case managed.CodeAgentStatusUnknown:
			return &UnavailableError{Reason: "alias_status_unknown"}
		}
	}
	return err
}

// Reconstruct the pinned target without resolving a possibly paused alias.
func taskRecord(s ParentSettings, p Progress) rudy.TaskRecord {
	status := rudy.StatusAccepted
	if p.TaskID == "" {
		status = rudy.StatusUnknown
	}
	return rudy.TaskRecord{
		SourceID: p.SourceID, SourceVersion: strconv.Itoa(p.SourceVersion),
		Target: rudy.Target{
			Kind: rudy.SourceCorgi, Protocol: rudy.A2AHTTPJSON, Gateway: s.Endpoint,
			Endpoint: strings.TrimRight(s.Endpoint, "/") + "/v1/projects/" + url.PathEscape(p.ProjectID) +
				"/agents/" + url.PathEscape(p.Alias) + "/http/v1",
			ProjectID: p.ProjectID, Alias: p.Alias,
		},
		MessageID: p.MessageID, TaskID: p.TaskID, Status: status,
	}
}

func (l managedLease) SendMessage(ctx context.Context, p Progress) (*RemoteTask, error) {
	result, err := l.client.Send(ctx, rudy.Request{MessageID: p.MessageID, Input: rudy.Input{JSON: p.Input}})
	if result.TaskID == "" {
		return nil, deliveryError{result.Status, err}
	}
	return identified(result, err)
}

func (l managedLease) GetTaskByMessageID(ctx context.Context, id string) (*RemoteTask, error) {
	if id != l.record.MessageID {
		return nil, errPrincipal
	}
	return identified(l.client.Recover(ctx, l.record))
}

// Send and Recover may discover a task before a subsequent read fails.
// Persist the ID now and defer collection to the next Get.
func identified(result rudy.Result, err error) (*RemoteTask, error) {
	if result.TaskID == "" {
		return nil, err
	}
	keysUnavailable := result.Verification.Receipt.Reason == rudy.ReasonKeysUnavailable
	if err != nil || keysUnavailable {
		return &RemoteTask{ID: result.TaskID, keysUnavailable: keysUnavailable}, nil
	}
	return remoteTask(result), nil
}

func (l managedLease) Snapshot(ctx context.Context, p Progress, cancel bool) (*RemoteTask, error) {
	if p.TaskID != l.record.TaskID {
		return nil, errPrincipal
	}
	call := l.client.Get
	if cancel {
		call = l.client.Cancel
	}
	result, err := call(ctx, l.record)
	if err != nil {
		return nil, err
	}
	if result.Verification.Receipt.Reason == rudy.ReasonKeysUnavailable {
		return nil, errReceiptKeys
	}
	t := remoteTask(result)
	if !cancel {
		var stop map[string]any
		if json.Unmarshal(result.Metadata[sdk.StopURI], &stop) == nil && stop != nil {
			t.snapshot = sdk.Object{"id": t.ID, "status": map[string]any{"state": t.State}, "metadata": map[string]any{sdk.StopURI: stop}}
		}
	}
	return t, nil
}

func remoteTask(result rudy.Result) *RemoteTask {
	t := &RemoteTask{ID: result.TaskID}
	_ = json.Unmarshal(result.Metadata["a2a.state"], &t.State)
	if result.Status != rudy.StatusCompleted || result.Verification.Receipt.Status != rudy.Verified {
		return t
	}
	var receipt struct{ AgentID, AttemptID, OutputSHA256 string }
	var data map[string]any
	if json.Unmarshal(result.Receipt, &receipt) != nil || json.Unmarshal(result.RawOutput, &data) != nil || data == nil {
		return t
	}
	t.Executor = Executor{NodeID: receipt.AgentID, AttemptID: receipt.AttemptID, ResultDigest: receipt.OutputSHA256, Verified: true}
	t.Output = data
	return t
}

func (l managedLease) Subscribe(ctx context.Context, wake func(context.Context) error) error {
	_, err := l.client.Subscribe(ctx, l.record, func(ctx context.Context, _ rudy.Event) error { return wake(ctx) })
	return err
}
