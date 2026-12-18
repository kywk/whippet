package corgi

import "time"

// A2A 1.0 protocol constants.
const (
	A2AProtocolVersion = "1.0"
	A2AHTTPBinding     = "HTTP+JSON"
	MediaTypeA2AJSON   = "application/a2a+json"
	MediaTypeJSON      = "application/json"
	MediaTypeSSE       = "text/event-stream"

	RoleUser  = "ROLE_USER"
	RoleAgent = "ROLE_AGENT"
)

// TaskState represents the lifecycle state of an A2A 1.0 Task.
type TaskState string

const (
	TaskStateUnspecified   TaskState = "TASK_STATE_UNSPECIFIED"
	TaskStateSubmitted     TaskState = "TASK_STATE_SUBMITTED"
	TaskStateWorking       TaskState = "TASK_STATE_WORKING"
	TaskStateInputRequired TaskState = "TASK_STATE_INPUT_REQUIRED"
	TaskStateAuthRequired  TaskState = "TASK_STATE_AUTH_REQUIRED"
	TaskStateCompleted     TaskState = "TASK_STATE_COMPLETED"
	TaskStateFailed        TaskState = "TASK_STATE_FAILED"
	TaskStateCanceled      TaskState = "TASK_STATE_CANCELED"
	TaskStateRejected      TaskState = "TASK_STATE_REJECTED"
)

// IsInProgress reports whether the task is still queued or running and should be polled.
func (s TaskState) IsInProgress() bool {
	return s == TaskStateSubmitted || s == TaskStateWorking || s == "queued" || s == "working" || s == "cancelling"
}

// IsInterrupted reports whether the task is paused waiting for user input or authorization.
func (s TaskState) IsInterrupted() bool {
	return s == TaskStateInputRequired || s == TaskStateAuthRequired || s == "input_required" || s == "auth_required"
}

// IsTerminal reports whether the task has reached a final state.
func (s TaskState) IsTerminal() bool {
	switch s {
	case TaskStateCompleted, TaskStateFailed, TaskStateCanceled, TaskStateRejected, "completed", "failed", "canceled", "rejected":
		return true
	default:
		return false
	}
}

// AgentCatalogItem is a single published agent entry returned by the project catalog.
type AgentCatalogItem struct {
	Alias   string `json:"alias"`
	CardURL string `json:"card_url"`
}

