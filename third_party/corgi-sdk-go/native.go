package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

var messageIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

type nativeMessage struct {
	ConsumerTools   []ConsumerTool `json:"consumerTools,omitempty"`
	view            *projection
	subproject      bool
	Name            string          `json:"name"`
	BindingID       string          `json:"bindingId"`
	BindingRevision int64           `json:"bindingRevision"`
	MessageID       string          `json:"messageId"`
	ContextID       string          `json:"contextId,omitempty"`
	TaskID          string          `json:"taskId,omitempty"`
	ManifestHash    string          `json:"manifestHash,omitempty"`
	Input           json.RawMessage `json:"input"`
}

type taskPin struct {
	view                       *projection
	name, bindingID, contextID string
	revision                   int64
}

// Check the captured binding again before every HTTP attempt.
func (m *nativeMessage) guard(p *Project) error {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	p.expire()
	if st := p.targets[m.Name]; m.subproject && st.Reason == "agent_not_configured" {
		if st.Error != nil && st.Error.Code == st.Reason {
			return st.Error.clone()
		}
		return &SDKError{Category: "AgentUnavailableError", Code: "agent_not_configured", Message: "agent not configured", AgentName: m.Name, ActionRequired: "admin"}
	}
	if err := p.check(""); err != nil {
		return err
	}
	st := p.targets[m.Name]
	action := "invoke"
	if m.TaskID != "" {
		action = "resume"
		if p.tasks[m.TaskID] != (taskPin{m.view, m.Name, m.BindingID, m.ContextID, m.BindingRevision}) || m.view == nil {
			return versionConflict()
		}
		if m.view != p.activeProjection(m.Name) {
			st = m.view.statuses[m.Name].at(time.Now())
		}
	} else if m.view != p.activeProjection(m.Name) {
		return versionConflict()
	}
	if !st.Available {
		if m.view == p.activeProjection(m.Name) {
			return p.check(m.Name)
		}
		return &AgentUnavailableError{Status: st.clone()}
	}
	if st.BindingID != m.BindingID || st.BindingRevision != m.BindingRevision || m.BindingID == "" || m.BindingRevision < 1 || st.ManifestHash != m.ManifestHash {
		return versionConflict()
	}
	if !slices.Contains(p.result.Permissions.Actions, action) {
		return denied("permission_denied")
	}
	return nil
}

func (a *AgentClient) nativeRequest(req SendMessageRequest, opts []CallOption) (callOptions, []byte, error) {
	co := a.options(opts)
	invalid := configError("invalid_request", "expected a single user text or object and valid message, task and context IDs")
	if !agentName.MatchString(a.alias) {
		return co, nil, invalid
	}
	if !validNativeOptions(co) {
		return co, nil, invalid
	}
	seen := make(map[string]bool)
	for _, tool := range req.ConsumerTools {
		if strings.TrimSpace(tool.Name) == "" || seen[tool.Name] || tool.Execution != "consumer" {
			return co, nil, configError("invalid_request", "expected unique consumer tools")
		}
		seen[tool.Name] = true
	}
	prepared, err := prepareSendRequest(req)
	if err != nil {
		return co, nil, err
	}
	msg := prepared.Message
	if len(msg.Parts) != 1 || msg.Role != RoleUser || req.Configuration != nil || len(req.Metadata)+len(msg.Metadata) > 0 ||
		!messageIDPattern.MatchString(msg.MessageID) || msg.ContextID != "" && !messageIDPattern.MatchString(msg.ContextID) || msg.TaskID != "" && (msg.ContextID == "" || !messageIDPattern.MatchString(msg.TaskID)) {
		return co, nil, invalid
	}
	part := msg.Parts[0]
	if part.URL != "" || part.Raw != nil || part.Filename != "" || part.MediaType != "" || len(part.Metadata) != 0 || part.Data != nil && part.Text != "" {
		return co, nil, invalid
	}
	var input any = part.Text
	if part.Data != nil {
		input = part.Data
	}
	raw, err := json.Marshal(input)
	if err != nil || raw[0] != '{' && raw[0] != '"' {
		return co, nil, invalid
	}
	p := a.project
	p.c.mu.Lock()
	p = p.root()
	st := p.targets[a.alias]
	view := p.activeProjection(a.alias)
	if msg.TaskID != "" {
		pin, ok := p.tasks[msg.TaskID]
		if !ok || pin.name != a.alias || pin.contextID != msg.ContextID {
			p.c.mu.Unlock()
			return co, nil, versionConflict()
		}
		view = pin.view
		st.BindingID, st.BindingRevision, st.ManifestHash = pin.bindingID, pin.revision, view.declaration.manifest.ManifestHash
	}
	m := &nativeMessage{ConsumerTools: req.ConsumerTools, view: view, subproject: p.result != nil && p.result.ParentProjectID != nil,
		Name: a.alias, BindingID: st.BindingID, BindingRevision: st.BindingRevision,
		ManifestHash: st.ManifestHash, MessageID: msg.MessageID,
		ContextID: msg.ContextID, TaskID: msg.TaskID, Input: raw,
	}
	p.c.mu.Unlock()
	co.native = m
	body, err := json.Marshal(m)
	return co, body, err
}

