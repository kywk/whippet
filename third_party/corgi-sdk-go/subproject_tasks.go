package corgi

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type ConsumerTool struct {
	Name      string `json:"name"`
	Execution string `json:"execution"`
}

type ToolCall struct {
	ToolCallID string         `json:"toolCallId"`
	Name       string         `json:"name"`
	Arguments  map[string]any `json:"arguments"`
}

type ToolResult struct {
	ToolCallID string `json:"toolCallId"`
	MessageID  string `json:"messageId"`
	Status     string `json:"status"`
	Output     any    `json:"output"`
}

// ExecutionReceipt preserves the original timestamp strings for verification.
type ExecutionReceipt struct {
	ReceiptID    string `json:"receiptId"`
	TaskID       string `json:"taskId"`
	NodeID       string `json:"nodeId"`
	AttemptID    string `json:"attemptId"`
	LeaseVersion int64  `json:"leaseVersion"`
	ResultDigest string `json:"resultDigest"`
	IssuedAt     string `json:"issuedAt"`
	ExpiresAt    string `json:"expiresAt"`
}

var sha256Hex = regexp.MustCompile("^[0-9a-f]{64}$")

func (r ExecutionReceipt) validFor(id string) bool {
	_, issuedErr := time.Parse(time.RFC3339, r.IssuedAt)
	_, expiresErr := time.Parse(time.RFC3339, r.ExpiresAt)
	return r.TaskID == id && r.ReceiptID != "" && r.NodeID != "" && r.AttemptID != "" && r.LeaseVersion > 0 && sha256Hex.MatchString(r.ResultDigest) && issuedErr == nil && expiresErr == nil
}

type TaskResources struct {
	Skills []TaskSkill `json:"skills"`
}
type TaskSkill struct {
	Name           string          `json:"name"`
	Version        string          `json:"version"`
	ManifestSHA256 string          `json:"manifestSha256"`
	Files          []TaskSkillFile `json:"files"`
	Loaded         bool            `json:"loaded"`
}
type TaskSkillFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func (r TaskResources) valid() bool {
	for _, s := range r.Skills {
		if !s.Loaded || s.Name == "" || s.Version == "" || !sha256Hex.MatchString(s.ManifestSHA256) || s.Files == nil {
			return false
		}
		seen := make(map[string]bool)
		for _, f := range s.Files {
			if !fs.ValidPath(f.Path) || f.Path == "." || strings.ContainsAny(f.Path, "\\:") || seen[f.Path] || !sha256Hex.MatchString(f.SHA256) {
				return false
			}
			seen[f.Path] = true
		}
	}
	return r.Skills != nil
}

// Existing tasks use the canonical child and original requirement, even when
// discovery no longer allows new submissions. The gateway checks each action.
func (h *Subproject) taskRequest(ctx context.Context, name, id, suffix string, input any, opts []CallOption) ([]byte, error) {
	ctx, done := h.operation(ctx)
	defer done()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	co := applyCallOptions(opts)
	co.connection = h.client.c
	client := h.client.c.client
	base := client.baseURL + "/v1/projects/" + url.PathEscape(h.id)
	raw, err := client.requirementRequest(ctx, base, name, id, suffix, input, co)
	return raw, h.wrap(err, name)
}

func (client *Client) requirementRequest(ctx context.Context, base, name, id, suffix string, input any, co callOptions) ([]byte, error) {
	if !agentName.MatchString(name) || !messageIDPattern.MatchString(id) || !validNativeOptions(co) {
		return nil, configError("invalid_request", "invalid task selector or options")
	}
	endpoint := base + "/requirements/" + name + "/tasks/" + url.PathEscape(id) + suffix
	headers := http.Header{"Accept": {MediaTypeJSON}}
	method := http.MethodGet
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return nil, configError("invalid_request", "invalid task payload")
		}
		method = http.MethodPost
		headers.Set("Content-Type", MediaTypeJSON)
	}
	raw, _, err := client.doBuffered(ctx, method, endpoint, body, headers, false, co)
	if err != nil {
		return nil, nativeError(ctx, err)
	}
	return raw, nil
}

func (h *Subproject) task(ctx context.Context, name, id, suffix string, input any, opts []CallOption) (*Task, error) {
	raw, err := h.taskRequest(ctx, name, id, suffix, input, opts)
	if err != nil {
		return nil, err
	}
	task, err := decodeNativeTask(raw, id, "")
	return task, h.wrap(err, name)
}

// GetTask reads a native snapshot without an in-memory binding pin.
func (h *Subproject) GetTask(ctx context.Context, name, taskID string, opts ...CallOption) (*Task, error) {
	return h.task(ctx, name, taskID, "", nil, opts)
}

// CancelTask requests cancellation once and returns the current snapshot.
func (h *Subproject) CancelTask(ctx context.Context, name, taskID string, opts ...CallOption) (*Task, error) {
	return h.task(ctx, name, taskID, ":cancel", struct{}{}, opts)
}

// SubmitToolResult submits a consumer-executed tool result once.
func (h *Subproject) SubmitToolResult(ctx context.Context, name, taskID string, result ToolResult, opts ...CallOption) (*Task, error) {
	if result.ToolCallID == "" || !messageIDPattern.MatchString(result.MessageID) || (result.Status != "completed" && result.Status != "failed") || result.Output == nil {
		return nil, h.wrap(configError("invalid_request", "invalid tool result"), name)
	}
	return h.task(ctx, name, taskID, "/tool-results", result, opts)
}

// VerifyReceipt asks the gateway to check the entire receipt against its records.
func (h *Subproject) VerifyReceipt(ctx context.Context, name, taskID string, receipt ExecutionReceipt, opts ...CallOption) (bool, error) {
	raw, err := h.taskRequest(ctx, name, taskID, "/receipt:verify", receipt, opts)
	if err != nil {
		return false, err
	}
	var result struct{ Valid *bool }
	if json.Unmarshal(raw, &result) != nil || result.Valid == nil || !*result.Valid {
		return false, h.wrap(invalidTask(), name)
	}
	return *result.Valid, nil
}

// GetTaskResources reads the verified skill versions and relative file digests.
func (h *Subproject) GetTaskResources(ctx context.Context, name, taskID string, opts ...CallOption) (TaskResources, error) {
	raw, err := h.taskRequest(ctx, name, taskID, "/resources", nil, opts)
	if err != nil {
		return TaskResources{}, err
	}
	var result TaskResources
	if json.Unmarshal(raw, &result) != nil || !result.valid() {
		return TaskResources{}, h.wrap(invalidTask(), name)
	}
	return result, nil
}

// InvokeStream keeps the operation alive until the caller closes the stream.
func (h *Subproject) InvokeStream(ctx context.Context, name string, req SendMessageRequest, opts ...CallOption) (*EventStream, error) {
	ctx, done := h.operation(ctx)
	if err := ctx.Err(); err != nil {
		done()
		return nil, err
	}
	stream, err := h.project.Agent(name).StreamMessage(ctx, req, opts...)
	if err != nil {
		done()
		return nil, h.wrap(err, name)
	}
	release := stream.release
	stream.release = func() { release(); done() }
	return stream, nil
}
