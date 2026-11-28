// Package runtime runs Agent Gateway tasks against its versioned node API.
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("gateway HTTP %d (%s)", e.Status, e.Code)
}

func hasCode(err error, code string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

type Lease struct {
	AttemptID    string `json:"attempt_id"`
	LeaseVersion int64  `json:"lease_version"`
}

type Assignment struct {
	Lease
	ExpiresAt       time.Time       `json:"expires_at"`
	TaskID          string          `json:"task_id"`
	ProjectID       string          `json:"project_id"`
	WorkspaceID     string          `json:"workspace_id"`
	UserID          string          `json:"user_id"`
	Capability      string          `json:"capability"`
	Input           json.RawMessage `json:"input"`
	Background      string          `json:"background"`
	Tools           []string        `json:"tools"`
	PolicyVersion   int64           `json:"policy_version"`
	CancelRequested bool            `json:"cancel_requested"`
	ReasonCode      string          `json:"reason_code"`
	ResumeInput     json.RawMessage `json:"resume_input"`
	PriorResultRef  string          `json:"prior_result_ref"`
	ModelID         string          `json:"model_id"`
	ModelRequests   int64           `json:"model_requests"`
}

type ToolGrant struct {
	ID          string    `json:"grant_id"`
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	TaskID      string    `json:"task_id"`
	AttemptID   string    `json:"attempt_id"`
	ToolID      string    `json:"tool_id"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Reconciliation needs only the lease identity, even when Gateway includes the
// full work snapshot in a heartbeat response.
type leaseStatus struct {
	Lease
	ExpiresAt       time.Time `json:"expires_at"`
	CancelRequested bool      `json:"cancel_requested"`
}

type heartbeat struct {
	Assignments              []leaseStatus `json:"assignments"`
	HeartbeatIntervalSeconds int64         `json:"heartbeat_interval_seconds"`
}

type NodeClient struct {
	baseURL string
	token   string
	client  http.Client
}

// NewNodeClient binds the runtime to one provisioned node credential. The base
// URL points at the Gateway deployment root, without /v1.
func NewNodeClient(baseURL, nodeID, token string, client *http.Client) (*NodeClient, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" ||
		!identifier.MatchString(nodeID) || token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("invalid Gateway URL or node credential")
	}
	var configured http.Client
	if client != nil {
		configured = *client
	}
	configured.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &NodeClient{baseURL: u.String() + "/v1/nodes/" + url.PathEscape(nodeID), token: token, client: configured}, nil
}

func (c *NodeClient) register(ctx context.Context, capabilities, readyModels []string) (heartbeat, error) {
	var response heartbeat
	_, err := c.post(ctx, "/register", struct {
		Capabilities  []string `json:"capabilities"`
		ReadyModelIDs []string `json:"ready_model_ids"`
		Draining      bool     `json:"draining"`
	}{capabilities, readyModels, false}, &response)
	return response, err
}

func (c *NodeClient) heartbeat(ctx context.Context, draining bool, readyModels []string, leases []Lease) (heartbeat, error) {
	var response heartbeat
	_, err := c.post(ctx, "/heartbeat", struct {
		Draining      bool     `json:"draining"`
		ReadyModelIDs []string `json:"ready_model_ids"`
		Leases        []Lease  `json:"leases"`
	}{draining, readyModels, leases}, &response)
	return response, err
}

func (c *NodeClient) claim(ctx context.Context, requestID string) (*Assignment, error) {
	var response struct {
		Assignment *Assignment `json:"assignment"`
	}
	status, err := c.post(ctx, "/claim", struct {
		RequestID string `json:"request_id"`
	}{requestID}, &response)
	if err == nil && status != http.StatusNoContent && response.Assignment == nil {
		return nil, errors.New("Gateway claim omitted its assignment")
	}
	return response.Assignment, err
}

func (c *NodeClient) finish(ctx context.Context, lease Lease, result Outcome) error {
	return c.attempt(ctx, lease, "/finish", struct {
		LeaseVersion int64  `json:"lease_version"`
		Status       string `json:"status"`
		Reclaimed    bool   `json:"reclaimed"`
		ResultRef    string `json:"result_ref,omitempty"`
	}{lease.LeaseVersion, string(result.Status), true, result.ResultRef}, nil)
}

// Model sends a non-streaming Chat Completions request through the Gateway.
// The Gateway selects the model, supplies credentials, and accounts for usage.
func (c *NodeClient) Model(ctx context.Context, lease Lease, requestID string, request json.RawMessage) (json.RawMessage, error) {
	var response json.RawMessage
	err := c.attempt(ctx, lease, "/model", struct {
		LeaseVersion int64           `json:"lease_version"`
		RequestID    string          `json:"request_id"`
		Request      json.RawMessage `json:"request"`
	}{lease.LeaseVersion, requestID, request}, &response)
	return response, err
}

// GrantTool obtains a lease-scoped grant for a registered tool and arguments.
// The domain adapter must consume it and verify the user's access.
func (c *NodeClient) GrantTool(ctx context.Context, lease Lease, callID, toolID string, args json.RawMessage) (ToolGrant, error) {
	var grant ToolGrant
	err := c.attempt(ctx, lease, "/tool-grants", struct {
		LeaseVersion int64           `json:"lease_version"`
		CallID       string          `json:"call_id"`
		ToolID       string          `json:"tool_id"`
		Arguments    json.RawMessage `json:"arguments"`
	}{lease.LeaseVersion, callID, toolID, args}, &grant)
	return grant, err
}

func (c *NodeClient) attempt(ctx context.Context, lease Lease, endpoint string, body, result any) error {
	if !identifier.MatchString(lease.AttemptID) || lease.LeaseVersion < 1 {
		return errors.New("invalid attempt lease")
	}
	_, err := c.post(ctx, "/attempts/"+url.PathEscape(lease.AttemptID)+endpoint, body, result)
	return err
}

func (c *NodeClient) post(ctx context.Context, path string, body, result any) (int, error) {
	timeout := 5 * time.Second
	if strings.HasSuffix(path, "/model") {
		timeout = 65 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("encode Gateway request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status == http.StatusNoContent {
		if path == "/claim" {
			return status, nil
		}
		return status, errors.New("unexpected empty Gateway response")
	}
	if status != http.StatusOK {
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		code := "unexpected_response"
		if json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&envelope) == nil && identifier.MatchString(envelope.Error.Code) {
			code = envelope.Error.Code
		}
		return status, &APIError{Status: status, Code: code}
	}
	if result == nil {
		_, err := io.Copy(io.Discard, resp.Body)
		return status, err
	}
	decoder := json.NewDecoder(resp.Body)
	if decoder.Decode(result) != nil || decoder.Decode(new(any)) != io.EOF {
		return status, errors.New("invalid Gateway response")
	}
	return status, nil
}