func invalidTask() error {
	return &SDKError{Category: "ExecutionError", Code: "invalid_response", Message: "invalid native task"}
}

func validNativeOptions(co callOptions) bool {
	for _, key := range []string{"Authorization", "Content-Type", "Accept", "A2A-Version"} {
		if _, ok := co.headers[http.CanonicalHeaderKey(key)]; ok {
			return false
		}
	}
	return co.tokenProvider == nil
}

func decodeNativeTask(raw []byte, taskID, contextID string) (*Task, error) {
	var out struct {
		TaskID, ContextID string
		Status            TaskState
		Output            any
		ExecutionReceipt  *ExecutionReceipt
		ToolCall          *ToolCall
	}
	if json.Unmarshal(raw, &out) != nil || !messageIDPattern.MatchString(out.TaskID) || !messageIDPattern.MatchString(out.ContextID) || out.Status == "" ||
		taskID != "" && out.TaskID != taskID || contextID != "" && out.ContextID != contextID {
		return nil, invalidTask()
	}
	switch out.Output.(type) {
	case nil, string, map[string]any:
	default:
		return nil, invalidTask()
	}
	if r := out.ExecutionReceipt; r != nil && !r.validFor(out.TaskID) {
		return nil, invalidTask()
	}
	if call := out.ToolCall; call != nil && (out.Status != "input_required" || call.ToolCallID == "" || call.Name == "" || call.Arguments == nil) {
		return nil, invalidTask()
	}
	return &Task{ID: out.TaskID, ContextID: out.ContextID, Status: TaskStatus{State: out.Status}, Output: out.Output, ExecutionReceipt: out.ExecutionReceipt, ToolCall: out.ToolCall}, nil
}

// A stream must stay on the task and context established by its first event.
func (m *nativeMessage) decode(p *Project, raw []byte) (*Task, error) {
	out, err := decodeNativeTask(raw, m.TaskID, m.ContextID)
	if err != nil {
		return nil, err
	}
	pin := taskPin{m.view, m.Name, m.BindingID, out.ContextID, m.BindingRevision}
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	if p.ctx.Err() != nil {
		return nil, context.Canceled
	}
	if prior, ok := p.tasks[out.ID]; ok && prior != pin {
		return nil, versionConflict()
	}
	m.TaskID, m.ContextID = out.ID, out.ContextID
	if out.Status.State.IsTerminal() {
		delete(p.tasks, out.ID)
	} else if st := p.targets[m.Name]; !m.subproject || st.BindingID == m.BindingID && st.BindingRevision == m.BindingRevision {
		if p.tasks == nil {
			p.tasks = make(map[string]taskPin)
		}
		p.tasks[out.ID] = pin
	}
	return out, nil
}

func nativeError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var sdk *SDKError
	if errors.As(err, &sdk) {
		return err
	}
	if _, ok := IsAPIError(err); ok {
		return errors.Join(controlError(ctx, err, "ExecutionError"), err)
	}
	var agent *AgentUnavailableError
	var project *ProjectUnavailableError
	var reason string
	switch {
	case errors.As(err, &agent):
		reason = agent.Status.Reason
	case errors.As(err, &project):
		reason = project.Status.Reason
	default:
		return controlError(ctx, err, "ExecutionError")
	}
	if reason == "" || reason == "not_ready" {
		reason = "unassigned"
	}
	problem := &SDKError{Code: reason, Message: "binding unavailable"}
	problem.classify("AgentUnavailableError")
	return errors.Join(problem, err)
}

func (a *AgentClient) nativeSend(ctx context.Context, req SendMessageRequest, opts []CallOption) (*Task, error) {
	co, body, err := a.nativeRequest(req, opts)
	if err != nil {
		return nil, err
	}
	headers := http.Header{"Content-Type": {MediaTypeJSON}, "Accept": {MediaTypeJSON}}
	data, _, err := a.client.doBuffered(ctx, http.MethodPost, a.project.base()+"/messages:send", body, headers, !co.native.subproject, co)
	if err != nil {
		return nil, nativeError(ctx, err)
	}
	return co.native.decode(a.project, data)
}

func (a *AgentClient) nativeStream(ctx context.Context, req SendMessageRequest, opts []CallOption) (*EventStream, error) {
	co, body, err := a.nativeRequest(req, opts)
	if err != nil {
		return nil, err
	}
	headers := http.Header{"Content-Type": {MediaTypeJSON}, "Accept": {MediaTypeSSE}}
	stream, err := a.client.doStream(ctx, http.MethodPost, a.project.base()+"/messages:stream", body, headers, co)
	if err != nil {
		return nil, nativeError(ctx, err)
	}
	stream.native = func(raw []byte) (*Task, error) { return co.native.decode(a.project, raw) }
	return stream, nil
}