// AgentListPage is a paginated response from the project catalog.
type AgentListPage struct {
	Items      []AgentCatalogItem `json:"items"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

// AgentCard describes an A2A 1.0 published agent discovered via /.well-known/agent-card.json.
type AgentCard struct {
	Name                 string                      `json:"name"`
	Description          string                      `json:"description,omitempty"`
	Version              string                      `json:"version,omitempty"`
	SupportedInterfaces  []AgentInterface            `json:"supportedInterfaces,omitempty"`
	Capabilities         AgentCapabilities           `json:"capabilities,omitempty"`
	DefaultInputModes    []string                    `json:"defaultInputModes,omitempty"`
	DefaultOutputModes   []string                    `json:"defaultOutputModes,omitempty"`
	Skills               []AgentSkill                `json:"skills,omitempty"`
	SecuritySchemes      map[string]any              `json:"securitySchemes,omitempty"`
	SecurityRequirements []map[string][]string       `json:"securityRequirements,omitempty"`
}

// AgentInterface describes a transport binding advertised in an AgentCard.
type AgentInterface struct {
	URL             string `json:"url"`
	ProtocolBinding string `json:"protocolBinding"`
	ProtocolVersion string `json:"protocolVersion"`
}

// AgentCapabilities describes optional features supported by the agent.
type AgentCapabilities struct {
	Streaming         bool `json:"streaming,omitempty"`
	PushNotifications bool `json:"pushNotifications,omitempty"`
}

// AgentSkill describes a capability exposed by an agent.
type AgentSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// SendMessageRequest is the payload for POST /message:send and POST /message:stream.
type SendMessageRequest struct {
	ConsumerTools []ConsumerTool     `json:"-"` // Only sent by native messages:send and messages:stream.
	Message       Message            `json:"message"`
	Configuration *SendMessageConfig `json:"configuration,omitempty"`
	Metadata      map[string]any     `json:"metadata,omitempty"`
}

// SendMessageConfig controls send behavior such as immediate return or accepted output modes.
type SendMessageConfig struct {
	ReturnImmediately   bool     `json:"returnImmediately,omitempty"`
	AcceptedOutputModes []string `json:"acceptedOutputModes,omitempty"`
	HistoryLength       *int     `json:"historyLength,omitempty"`
}

// Message represents an A2A 1.0 message sent to or from an agent.
type Message struct {
	MessageID string         `json:"messageId"`
	ContextID string         `json:"contextId,omitempty"`
	TaskID    string         `json:"taskId,omitempty"`
	Role      string         `json:"role"`
	Parts     []Part         `json:"parts"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// Part represents a single content item in a Message or Artifact.
type Part struct {
	Text      string         `json:"text,omitempty"`
	Data      any            `json:"data,omitempty"`
	URL       string         `json:"url,omitempty"`
	Raw       []byte         `json:"raw,omitempty"`
	Filename  string         `json:"filename,omitempty"`
	MediaType string         `json:"mediaType,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// NewDataPart constructs a structured JSON data part.
func NewDataPart(data any) Part {
	return Part{Data: data}
}

// NewTextPart constructs a plain text part.
func NewTextPart(text string) Part {
	return Part{Text: text}
}

// Task exposes native taskId, status and output as ID, Status.State and Output.
// Independent A2A tasks use the standard task fields.
type Task struct {
	ExecutionReceipt *ExecutionReceipt `json:"executionReceipt,omitempty"`
	ToolCall         *ToolCall         `json:"toolCall,omitempty"`
	Output           any               `json:"output,omitempty"`
	ID               string            `json:"id"`
	ContextID        string            `json:"contextId,omitempty"`
	Status           TaskStatus        `json:"status"`
	Artifacts        []Artifact        `json:"artifacts,omitempty"`
	History          []Message         `json:"history,omitempty"`
	Metadata         map[string]any    `json:"metadata,omitempty"`
}

// TaskStatus captures the current state, optional message, and update timestamp of a Task.
type TaskStatus struct {
	State     TaskState  `json:"state"`
	Message   *Message   `json:"message,omitempty"`
	Timestamp *time.Time `json:"timestamp,omitempty"`
}

// Artifact represents a structured or file output produced by a Task.
type Artifact struct {
	ArtifactID  string         `json:"artifactId,omitempty"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Parts       []Part         `json:"parts,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// TaskStatusUpdateEvent is emitted over SSE when a task's status changes.
type TaskStatusUpdateEvent struct {
	TaskID    string         `json:"taskId"`
	ContextID string         `json:"contextId,omitempty"`
	Status    TaskStatus     `json:"status"`
	Final     bool           `json:"final,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// TaskArtifactUpdateEvent is emitted over SSE when an artifact chunk or full artifact is produced.
type TaskArtifactUpdateEvent struct {
	TaskID    string         `json:"taskId"`
	ContextID string         `json:"contextId,omitempty"`
	Artifact  *Artifact      `json:"artifact"`
	Append    bool           `json:"append,omitempty"`
	LastChunk bool           `json:"lastChunk,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// StreamEvent represents a single decoded event from an A2A 1.0 SSE stream.
// Exactly one of Task, StatusUpdate, ArtifactUpdate, or Message is non-nil.
type StreamEvent struct {
	Task           *Task                    `json:"task,omitempty"`
	StatusUpdate   *TaskStatusUpdateEvent   `json:"statusUpdate,omitempty"`
	ArtifactUpdate *TaskArtifactUpdateEvent `json:"artifactUpdate,omitempty"`
	Message        *Message                 `json:"message,omitempty"`
}

// ListTasksQuery specifies optional query filters for GET /tasks.
type ListTasksQuery struct {
	ContextID            string
	Status               TaskState
	PageSize             int
	PageToken            string
	HistoryLength        *int
	StatusTimestampAfter *time.Time
	IncludeArtifacts     bool
}

// ListTasksResponse is the paginated response from GET /tasks.
type ListTasksResponse struct {
	Tasks         []Task `json:"tasks"`
	NextPageToken string `json:"nextPageToken,omitempty"`
	PageSize      int    `json:"pageSize,omitempty"`
	TotalSize     int    `json:"totalSize,omitempty"`
}

// ArtifactDownload holds the bytes and HTTP metadata of a downloaded artifact.
type ArtifactDownload struct {
	Data               []byte
	ContentType        string
	ContentDisposition string
}
