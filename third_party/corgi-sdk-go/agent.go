package corgi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

const a2aTimestampLayout = "2006-01-02T15:04:05.000Z"

// AgentClient addresses a Corgi requirement or an independent A2A endpoint.
type AgentClient struct {
	client  *Client
	project *Project
	alias   string

	mu          sync.RWMutex
	cardURL     string
	httpBaseURL string
	cachedCard  *AgentCard
}

// DiscoverCard fetches the Agent Card from cardURL (with Bearer auth and Accept: application/json,
// without A2A-Version), verifies that an HTTP+JSON 1.0 interface exists on the same origin and
// satisfies the HTTPS policy, and caches the resolved httpBaseURL.
func (a *AgentClient) DiscoverCard(ctx context.Context, opts ...CallOption) (*AgentCard, error) {
	a.mu.RLock()
	cardURL := a.cardURL
	a.mu.RUnlock()

	if a.project != nil {
		if err := a.project.guardDiscovery(); err != nil {
			return nil, err
		}
		if err := a.guard(true); err != nil {
			return nil, err
		}
		cardURL = a.project.base() + "/agents/" + url.PathEscape(a.alias) + "/.well-known/agent-card.json"
	}
	if cardURL == "" {
		return nil, fmt.Errorf("corgi: cardURL is not configured on AgentClient")
	}

	headers := make(http.Header)
	headers.Set("Accept", MediaTypeJSON)
	// Intentionally omit A2A-Version on /.well-known/agent-card.json discovery.

	respBody, _, err := a.client.doBuffered(ctx, http.MethodGet, cardURL, nil, headers, true, a.existingOptions(opts))
	if err != nil {
		return nil, err
	}

	var card AgentCard
	if err := json.Unmarshal(respBody, &card); err != nil {
		return nil, fmt.Errorf("corgi: decode AgentCard: %w", err)
	}

	var matchedURL string
	for _, iface := range card.SupportedInterfaces {
		if iface.ProtocolVersion == A2AProtocolVersion && iface.ProtocolBinding == A2AHTTPBinding {
			matchedURL = strings.TrimSpace(iface.URL)
			break
		}
	}
	if matchedURL == "" {
		return nil, fmt.Errorf("corgi: AgentCard has no supportedInterfaces entry with protocolVersion=%q and protocolBinding=%q", A2AProtocolVersion, A2AHTTPBinding)
	}

	validated, err := ValidateSameOrigin(matchedURL, cardURL, a.client.allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("corgi: invalid HTTP+JSON interface URL in AgentCard: %w", err)
	}

	if a.project == nil {
		if err := checkExternalAgent(validated); err != nil {
			return nil, err
		}
	}
	resolved := strings.TrimRight(validated.String(), "/")
	if a.project != nil && resolved != a.HTTPBaseURL() {
		return nil, fmt.Errorf("corgi: card points outside project target")
	}
	a.mu.Lock()
	a.httpBaseURL = resolved
	a.cachedCard = &card
	a.mu.Unlock()

	return &card, nil
}

