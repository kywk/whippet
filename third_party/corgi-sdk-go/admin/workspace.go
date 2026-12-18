package admin

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

func workspaceCall[T any](ctx context.Context, c *Client, method string, body any, query url.Values, segments ...string) (*T, error) {
	path := "/v1/admin/workspaces"
	for _, s := range segments {
		if strings.TrimSpace(s) == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\") {
			return nil, fmt.Errorf("corgi/admin: invalid workspace resource")
		}
		path += "/" + url.PathEscape(s)
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var out T
	if err := c.doJSON(ctx, method, path, body, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListKeys(ctx context.Context, workspace, cursor string) (*Page[Key], error) {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return workspaceCall[Page[Key]](ctx, c, "GET", nil, q, workspace, "api-keys")
}
func (c *Client) GetKey(ctx context.Context, workspace, lineage string) (*Key, error) {
	return workspaceCall[Key](ctx, c, "GET", nil, nil, workspace, "api-keys", lineage)
}
func (c *Client) CreateKey(ctx context.Context, workspace string, req CreateKeyRequest) (*IssuedKey, error) {
	return workspaceCall[IssuedKey](ctx, c, "POST", req, nil, workspace, "api-keys")
}
func (c *Client) UpdateKey(ctx context.Context, workspace, lineage string, req UpdateKeyRequest) (*Key, error) {
	return workspaceCall[Key](ctx, c, "PATCH", req, nil, workspace, "api-keys", lineage)
}
func (c *Client) RotateKey(ctx context.Context, workspace, lineage string, req RotateKeyRequest) (*IssuedKey, error) {
	return workspaceCall[IssuedKey](ctx, c, "POST", req, nil, workspace, "api-keys", lineage, "rotate")
}
func (c *Client) SuspendKey(ctx context.Context, workspace, lineage string, req ActionRequest) (*Key, error) {
	return workspaceCall[Key](ctx, c, "POST", req, nil, workspace, "api-keys", lineage, "suspend")
}
func (c *Client) ResumeKey(ctx context.Context, workspace, lineage string, req ActionRequest) (*Key, error) {
	return workspaceCall[Key](ctx, c, "POST", req, nil, workspace, "api-keys", lineage, "resume")
}
func (c *Client) RevokeKey(ctx context.Context, workspace, lineage string, req ActionRequest) (*Key, error) {
	return workspaceCall[Key](ctx, c, "POST", req, nil, workspace, "api-keys", lineage, "revoke")
}

// ClaimKey assigns a pending handover to the caller without issuing a token.
func (c *Client) ClaimKey(ctx context.Context, workspace, lineage string, req ClaimKeyRequest) (*Key, error) {
	return workspaceCall[Key](ctx, c, "POST", req, nil, workspace, "api-keys", lineage, "claim")
}

// IssueKeyRequest retrieves an approved key once as the original requester. Never log the token.
func (c *Client) IssueKeyRequest(ctx context.Context, workspace, id string, revision int64) (*IssuedKey, error) {
	return workspaceCall[IssuedKey](ctx, c, "POST", ActionRequest{Revision: revision}, nil, workspace, "key-requests", id, "issue")
}
func (c *Client) CreateKeyRequest(ctx context.Context, workspace string, req CreateKeyRequest) (*KeyRequest, error) {
	return workspaceCall[KeyRequest](ctx, c, "POST", req, nil, workspace, "key-requests")
}
func (c *Client) ListKeyRequests(ctx context.Context, workspace string, query ListKeyRequestsQuery) (*Page[KeyRequest], error) {
	q := url.Values{}
	if query.Status != "" {
		q.Set("status", query.Status)
	}
	if query.ProjectID != "" {
		q.Set("projectId", query.ProjectID)
	}
	if query.Cursor != "" {
		q.Set("cursor", query.Cursor)
	}
	return workspaceCall[Page[KeyRequest]](ctx, c, "GET", nil, q, workspace, "key-requests")
}
func (c *Client) ApproveKeyRequest(ctx context.Context, workspace, id string, req ActionRequest) (*KeyRequest, error) {
	return workspaceCall[KeyRequest](ctx, c, "POST", req, nil, workspace, "key-requests", id, "approve")
}
func (c *Client) RejectKeyRequest(ctx context.Context, workspace, id string, req ActionRequest) (*KeyRequest, error) {
	return workspaceCall[KeyRequest](ctx, c, "POST", req, nil, workspace, "key-requests", id, "reject")
}
func (c *Client) GetProjectAvailability(ctx context.Context, workspace, project string) (*Availability, error) {
	return workspaceCall[Availability](ctx, c, "GET", nil, nil, workspace, "projects", project, "availability")
}
func (c *Client) SetProjectAvailability(ctx context.Context, workspace, project string, enabled bool, revision int64) (*Availability, error) {
	return workspaceCall[Availability](ctx, c, "PUT", map[string]any{"enabled": enabled, "revision": revision}, nil, workspace, "projects", project, "availability")
}
func (c *Client) GetPublicationAvailability(ctx context.Context, workspace, project, alias string) (*Availability, error) {
	return workspaceCall[Availability](ctx, c, "GET", nil, nil, workspace, "projects", project, "publications", alias, "availability")
}
func (c *Client) SetPublicationAvailability(ctx context.Context, workspace, project, alias string, enabled bool, revision int64) (*Availability, error) {
	return workspaceCall[Availability](ctx, c, "PUT", map[string]any{"enabled": enabled, "revision": revision}, nil, workspace, "projects", project, "publications", alias, "availability")
}
