package modelchannel

import (
	"errors"
	"fmt"
)

// Kind classifies a failure so management UIs can point at the layer at fault.
type Kind string

const (
	KindProtocol            Kind = "protocol"         // wrong path, malformed request or response shape
	KindCredential          Kind = "credential"       // 401/403
	KindModel               Kind = "model"            // unknown model
	KindToolUnsupported     Kind = "tool_unsupported" // endpoint/model cannot call tools
	KindTimeout             Kind = "timeout"          // deadline exceeded
	KindEndpointNotApproved Kind = "endpoint_not_approved"
	KindRedirect            Kind = "redirect" // upstream answered 3xx; never followed
	KindUnavailable         Kind = "unavailable"
	KindRateLimited         Kind = "rate_limited"
	KindInvalidResponse     Kind = "invalid_response" // inspection rejected the reply
	KindBudget              Kind = "budget"
	KindInvalidRequest      Kind = "invalid_request"
)

// Error carries only a classification and the upstream status. It never holds
// an upstream body or the key.
type Error struct {
	Kind   Kind
	Status int
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("model channel: %s (upstream %d)", e.Kind, e.Status)
	}
	return "model channel: " + string(e.Kind)
}

// KindOf returns the classification of err, or KindUnavailable.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindUnavailable
}
