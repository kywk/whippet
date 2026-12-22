package corgi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	corgisdk "github.com/whippet/corgi/sdks/go"
)

type RemoteTask struct {
	snapshot             corgisdk.Object
	CancelAccepted       bool
	ID, ContextID, State string
	Output               any
	Executor             Executor
}

type sdkLease struct {
	client *corgisdk.Client
	agent  corgisdk.Agent
}

func resolveAgent(ctx context.Context, c *corgisdk.Client, project, alias string, newSend bool) (DispatchLease, error) {
	client, wire := captureClient(c)
	a, err := client.GetAgent(ctx, project, alias)
	if err != nil {
		return nil, err
	}
	// The SDK checks the Gateway and prefix. Also pin the canonical child.
	if a.Alias != alias || !strings.HasSuffix(a.CardURL, "/projects/"+url.PathEscape(project)+"/agents/"+url.PathEscape(alias)+"/.well-known/agent-card.json") {
		return nil, errPrincipal
	}
	if newSend {
		var current discoveredAgent
		if err := json.Unmarshal(wire.Bytes(), &current); err != nil {
			return nil, err
		}
		if ok, reason := current.availability(); !ok {
			return nil, &UnavailableError{Reason: reason}
		}
	}
	return sdkLease{c, a}, nil
}

func (l sdkLease) SendMessage(ctx context.Context, alias string, body corgisdk.Object) (*RemoteTask, error) {
	if alias != l.agent.Alias {
		return nil, errPrincipal
	}
	client, wire := captureClient(l.client)
	result, err := client.SendMessage(ctx, l.agent, body)
	if err != nil {
		return nil, err
	}
	task, _ := result["task"].(map[string]any)
	return l.decode(ctx, task, wire.Bytes())
}
func (l sdkLease) Snapshot(ctx context.Context, p Progress, cancel bool) (*RemoteTask, error) {
	client, wire := captureClient(l.client)
	call := client.GetTask
	if cancel {
		call = client.CancelTask
	}
	task, err := call(ctx, l.agent, p.TaskID)
	if err != nil {
		return nil, err
	}
	if task["id"] != p.TaskID || p.ContextID != "" && str(task, "contextId") != "" && str(task, "contextId") != p.ContextID {
		return nil, errPrincipal
	}
	t, err := l.decode(ctx, task, wire.Bytes())
	if err == nil && !cancel {
		t.snapshot = task
	}
	return t, err
}

// RecoveryLease is optional. Ordinary sends and known-task polling do not
// require recovery/v1. SSE notifications only prompt a fresh Snapshot.
type RecoveryLease interface {
	SupportsRecovery(context.Context) (bool, error)
	GetTaskByMessageID(context.Context, string) (*RemoteTask, error)
	SubscribeToTask(context.Context, string) (*corgisdk.EventStream, error)
}

func (l sdkLease) SupportsRecovery(ctx context.Context) (bool, error) {
	return l.client.SupportsRecovery(ctx, l.agent)
}

func (l sdkLease) SubscribeToTask(ctx context.Context, id string) (*corgisdk.EventStream, error) {
	return l.client.SubscribeToTask(ctx, l.agent, id)
}

func (l sdkLease) GetTaskByMessageID(ctx context.Context, mid string) (*RemoteTask, error) {
	// Recovery lists only the summary. Fetch signed artifacts via the original ID.
	task, err := l.client.GetTaskByMessageID(ctx, l.agent, mid)
	if err != nil || task == nil {
		return nil, err
	}
	status, _ := task["status"].(map[string]any)
	if str(status, "state") != "TASK_STATE_COMPLETED" {
		return l.decode(ctx, task, nil)
	}
	result, err := l.Snapshot(ctx, Progress{TaskID: str(task, "id")}, false)
	if err != nil {
		return nil, err
	}
	if result.ContextID != str(task, "contextId") || result.State != "TASK_STATE_COMPLETED" {
		return nil, errPrincipal
	}
	return result, nil
}

// The SDK decodes objects into maps. Keep the wire bytes for signature
// verification, since re-encoding can change key order and number formatting.
type captureTransport struct {
	base http.RoundTripper
	buf  *bytes.Buffer
}

func (t captureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(r)
	if err == nil && res.StatusCode >= 200 && res.StatusCode < 300 {
		t.buf.Reset()
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.TeeReader(io.LimitReader(res.Body, 8<<20), t.buf), res.Body}
	}
	return res, err
}

func captureClient(client *corgisdk.Client) (*corgisdk.Client, *bytes.Buffer) {
	c := *client
	h := http.Client{}
	if c.HTTPClient != nil {
		h = *c.HTTPClient
	}
	if h.Transport == nil {
		h.Transport = http.DefaultTransport
	}
	buf := new(bytes.Buffer)
	h.Transport = captureTransport{h.Transport, buf}
	c.HTTPClient = &h
	return &c, buf
}

func receiptFrom(obj map[string]any) corgisdk.Object {
	meta, _ := obj["metadata"].(map[string]any)
	r, _ := meta[corgisdk.ReceiptURI].(map[string]any)
	return r
}

func (l sdkLease) decode(ctx context.Context, obj corgisdk.Object, wire []byte) (*RemoteTask, error) {
	status, _ := obj["status"].(map[string]any)
	t := &RemoteTask{ID: str(obj, "id"), ContextID: str(obj, "contextId"), State: str(status, "state")}
	if t.ID == "" || t.State == "" {
		return nil, errors.New("invalid A2A task")
	}
	if t.State != "TASK_STATE_COMPLETED" {
		return t, nil
	}
	// Missing or invalid evidence leaves Output nil, so collection fails closed.
	artifacts, _ := obj["artifacts"].([]any)
	if len(artifacts) != 1 {
		return t, nil
	}
	artifact, _ := artifacts[0].(map[string]any)
	var envelope struct {
		Task      json.RawMessage `json:"task"`
		Artifacts []struct {
			Parts json.RawMessage `json:"parts"`
		} `json:"artifacts"`
	}
	if json.Unmarshal(wire, &envelope) != nil {
		return t, nil
	}
	if envelope.Task != nil {
		task := envelope.Task
		envelope.Artifacts = nil
		if json.Unmarshal(task, &envelope) != nil {
			return t, nil
		}
	}
	if len(envelope.Artifacts) != 1 {
		return t, nil
	}
	encoded := envelope.Artifacts[0].Parts
	var parts []struct {
		Data json.RawMessage `json:"data"`
		Text string          `json:"text"`
	}
	if json.Unmarshal(encoded, &parts) != nil || len(parts) != 1 {
		return t, nil
	}
	raw := parts[0].Data
	if len(raw) == 0 {
		raw = []byte(parts[0].Text)
	} else if parts[0].Text != "" {
		return t, nil
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil || data == nil {
		return t, nil
	}
	receipt := receiptFrom(obj)
	if receipt == nil {
		receipt = receiptFrom(artifact)
	}
	if receipt == nil {
		return t, nil
	}
	keys, err := l.client.FetchJWKS(ctx)
	if err != nil {
		return t, nil
	}
	if !corgisdk.VerifyReceipt(receipt, keys, t.ID, encoded) && !corgisdk.VerifyReceipt(receipt, keys, t.ID, raw) {
		return t, nil
	}
	t.Executor = Executor{NodeID: str(receipt, "nodeId"), AttemptID: str(receipt, "attemptId"), ResultDigest: str(receipt, "outputSha256"), Verified: true}
	t.Output = data
	return t, nil
}
