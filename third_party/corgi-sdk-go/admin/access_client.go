package admin

import "context"

const (
	ActionRequestAgent    = "requestAgent"
	ActionRegisterSkill   = "registerSkill"
	ActionRegisterHarness = "registerHarness"
)

type AccessClient struct {
	AccessClient string  `json:"accessClient"`
	Name         string  `json:"name"`
	Enabled      bool    `json:"enabled"`
	Grants       []Grant `json:"grants"`
	Revision     int64   `json:"revision,omitempty"`
}

type PutAccessClientRequest struct {
	Name     string  `json:"name"`
	Enabled  bool    `json:"enabled"`
	Grants   []Grant `json:"grants"`
	Revision int64   `json:"revision"`
}

// ListAccessClients returns the workspace revision used for subsequent writes.
func (c *Client) ListAccessClients(ctx context.Context, workspace string) (*Page[AccessClient], error) {
	return workspaceCall[Page[AccessClient]](ctx, c, "GET", nil, nil, workspace, "access-clients")
}

// PutAccessClient replaces the identity's complete grant set.
func (c *Client) PutAccessClient(ctx context.Context, workspace, id string, req PutAccessClientRequest) (*AccessClient, error) {
	return workspaceCall[AccessClient](ctx, c, "PUT", req, nil, workspace, "access-clients", id)
}
