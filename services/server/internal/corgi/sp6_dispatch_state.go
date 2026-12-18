package corgi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
)

// AA-13 dispatch to a Corgi subproject. The pieces here are pure: the progress
// record kept in dispatch_attempts.progress, the two task-state vocabularies
// (native and A2A, kept apart on purpose) and the Invoke error classification.

// Gaps recorded in AA-04 (corgi-sp6-findings §6). A path blocked by a gap
// answers with BlockedError and never falls back to a guessed route.
const (
	GapG1 = "G1" // unknown send with no task ID
	GapG3 = "G3" // no tool consumption / resource lease path for subproject tasks
	GapG4 = "G4" // no verifiable executing-instance mapping or secret channel
)

// Stable reason codes. They are public: they reach Run errors, the audit trail
// and the query view, never raw upstream text.
const (
	ReasonTaskQueryBlocked   = "corgi_task_query_blocked"
	ReasonToolsBlocked       = "corgi_tools_unavailable"
	ReasonCredentialsBlocked = "corgi_credentials_unavailable"
	ReasonEvidenceBlocked    = "corgi_evidence_unavailable"
	ReasonNoSubproject       = "no_subproject"
	ReasonPrincipal          = "principal_mismatch"
	ReasonAssignmentChanged  = "assignment_changed"
	ReasonGrantRevoked       = "grant_revoked"
	ReasonBindingChanged     = "binding_changed"
	ReasonBudget             = "task_budget_exhausted"
	ReasonPrice              = "task_price_unavailable"
	ReasonRejected           = "gateway_rejected"
	ReasonUnavailable        = "requirement_unavailable"
	ReasonNoAccess           = "no_access"
	ReasonOutputInvalid      = "output_invalid"
	ReasonTimedOut           = "deadline_exceeded"
	ReasonWrongSource        = "wrong_source"
)

// BlockedError is the explicit answer for a path that Corgi cannot serve yet.
type BlockedError struct{ Gap, Reason string }

func (e *BlockedError) Error() string {
	return fmt.Sprintf("corgi: %s blocked by gap %s", e.Reason, e.Gap)
}

// IsBlocked reports the gap and reason of a BlockedError.
func IsBlocked(err error) (*BlockedError, bool) {
	var b *BlockedError
	if errors.As(err, &b) {
		return b, true
	}
	return nil, false
}

// Phase is Whippet's own progress marker for a Corgi attempt. It is not a Corgi
// state: native and A2A states are converted into it by separate functions.
type Phase string

const (
	PhasePrepared      Phase = "prepared"       // attempt and messageId stored, nothing sent
	PhaseSending       Phase = "sending"        // the request may be on the wire
	PhaseRetryWait     Phase = "retry_wait"     // 429: same messageId after RetryAt
	PhaseUnknown       Phase = "unknown_result" // send outcome unknown; replay needs the original binding
	PhaseReconciling   Phase = "reconciling"    // unknown and cannot be settled (binding moved / G1)
	PhaseAccepted      Phase = "accepted"       // taskId known, not terminal
	PhaseInputRequired Phase = "input_required"
	PhaseAuthRequired  Phase = "auth_required"
	PhaseCompleted     Phase = "completed"
	PhaseFailed        Phase = "failed"
	PhaseCancelled     Phase = "cancelled"
	PhaseRejected      Phase = "rejected"
	PhaseRefused       Phase = "refused" // Whippet refused before sending
)

func (p Phase) Terminal() bool {
	switch p {
	case PhaseCompleted, PhaseFailed, PhaseCancelled, PhaseRejected, PhaseRefused:
		return true
	}
	return false
}

// Executor records unverified receipt metadata only. It grants no authority.
type Executor struct {
	NodeID       string `json:"nodeId,omitempty"`
	AttemptID    string `json:"attemptId,omitempty"`
	ResultDigest string `json:"resultDigest,omitempty"`
	Verified     bool   `json:"verified"`
	Gap          string `json:"gap,omitempty"`
}

// Progress is stored under {"corgi": ...} in dispatch_attempts.progress.
type Progress struct {
	Requirement       string     `json:"requirement"`
	MessageID         string     `json:"messageId"`
	Phase             Phase      `json:"phase"`
	SourceID          string     `json:"sourceId"`
	SourceVersion     int        `json:"sourceVersion"`
	LinkID            string     `json:"linkId,omitempty"`
	ProjectID         string     `json:"projectId,omitempty"`
	ExternalProjectID string     `json:"externalProjectId,omitempty"`
	BindingID         string     `json:"bindingId,omitempty"`
	BindingRevision   int64      `json:"bindingRevision,omitempty"`
	TaskID            string     `json:"taskId,omitempty"`
	ContextID         string     `json:"contextId,omitempty"`
	NativeState       string     `json:"nativeState,omitempty"`
	A2AState          string     `json:"a2aState,omitempty"`
	Reason            string     `json:"reason,omitempty"`
	Gap               string     `json:"gap,omitempty"`
	TraceID           string     `json:"traceId,omitempty"`
	HTTPStatus        int        `json:"httpStatus,omitempty"`
	RetryAt           *time.Time `json:"retryAt,omitempty"`
	Sends             int        `json:"sends,omitempty"`
	// Exposed: a request may have been accepted by Corgi (set before sending,
	// cleared when Corgi definitely refused it).
	Exposed      bool            `json:"exposed,omitempty"`
	CancelIntent string          `json:"cancelIntent,omitempty"`
	Input        json.RawMessage `json:"input,omitempty"`
	Executor     Executor        `json:"executor"`
}

