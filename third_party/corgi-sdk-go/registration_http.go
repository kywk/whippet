package corgi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"net/http"
	"time"
	"unicode/utf8"
)

func (e *SDKError) classify(fallback string) {
	e.Category = fallback
	switch e.Code {
	case "unauthenticated", "credential_suspended", "key_invalid", "key_expired":
		e.Category = "AuthenticationError"
	case "forbidden", "permission_denied", "access_client_mismatch", "not_found", "project_inaccessible", "project_suspended":
		e.Category = "AuthorizationError"
	case "revision_conflict", "version_conflict", "version_mismatch", "binding_conflict", "evidence_expired", "idempotency_conflict":
		e.Category = "VersionConflictError"
	case "rate_limited", "quota_exceeded":
		e.Category = "RateLimitError"
	case "transport_error":
		e.Category = "TransportError"
	case "pending_review", "changes_requested", "rejected":
		e.Category = "ApprovalRequiredError"
	case "agent_offline", "online_unknown":
		e.Category = "AgentOfflineError"
	case "agent_not_configured", "unassigned", "dependency_unavailable", "runtime_unavailable", "binding_disabled", "resource_revoked":
		e.Category = "AgentUnavailableError"
	}
}

func controlError(ctx context.Context, err error, category string) *SDKError {
	api, ok := IsAPIError(err)
	if !ok {
		return &SDKError{Category: "TransportError", Code: "transport_error", Message: "control request failed", Retryable: errors.Is(err, context.DeadlineExceeded) || isTransientNetError(ctx, err)}
	}
	var envelope struct {
		Error struct {
			SDKError
			Retryable *bool
		}
	}
	_ = json.Unmarshal([]byte(api.RawBody), &envelope)
	e := envelope.Error.SDKError
	e.HTTPStatus = api.StatusCode
	if e.Code == "" {
		e.Code = map[int]string{401: "unauthenticated", 403: "permission_denied", 404: "not_found", 409: "revision_conflict", 429: "rate_limited", 502: "transport_error", 503: "transport_error", 504: "transport_error"}[api.StatusCode]
		if e.Code == "" {
			e.Code = "invalid_response"
		}
	}
	if e.Message == "" {
		e.Message = http.StatusText(api.StatusCode)
	}
	e.classify(category)
	if api.StatusCode == 401 {
		e.Category = "AuthenticationError"
	}
	e.Retryable = api.Retryable && (envelope.Error.Retryable == nil || *envelope.Error.Retryable)
	e.RetryAfter = max(e.RetryAfter, int(math.Ceil(api.RetryAfter.Seconds())))
	return &e
}

// Each attempt gets its own deadline. Backoff and the whole operation share
// the caller's context, including cancellation during Retry-After.
func (c *Connection) post(ctx context.Context, path string, body []byte, out any, category string, attempts int) error {
	delay := c.opts.InitialBackoff
	headers := http.Header{"Accept": {MediaTypeJSON}, "Content-Type": {MediaTypeJSON}}
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		c.expireKey()
		invalid := c.invalid
		c.mu.Unlock()
		if invalid {
			return &SDKError{Category: "AuthenticationError", Code: "key_invalid", Message: "invalid credential"}
		}
		check, cancel := context.WithTimeout(ctx, c.opts.CheckTimeout)
		start := time.Now()
		data, header, err := c.client.doBuffered(check, http.MethodPost, c.client.baseURL+path, body, headers, false, callOptions{})
		if check.Err() != nil {
			err = check.Err()
		}
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			if h, ok := out.(*PlanResult); ok {
				h.timing = newTiming(start, header)
			}
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.UseNumber()
			if _, err := jsonTree(decoder, 0); err != nil || !utf8.Valid(data) || json.Unmarshal(data, out) != nil || !pairedSurrogates(data) {
				return &SDKError{Category: category, Code: "invalid_response", Message: "invalid control response"}
			}
			return nil
		}
		problem := controlError(ctx, err, category)
		if !problem.Retryable || attempt >= attempts {
			return problem
		}
		wait := min(time.Duration(float64(delay)*(0.9+0.2*rand.Float64())), c.opts.MaxBackoff)
		if err = sleepWithContext(ctx, max(wait, seconds(problem.RetryAfter))); err != nil {
			return err
		}
		delay = min(2*delay, c.opts.MaxBackoff)
	}
}