// HTTPBaseURL returns the currently cached or configured HTTP+JSON base URL.
func (a *AgentClient) HTTPBaseURL() string {
	if a.project != nil {
		if a.project.Status().ProjectID == "" || !validSegment(a.alias) {
			return ""
		}
		return a.project.base() + "/agents/" + url.PathEscape(a.alias) + "/http"
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.httpBaseURL
}

func (a *AgentClient) resolveHTTPBaseURL(ctx context.Context, existing bool, opts ...CallOption) (string, error) {
	if a.project != nil {
		if err := a.guard(existing); err != nil {
			return "", err
		}
		return a.HTTPBaseURL(), nil
	}
	a.mu.RLock()
	base := a.httpBaseURL
	cardURL := a.cardURL
	a.mu.RUnlock()

	if base != "" {
		return base, nil
	}
	if cardURL == "" {
		return "", fmt.Errorf("corgi: neither httpBaseURL nor cardURL is configured")
	}
	if _, err := a.DiscoverCard(ctx, opts...); err != nil {
		return "", err
	}
	a.mu.RLock()
	base = a.httpBaseURL
	a.mu.RUnlock()
	return base, nil
}

func prepareSendRequest(req SendMessageRequest) (SendMessageRequest, error) {
	if strings.TrimSpace(req.Message.MessageID) == "" {
		id, err := generateUUIDv4()
		if err != nil {
			return req, err
		}
		req.Message.MessageID = id
	}
	if strings.TrimSpace(req.Message.Role) == "" {
		req.Message.Role = RoleUser
	}
	return req, nil
}

// SendMessage uses a pinned Corgi binding or the independent A2A message:send endpoint.
// If Message.MessageID is empty, a UUID v4 is generated once and reused across retries.
func (a *AgentClient) SendMessage(ctx context.Context, req SendMessageRequest, opts ...CallOption) (*Task, error) {
	if a.project != nil {
		return a.nativeSend(ctx, req, opts)
	}
	httpBase, err := a.resolveHTTPBaseURL(ctx, false, opts...)
	if err != nil {
		return nil, err
	}

	prepared, err := prepareSendRequest(req)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(prepared)
	if err != nil {
		return nil, fmt.Errorf("corgi: encode SendMessageRequest: %w", err)
	}

	headers := make(http.Header)
	headers.Set("A2A-Version", A2AProtocolVersion)
	headers.Set("Content-Type", MediaTypeA2AJSON)
	headers.Set("Accept", MediaTypeA2AJSON)

	// Safe to retry because MessageID is fixed for this call.
	respBody, _, err := a.client.doBuffered(ctx, http.MethodPost, httpBase+"/message:send", payload, headers, true, a.options(opts))
	if err != nil {
		return nil, err
	}

	return decodeTaskEnvelope(respBody)
}

// SendAndWait consumes native task events to EOF. For external A2A it polls GetTask while the task
// remains in TASK_STATE_SUBMITTED or TASK_STATE_WORKING, stopping at INPUT_REQUIRED,
// AUTH_REQUIRED, or any terminal state (COMPLETED, FAILED, CANCELED, REJECTED).
func (a *AgentClient) SendAndWait(ctx context.Context, req SendMessageRequest, opts ...CallOption) (*Task, error) {
	if a.project != nil {
		stream, err := a.StreamMessage(ctx, req, opts...)
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		var last *Task
		for stream.Next() {
			last = stream.Event().Task
		}
		if stream.Err() != nil {
			return last, stream.Err()
		}
		if last == nil {
			return nil, invalidTask()
		}
		return last, nil
	}
	task, err := a.SendMessage(ctx, req, opts...)
	if err != nil {
		return nil, err
	}
	if !task.Status.State.IsInProgress() {
		return task, nil
	}

	co := a.options(opts)
	interval := co.pollInterval
	if interval <= 0 {
		interval = a.client.pollInterval
	}
	maxInterval := co.maxPollInterval
	if maxInterval <= 0 {
		maxInterval = a.client.maxPollInterval
	}
	if maxInterval < interval {
		maxInterval = interval
	}

	for task.Status.State.IsInProgress() {
		if err := sleepWithContext(ctx, interval); err != nil {
			return task, err
		}
		task, err = a.GetTask(ctx, task.ID, opts...)
		if err != nil {
			return nil, err
		}
		interval = min(interval*2, maxInterval)
	}
	return task, nil
}

// StreamMessage uses native messages:stream or independent A2A message:stream and returns an EventStream.
// Streaming requests are never automatically retried.
func (a *AgentClient) StreamMessage(ctx context.Context, req SendMessageRequest, opts ...CallOption) (*EventStream, error) {
	if a.project != nil {
		return a.nativeStream(ctx, req, opts)
	}
	httpBase, err := a.resolveHTTPBaseURL(ctx, false, opts...)
	if err != nil {
		return nil, err
	}

	prepared, err := prepareSendRequest(req)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(prepared)
	if err != nil {
		return nil, fmt.Errorf("corgi: encode StreamMessage request: %w", err)
	}

	headers := make(http.Header)
	headers.Set("A2A-Version", A2AProtocolVersion)
	headers.Set("Content-Type", MediaTypeA2AJSON)
	headers.Set("Accept", MediaTypeSSE)

	return a.client.doStream(ctx, http.MethodPost, httpBase+"/message:stream", payload, headers, a.options(opts))
}

func (a *AgentClient) requirementTask(ctx context.Context, id, suffix string, body any, opts []CallOption) (*Task, error) {
	if err := a.project.guardExisting(); err != nil {
		return nil, err
	}
	raw, err := a.client.requirementRequest(ctx, a.project.base(), a.alias, id, suffix, body, a.existingOptions(opts))
	if err != nil {
		return nil, err
	}
	return decodeNativeTask(raw, id, "")
}

// GetTask reads the accepted requirement task or an independent A2A task.
func (a *AgentClient) GetTask(ctx context.Context, taskID string, opts ...CallOption) (*Task, error) {
	if a.project != nil {
		return a.requirementTask(ctx, taskID, "", nil, opts)
	}
	if !validSegment(taskID) {
		return nil, fmt.Errorf("corgi: taskID is required")
	}
	httpBase, err := a.resolveHTTPBaseURL(ctx, true, opts...)
	if err != nil {
		return nil, err
	}

	headers := make(http.Header)
	headers.Set("A2A-Version", A2AProtocolVersion)
	headers.Set("Accept", MediaTypeA2AJSON)

	endpoint := httpBase + "/tasks/" + url.PathEscape(taskID)
	respBody, _, err := a.client.doBuffered(ctx, http.MethodGet, endpoint, nil, headers, true, a.existingOptions(opts))
	if err != nil {
		return nil, err
	}

	var task Task
	if err := json.Unmarshal(respBody, &task); err != nil {
		return nil, fmt.Errorf("corgi: decode Task: %w", err)
	}
	return &task, nil
}

// ListTasks queries tasks from GET <httpBase>/tasks.
func (a *AgentClient) ListTasks(ctx context.Context, query ListTasksQuery, opts ...CallOption) (*ListTasksResponse, error) {
	httpBase, err := a.resolveHTTPBaseURL(ctx, true, opts...)
	if err != nil {
		return nil, err
	}

	params := url.Values{}
	if query.ContextID != "" {
		params.Set("contextId", query.ContextID)
	}
	if query.Status != "" {
		params.Set("status", string(query.Status))
	}
	if query.PageSize > 0 {
		params.Set("pageSize", strconv.Itoa(query.PageSize))
	}
	if query.PageToken != "" {
		params.Set("pageToken", query.PageToken)
	}
	if query.HistoryLength != nil {
		params.Set("historyLength", strconv.Itoa(*query.HistoryLength))
	}
	if query.StatusTimestampAfter != nil {
		params.Set("statusTimestampAfter", query.StatusTimestampAfter.UTC().Format(a2aTimestampLayout))
	}
	if query.IncludeArtifacts {
		params.Set("includeArtifacts", "true")
	}

	endpoint := httpBase + "/tasks"
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	headers := make(http.Header)
	headers.Set("A2A-Version", A2AProtocolVersion)
	headers.Set("Accept", MediaTypeA2AJSON)

	respBody, _, err := a.client.doBuffered(ctx, http.MethodGet, endpoint, nil, headers, true, a.existingOptions(opts))
	if err != nil {
		return nil, err
	}

	var out ListTasksResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("corgi: decode ListTasksResponse: %w", err)
	}
	if out.Tasks == nil {
		out.Tasks = []Task{}
	}
	return &out, nil
}