// ---- state vocabularies ------------------------------------------------------

// NativePhase converts a state from the native Gateway task envelope
// (messages:send), which is lower case ("working", "completed", ...).
func NativePhase(state string) (Phase, bool) {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "cancelling", "submitted", "queued", "pending", "working", "running", "dispatched":
		return PhaseAccepted, true
	case "input_required", "input-required":
		return PhaseInputRequired, true
	case "auth_required", "auth-required":
		return PhaseAuthRequired, true
	case "completed", "succeeded":
		return PhaseCompleted, true
	case "failed":
		return PhaseFailed, true
	case "canceled", "cancelled":
		return PhaseCancelled, true
	case "rejected":
		return PhaseRejected, true
	}
	return "", false
}

// A2APhase converts an A2A 1.0 TASK_STATE_* value. Independent A2A tasks use it;
// the native converter never accepts these names and vice versa.
func A2APhase(state corgisdk.TaskState) (Phase, bool) {
	switch state {
	case corgisdk.TaskStateSubmitted, corgisdk.TaskStateWorking:
		return PhaseAccepted, true
	case corgisdk.TaskStateInputRequired:
		return PhaseInputRequired, true
	case corgisdk.TaskStateAuthRequired:
		return PhaseAuthRequired, true
	case corgisdk.TaskStateCompleted:
		return PhaseCompleted, true
	case corgisdk.TaskStateFailed:
		return PhaseFailed, true
	case corgisdk.TaskStateCanceled:
		return PhaseCancelled, true
	case corgisdk.TaskStateRejected:
		return PhaseRejected, true
	}
	return "", false
}

// taskPhase picks the vocabulary by the shape of the state string. An unknown
// state is not a success: it keeps the attempt in the accepted (non-terminal)
// phase and records the raw value for diagnosis.
func taskPhase(state string) (native, a2a string, phase Phase) {
	if strings.HasPrefix(state, "TASK_STATE_") {
		p, ok := A2APhase(corgisdk.TaskState(state))
		if !ok {
			return "", state, PhaseAccepted
		}
		return "", state, p
	}
	p, ok := NativePhase(state)
	if !ok {
		return state, "", PhaseAccepted
	}
	return state, "", p
}

// ---- Invoke error classification --------------------------------------------

// Outcome kinds of one send.
const (
	sendNotSent  = "not_sent" // SDK refused before any request (binding moved, agent unavailable)
	sendRejected = "rejected" // Gateway answered 4xx: never resend
	sendRetry    = "retry"    // 429: same messageId after Retry-After
	sendUnknown  = "unknown"  // transport error or 5xx: the request may have been accepted
)

type sendFailure struct {
	Kind       string
	Reason     string
	TraceID    string
	HTTPStatus int
	RetryAfter time.Duration
}

func classifySend(err error) sendFailure {
	var f sendFailure
	var api *corgisdk.APIError
	var sdk *corgisdk.SDKError
	hasAPI, hasSDK := errors.As(err, &api), errors.As(err, &sdk)
	code := ""
	if hasSDK {
		f.HTTPStatus, f.TraceID, code = sdk.HTTPStatus, sdk.TraceID, sdk.Code
		if sdk.RetryAfter > 0 {
			f.RetryAfter = time.Duration(sdk.RetryAfter) * time.Second
		}
	}
	if hasAPI {
		if f.HTTPStatus == 0 {
			f.HTTPStatus = api.StatusCode
		}
		if api.RetryAfter > f.RetryAfter {
			f.RetryAfter = api.RetryAfter
		}
		if api.Code != "" && (code == "" || code == "permission_denied" || code == "revision_conflict") {
			code = api.Code
		}
	}
	switch {
	case code == "task_action_denied" || code == "task_not_found" || code == "task_binding_changed" || code == "task_project_transferred" || code == "project_inaccessible":
		f.Kind, f.Reason = sendRejected, code
	case code == ReasonBudget:
		f.Kind, f.Reason = sendRejected, ReasonBudget
	case code == ReasonPrice:
		f.Kind, f.Reason = sendRejected, ReasonPrice
	case f.HTTPStatus == 429:
		f.Kind, f.Reason = sendRetry, "rate_limited"
	case f.HTTPStatus >= 500 || (f.HTTPStatus == 0 && (!hasSDK || code == "transport_error" || code == "")):
		f.Kind, f.Reason = sendUnknown, "unknown_result"
	case f.HTTPStatus == 0:
		// The SDK stopped before sending: version_conflict, unassigned, binding_disabled...
		f.Kind, f.Reason = sendNotSent, ReasonBindingChanged
		if code != "version_conflict" && code != "binding_conflict" {
			f.Reason = ReasonUnavailable
		}
	default:
		f.Kind, f.Reason = sendRejected, ReasonRejected
	}
	return f
}
