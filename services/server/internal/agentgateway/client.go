// Package agentgateway implements the Whippet backend's Gateway consumer transport.
package agentgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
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

// deploymentURL accepts HTTPS or a loopback HTTP fixture. Reject embedded
// credentials, query strings and fragments for both control and model endpoints.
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
	WorkspaceID    string          `json:"workspace_id"`
	AgentID        string          `json:"agent_id"`
	Input          json.RawMessage `json:"input"`
	IdempotencyKey string          `json:"idempotency_key"`
}

type Agent struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Capability string `json:"capability,omitempty"`
}

func (c *Client) Agents(ctx context.Context, user, workspace string) ([]Agent, error) {
	var result struct {
		Agents []Agent `json:"agents"`
	}
	err := c.call(ctx, user, http.MethodGet, "/agents?workspace_id="+url.QueryEscape(workspace), nil, &result)
	return result.Agents, err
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

type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("agent gateway returned %d (%s)", e.Status, e.Code)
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
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(reader).Decode(&envelope)
		return res.StatusCode, &APIError{Status: res.StatusCode, Code: envelope.Error.Code}
	}
	if res.StatusCode == http.StatusNoContent {
		return res.StatusCode, nil
	}
	return res.StatusCode, json.NewDecoder(reader).Decode(result)
}

func (c *Client) Submit(ctx context.Context, user string, input Submission) (string, error) {
	var task Task
	err := c.call(ctx, user, http.MethodPost, "/tasks", input, &task)
	if err == nil && task.ID == "" {
		return "", errors.New("missing agent gateway task ID")
	}
	return task.ID, err
}

func (c *Client) Lookup(ctx context.Context, user, id string) (Task, error) {
	var task Task
	err := c.call(ctx, user, http.MethodGet, "/tasks/"+url.PathEscape(id), nil, &task)
	return task, err
}

func (c *Client) Cancel(ctx context.Context, user, id string) (Task, error) {
	var task Task
	err := c.call(ctx, user, http.MethodPost, "/tasks/"+url.PathEscape(id)+"/cancel", nil, &task)
	return task, err
}