// ResumeInput submits follow-up input for a task in TASK_STATE_INPUT_REQUIRED,
// preserving the existing taskId and contextId while generating a fresh messageId.
func (a *AgentClient) ResumeInput(ctx context.Context, taskID, contextID string, data map[string]any, opts ...CallOption) (*Task, error) {
	if !validSegment(taskID) {
		return nil, fmt.Errorf("corgi: taskID is required for ResumeInput")
	}
	if strings.TrimSpace(contextID) == "" {
		return nil, fmt.Errorf("corgi: contextID is required for ResumeInput")
	}
	msgID, err := generateUUIDv4()
	if err != nil {
		return nil, err
	}
	return a.SendMessage(ctx, SendMessageRequest{
		Message: Message{
			MessageID: msgID,
			TaskID:    taskID,
			ContextID: contextID,
			Role:      RoleUser,
			Parts:     []Part{NewDataPart(data)},
		},
	}, opts...)
}

// CancelTask requests cancellation once and returns the current task.
func (a *AgentClient) CancelTask(ctx context.Context, taskID string, opts ...CallOption) (*Task, error) {
	if a.project != nil {
		return a.requirementTask(ctx, taskID, ":cancel", struct{}{}, opts)
	}
	if !validSegment(taskID) {
		return nil, fmt.Errorf("corgi: taskID is required")
	}
	httpBase, err := a.resolveHTTPBaseURL(ctx, true, opts...)
	if err != nil {
		return nil, err
	}

	headers := make(http.Header)
	headers.Set("A2A-Version", A2AProtocolVersion)
	headers.Set("Content-Type", MediaTypeA2AJSON)
	headers.Set("Accept", MediaTypeA2AJSON)

	endpoint := httpBase + "/tasks/" + url.PathEscape(taskID) + ":cancel"
	respBody, _, err := a.client.doBuffered(ctx, http.MethodPost, endpoint, []byte("{}"), headers, false, a.existingOptions(opts))
	if err != nil {
		return nil, err
	}

	var task Task
	if err := json.Unmarshal(respBody, &task); err != nil {
		return nil, fmt.Errorf("corgi: decode CancelTask response: %w", err)
	}
	return &task, nil
}

