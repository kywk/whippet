package corgi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	corgisdk "github.com/whippet/corgi/sdks/go"
)

// Operations without a safe fallback.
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
	ReasonBudget             = "task_budget_exhausted"
	ReasonPrice              = "task_price_unavailable"
	ReasonRejected           = "gateway_rejected"
	ReasonUnavailable        = "alias_unavailable"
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

// Phase tracks the Whippet attempt independently of its remote A2A state.
type Phase string

const (
	PhasePrepared      Phase = "prepared"       // attempt and messageId stored, nothing sent
	PhaseSending       Phase = "sending"        // the request may be on the wire
	PhaseRetryWait     Phase = "retry_wait"     // 429: same messageId after RetryAt
	PhaseUnknown       Phase = "unknown_result" // send outcome unknown
	PhaseReconciling   Phase = "reconciling"    // unknown and cannot be settled (G1)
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

// Executor records verified receipt metadata only. It grants no authority.
type Executor struct {
	NodeID       string `json:"nodeId,omitempty"`
	AttemptID    string `json:"attemptId,omitempty"`
	ResultDigest string `json:"resultDigest,omitempty"`
	Verified     bool   `json:"verified"`
	Gap          string `json:"gap,omitempty"`
}

// Progress is stored under {"corgi": ...} in dispatch_attempts.progress.
type Progress struct {
	Alias             string     `json:"alias"`
	MessageID         string     `json:"messageId"`
	Phase             Phase      `json:"phase"`
	SourceID          string     `json:"sourceId"`
	SourceVersion     int        `json:"sourceVersion"`
	LinkID            string     `json:"linkId,omitempty"`
	ProjectID         string     `json:"projectId,omitempty"`
	ExternalProjectID string     `json:"externalProjectId,omitempty"`
	TaskID            string     `json:"taskId,omitempty"`
	ContextID         string     `json:"contextId,omitempty"`
	A2AState          string     `json:"a2aState,omitempty"`
	Reason            string     `json:"reason,omitempty"`
	Gap               string     `json:"gap,omitempty"`
	TraceID           string     `json:"traceId,omitempty"`
	HTTPStatus        int        `json:"httpStatus,omitempty"`
	RetryAt           *time.Time `json:"retryAt,omitempty"`
	Sends             int        `json:"sends,omitempty"`
	// Exposed: a request may have been accepted by Corgi (set before sending,
	// cleared when Corgi definitely refused it).
	Exposed        bool              `json:"exposed,omitempty"`
	Binding        *ExecutionBinding `json:"binding,omitempty"`
	Stop           StopCheck         `json:"stop"`
	CancelLookup   bool              `json:"cancelLookup,omitempty"`
	CancelAccepted bool              `json:"cancelAccepted,omitempty"`
	CancelIntent   string            `json:"cancelIntent,omitempty"`
	Input          json.RawMessage   `json:"input,omitempty"`
	Executor       Executor          `json:"executor"`
}

func A2APhase(state string) (Phase, bool) {
	switch state {
	case "TASK_STATE_SUBMITTED", "TASK_STATE_WORKING":
		return PhaseAccepted, true
	case "TASK_STATE_INPUT_REQUIRED":
		return PhaseInputRequired, true
	case "TASK_STATE_AUTH_REQUIRED":
		return PhaseAuthRequired, true
	case "TASK_STATE_COMPLETED":
		return PhaseCompleted, true
	case "TASK_STATE_FAILED":
		return PhaseFailed, true
	case "TASK_STATE_CANCELED":
		return PhaseCancelled, true
	case "TASK_STATE_REJECTED":
		return PhaseRejected, true
	}
	return "", false
}

// Outcome kinds of one send.
const (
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
	u := classify(err)
	f.HTTPStatus, f.TraceID, f.RetryAfter = u.status, u.trace, u.retryAfter
	var api *corgisdk.ProblemDetail
	code := ""
	if errors.As(err, &api) {
		code = str(api.Body, "code")
		if code == "" {
			code = api.Type[strings.LastIndex(api.Type, "/")+1:]
		}
	}
	switch {
	case code == "task_action_denied" || code == "task_not_found" || code == "task_project_transferred" || code == "project_inaccessible":
		f.Kind, f.Reason = sendRejected, code
	case code == ReasonBudget:
		f.Kind, f.Reason = sendRejected, ReasonBudget
	case code == ReasonPrice:
		f.Kind, f.Reason = sendRejected, ReasonPrice
	case f.HTTPStatus == 429:
		f.Kind, f.Reason = sendRetry, "rate_limited"
	case f.HTTPStatus >= 500 || f.HTTPStatus < 400:
		f.Kind, f.Reason = sendUnknown, "unknown_result"
	default:
		f.Kind, f.Reason = sendRejected, ReasonRejected
	}
	return f
}
