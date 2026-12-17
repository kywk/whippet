package corgi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// APIError represents an error returned by Corgi Gateway or an A2A 1.0 endpoint.
// It supports both Corgi's {"error":{"code","message"}} shape and A2A REST/JSON-RPC
// error payloads.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RetryAfter time.Duration
	Retryable  bool
	RawBody    string
}

func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "corgi: HTTP %d", e.StatusCode)
	if e.Code != "" {
		fmt.Fprintf(&b, " (%s)", e.Code)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	return b.String()
}

// ParseAPIError parses a non-2xx HTTP response and raw body into a unified *APIError.
// Exported so subpackages (such as sdks/go/admin) share the exact same error model.
func ParseAPIError(resp *http.Response, rawBody []byte) *APIError {
	statusCode := 0
	var retryAfter time.Duration
	if resp != nil {
		statusCode = resp.StatusCode
		retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	}

	raw := strings.TrimSpace(string(rawBody))
	apiErr := &APIError{
		StatusCode: statusCode,
		RetryAfter: retryAfter,
		RawBody:    raw,
	}

	if len(rawBody) > 0 {
		parseErrorPayload(rawBody, apiErr)
	}
	if apiErr.Message == "" {
		if raw != "" && !strings.HasPrefix(raw, "{") {
			apiErr.Message = raw
		} else if statusText := http.StatusText(statusCode); statusText != "" {
			apiErr.Message = statusText
		}
	}

	apiErr.Retryable = isRetryableAPIError(apiErr)
	return apiErr
}

type rawErrorEnvelope struct {
	Error   *rawErrorObject  `json:"error,omitempty"`
	Code    json.RawMessage  `json:"code,omitempty"`
	Status  string           `json:"status,omitempty"`
	Message string           `json:"message,omitempty"`
	Details []rawErrorDetail `json:"details,omitempty"`
}

type rawErrorObject struct {
	Code    json.RawMessage  `json:"code,omitempty"`
	Status  string           `json:"status,omitempty"`
	Message string           `json:"message,omitempty"`
	Details []rawErrorDetail `json:"details,omitempty"`
}

type rawErrorDetail struct {
	Type   string `json:"@type,omitempty"`
	Reason string `json:"reason,omitempty"`
	Domain string `json:"domain,omitempty"`
}

func parseErrorPayload(rawBody []byte, dst *APIError) {
	var env rawErrorEnvelope
	if err := json.Unmarshal(rawBody, &env); err != nil {
		return
	}

	var codeRaw json.RawMessage
	var status, message string
	var details []rawErrorDetail

	if env.Error != nil {
		codeRaw = env.Error.Code
		status = env.Error.Status
		message = env.Error.Message
		details = env.Error.Details
	} else {
		codeRaw = env.Code
		status = env.Status
		message = env.Message
		details = env.Details
	}

	if message != "" {
		dst.Message = message
	}

	// Prefer string code directly (Corgi Gateway format: {"error":{"code":"rate_limited",...}}).
	if len(codeRaw) > 0 {
		var strCode string
		if err := json.Unmarshal(codeRaw, &strCode); err == nil && strCode != "" {
			dst.Code = strCode
			return
		}
		var numCode int
		if err := json.Unmarshal(codeRaw, &numCode); err == nil {
			// Negative JSON-RPC / A2A error codes (e.g. -32602, -32001) are preserved verbatim.
			if numCode < 0 {
				dst.Code = strconv.Itoa(numCode)
				return
			}
			// For google.rpc.Status style bodies, prefer A2A ErrorInfo reason or status string.
			for _, d := range details {
				if d.Reason != "" {
					dst.Code = d.Reason
					return
				}
			}
			if status != "" {
				dst.Code = status
				return
			}
			if numCode != 0 {
				dst.Code = strconv.Itoa(numCode)
				return
			}
		}
	}

	for _, d := range details {
		if d.Reason != "" {
			dst.Code = d.Reason
			return
		}
	}
	if status != "" {
		dst.Code = status
	}
}

func parseRetryAfter(val string) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0
	}
	if secs, err := strconv.Atoi(val); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(val); err == nil {
		d := time.Until(t)
		if d > 0 {
			return d
		}
	}
	return 0
}

func isRetryableAPIError(e *APIError) bool {
	if e == nil {
		return false
	}
	// Never retry A2A invalid params (-32602) or client errors 400/401/403/404/409.
	switch strings.ToLower(e.Code) {
	case "-32602", "budget_exceeded", "cost_budget_exceeded", "budget_limit_exceeded", "subproject_limit_exceeded", "slug_conflict":
		return false
	}
	switch e.StatusCode {
	case http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusConflict:
		return false
	case http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// IsAPIError is a convenience helper to extract *APIError from an error chain.
func IsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}