// SubscribeTask opens an SSE subscription for an existing task via POST <httpBase>/tasks/{id}:subscribe.
func (a *AgentClient) SubscribeTask(ctx context.Context, taskID string, opts ...CallOption) (*EventStream, error) {
	if !validSegment(taskID) {
		return nil, fmt.Errorf("corgi: taskID is required")
	}
	httpBase, err := a.resolveHTTPBaseURL(ctx, true, opts...)
	if err != nil {
		return nil, err
	}

	headers := make(http.Header)
	headers.Set("A2A-Version", A2AProtocolVersion)
	headers.Set("Content-Type", MediaTypeA2AJSON)
	headers.Set("Accept", MediaTypeSSE)

	endpoint := httpBase + "/tasks/" + url.PathEscape(taskID) + ":subscribe"
	return a.client.doStream(ctx, http.MethodPost, endpoint, []byte("{}"), headers, a.existingOptions(opts))
}

// DownloadArtifact downloads a protected artifact from downloadURL after verifying
// HTTPS and same-origin against httpBaseURL (or Client.BaseURL), preserving all signed
// query parameters and sending a single Authorization: Bearer header.
func (a *AgentClient) DownloadArtifact(ctx context.Context, downloadURL string, opts ...CallOption) (*ArtifactDownload, error) {
	a.mu.RLock()
	origin := a.httpBaseURL
	if origin == "" {
		origin = a.cardURL
	}
	a.mu.RUnlock()
	if origin == "" {
		origin = a.client.baseURL
	}
	if origin == "" {
		return nil, fmt.Errorf("corgi: no origin URL available to validate artifact download")
	}

	validated, err := ValidateSameOrigin(downloadURL, origin, a.client.allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("corgi: artifact download URL rejected: %w", err)
	}

	if a.project != nil {
		if err := a.guard(true); err != nil {
			return nil, err
		}
		path := validated.Scheme + "://" + validated.Host + validated.EscapedPath()
		projects := validated.Query()["project"]
		if path != a.client.baseURL+"/artifacts/download" || len(projects) != 1 || projects[0] != a.project.Status().ProjectID {
			return nil, fmt.Errorf("corgi: unexpected artifact path")
		}
	}
	data, respHeaders, err := a.client.doBuffered(ctx, http.MethodGet, validated.String(), nil, nil, true, a.existingOptions(opts))
	if err != nil {
		return nil, err
	}

	return &ArtifactDownload{
		Data:               data,
		ContentType:        respHeaders.Get("Content-Type"),
		ContentDisposition: respHeaders.Get("Content-Disposition"),
	}, nil
}

func decodeTaskEnvelope(raw []byte) (*Task, error) {
	var envelope struct {
		Task *Task `json:"task,omitempty"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && envelope.Task != nil {
		return envelope.Task, nil
	}
	var direct Task
	if err := json.Unmarshal(raw, &direct); err == nil && direct.ID != "" {
		return &direct, nil
	}
	return nil, fmt.Errorf("corgi: decode SendMessage response: missing task field")
}
