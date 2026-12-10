// Package agentgateway implements the Whippet backend's Gateway consumer transport.
package agentgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	base string
	key  string
	http *http.Client
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

func ValidID(id string) bool { return identifier.MatchString(id) }

// deploymentURL accepts HTTPS or a loopback HTTP fixture and rejects embedded
// credentials, query strings and fragments.
func deploymentURL(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid agent gateway configuration")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, errors.New("agent gateway requires HTTPS or loopback HTTP")
	}
	return u, nil
}

// New accepts the Gateway origin or a reverse-proxy prefix, without /v1.
func New(base, projectKey string) (*Client, error) {
	u, err := deploymentURL(base)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(projectKey) == "" {
		return nil, errors.New("invalid agent gateway configuration")
	}
	return &Client{strings.TrimRight(u.String(), "/") + "/v1", projectKey, &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

type Submission struct {
	Target         Target          `json:"target"`
	Input          json.RawMessage `json:"input"`
	IdempotencyKey string          `json:"idempotency_key"`
}

type Target struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type PublishedTarget struct {
	Target
	Strategy string `json:"strategy,omitempty"`
}

type TargetsResponse struct {
	PublicationRevision int64             `json:"publication_revision"`
	Targets             []PublishedTarget `json:"targets"`
}

func (c *Client) Targets(ctx context.Context, user string) (TargetsResponse, error) {
	var out TargetsResponse
	err := c.call(ctx, user, http.MethodGet, "/targets", nil, &out)
	return out, err
}

type Task struct {
	AgentID     string   `json:"agent_id"`
	ID          string   `json:"task_id"`
	ProjectID   string   `json:"project_id"`
	WorkspaceID string   `json:"workspace_id"`
	UserID      string   `json:"user_id"`
	Status      string   `json:"status"`
	Reason      string   `json:"reason_code"`
	ResultRef   string   `json:"result_ref"`
	Capability  string   `json:"capability"`
	Attempt     *Attempt `json:"attempt"`
}

type Attempt struct {
	ID        string    `json:"attempt_id"`
	NodeID    string    `json:"node_id"`
	Version   int64     `json:"lease_version"`
	ExpiresAt time.Time `json:"expires_at"`
}

type TaskLookup struct {
	Task     Task           `json:"task"`
	Dispatch *DispatchTrace `json:"dispatch,omitempty"`
}

type DispatchTrace struct {
	Target                Target            `json:"target"`
	PublicationRevision   int64             `json:"publication_revision"`
	CandidateAgentIDs     []string          `json:"candidate_agent_ids"`
	Skipped               []DispatchSkip    `json:"skipped"`
	Attempts              []DispatchAttempt `json:"attempts"`
	PendingReconciliation bool              `json:"pending_reconciliation"`
}

type DispatchSkip struct {
	AgentID    string `json:"agent_id"`
	ReasonCode string `json:"reason_code"`
}

type DispatchAttempt struct {
	AttemptID             string `json:"attempt_id"`
	AgentID               string `json:"agent_id"`
	ProviderID            string `json:"provider_id"`
	ModelID               string `json:"model_id"`
	ModelVersion          int64  `json:"model_version"`
	CompanyRevision       int64  `json:"company_revision"`
	AssignmentRevision    int64  `json:"assignment_revision"`
	PolicyVersion         int64  `json:"policy_version"`
	Outcome               string `json:"outcome"`
	ReasonCode            string `json:"reason_code,omitempty"`
	PendingReconciliation bool   `json:"pending_reconciliation"`
}

type TaskResult struct {
	ResultRef    string `json:"result_ref"`
	Output       string `json:"output"`
	OutputSHA256 string `json:"output_sha256"`
}

type APIError struct {
	Status int
	Code   string
	// RetryAfter is the delay advertised by Gateway. Zero means no delay was specified.
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("agent gateway returned %d (%s)", e.Status, e.Code)
}

func (e *APIError) IsCredentialSuspended() bool {
	return e.Status == http.StatusUnauthorized && e.Code == "credential_suspended"
}

func (e *APIError) IsProjectSuspended() bool {
	return e.Status == http.StatusForbidden && e.Code == "project_suspended"
}

func (e *APIError) IsRateLimited() bool { return e.Status == http.StatusTooManyRequests }

func (e *APIError) IsAuthFailure() bool { return e.Status == http.StatusUnauthorized }

func readAPIError(status int, headers http.Header, body io.Reader) *APIError {
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(body).Decode(&envelope)
	err := &APIError{Status: status, Code: envelope.Error.Code}
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		seconds, parseErr := strconv.ParseUint(strings.TrimSpace(headers.Get("Retry-After")), 10, 64)
		if parseErr == nil && seconds <= uint64(math.MaxInt64/int64(time.Second)) {
			err.RetryAfter = time.Duration(seconds) * time.Second
		}
	}
	return err
}

func (c *Client) call(ctx context.Context, user, method, path string, input any, result any) error {
	if !ValidID(user) {
		return errors.New("missing agent gateway user")
	}
	_, err := c.request(ctx, user, method, path, input, result)
	return err
}

func (c *Client) request(ctx context.Context, user, method, path string, input any, result any) (int, error) {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if user != "" {
		req.Header.Set("X-Gateway-User-ID", user)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	reader := io.LimitReader(res.Body, 1<<20)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, readAPIError(res.StatusCode, res.Header, reader)
	}
	if res.StatusCode == http.StatusNoContent || result == nil {
		return res.StatusCode, nil
	}
	return res.StatusCode, json.NewDecoder(reader).Decode(result)
}

func (c *Client) Submit(ctx context.Context, user string, input Submission) (string, error) {
	var task struct {
		ID string `json:"task_id"`
	}
	err := c.call(ctx, user, http.MethodPost, "/tasks", input, &task)
	if err == nil && task.ID == "" {
		return "", errors.New("missing agent gateway task ID")
	}
	return task.ID, err
}

func (c *Client) Lookup(ctx context.Context, user, id string) (TaskLookup, error) {
	var out TaskLookup
	err := c.call(ctx, user, http.MethodGet, "/tasks/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c *Client) Cancel(ctx context.Context, user, id string) (Task, error) {
	var task Task
	err := c.call(ctx, user, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/cancel", struct{}{}, &task)
	return task, err
}

func (c *Client) Result(ctx context.Context, user, id string) (TaskResult, error) {
	var out TaskResult
	err := c.call(ctx, user, http.MethodGet, "/tasks/"+url.PathEscape(id)+"/result", nil, &out)
	return out, err
}
