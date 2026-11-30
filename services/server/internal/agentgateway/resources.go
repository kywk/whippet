package agentgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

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

// ErrGrantAlreadyConsumed is the v1 consume endpoint's single-use rejection.
var ErrGrantAlreadyConsumed = errors.New("agent gateway tool grant already consumed")

func (c *Client) ConsumeGrant(ctx context.Context, user, grant string, arguments json.RawMessage) (ToolGrant, error) {
	var out ToolGrant
	err := c.call(ctx, user, http.MethodPost, "/tool-grants/"+url.PathEscape(grant)+"/consume", map[string]any{"arguments": arguments}, &out)
	var response *APIError
	if errors.As(err, &response) && response.Status == http.StatusConflict && response.Code == "invalid_state" {
		return ToolGrant{}, ErrGrantAlreadyConsumed
	}
	return out, err
}

type ResourceLease struct {
	ID          string    `json:"lease_id"`
	ProjectID   string    `json:"project_id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	NodeID      string    `json:"node_id"`
	Version     int64     `json:"lease_version"`
	Status      string    `json:"status"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func (c *Client) AcquireResource(ctx context.Context, user, workspace, node, key string) (ResourceLease, error) {
	var out ResourceLease
	err := c.call(ctx, user, http.MethodPost, "/resources/leases", map[string]string{
		"workspace_id": workspace, "node_id": node, "idempotency_key": key,
	}, &out)
	return out, err
}

func (c *Client) RenewResource(ctx context.Context, user, id string, version int64) (ResourceLease, error) {
	var out ResourceLease
	err := c.call(ctx, user, http.MethodPost, "/resources/leases/"+url.PathEscape(id)+"/renew", map[string]int64{"lease_version": version}, &out)
	return out, err
}

func (c *Client) ReleaseResource(ctx context.Context, user, id string, version int64) (ResourceLease, error) {
	var out ResourceLease
	err := c.call(ctx, user, http.MethodPost, "/resources/leases/"+url.PathEscape(id)+"/release", map[string]any{
		"lease_version": version, "reclaimed": true,
	}, &out)
	return out, err
}
