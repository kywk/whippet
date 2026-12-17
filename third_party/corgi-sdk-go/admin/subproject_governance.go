package admin

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	corgi "github.com/whippet/corgi/sdks/go"
)

type SubprojectGrant struct {
	GrantID           string `json:"grantId"`
	SourceWorkspaceID string `json:"sourceWorkspaceId"`
	AccessClient      string `json:"accessClient"`
	ProjectID         string `json:"projectId"`
	Derived           bool   `json:"derived"`
	Independent       bool   `json:"independent"`
	Denied            bool   `json:"denied"`
	Rename            bool   `json:"rename"`
	Archive           bool   `json:"archive"`
	Revision          int64  `json:"revision"`
}

// Revision is the grant revision on update and the project revision on creation.
type UpdateSubprojectGrantRequest struct {
	Revision    int64  `json:"revision"`
	Independent bool   `json:"independent"`
	Denied      bool   `json:"denied"`
	Rename      bool   `json:"rename"`
	Archive     bool   `json:"archive"`
	Reason      string `json:"reason"`
}

type CreateSubprojectGrantRequest struct {
	SourceWorkspaceID string `json:"sourceWorkspaceId"`
	AccessClient      string `json:"accessClient"`
	UpdateSubprojectGrantRequest
}

type SubprojectImpact struct {
	ProjectID   string `json:"projectId"`
	Derived     bool   `json:"derived"`
	Independent bool   `json:"independent"`
	Denied      bool   `json:"denied"`
}

type RenameSubprojectRequest struct {
	Name     string `json:"name"`
	Revision int64  `json:"revision"`
}

type ArchiveSubprojectRequest struct {
	Reason   string `json:"reason"`
	Revision int64  `json:"revision"`
}

func (c *Client) ListSubprojectGrants(ctx context.Context, workspace, child string) ([]SubprojectGrant, error) {
	out, err := workspaceCall[struct{ Grants []SubprojectGrant }](ctx, c, "GET", nil, nil, workspace, "projects", child, "subproject-access")
	if err != nil {
		return nil, err
	}
	return out.Grants, nil
}

func (c *Client) CreateSubprojectGrant(ctx context.Context, workspace, child string, req CreateSubprojectGrantRequest) (*SubprojectGrant, error) {
	if req.Revision < 1 || strings.TrimSpace(req.Reason) == "" || strings.TrimSpace(req.SourceWorkspaceID) == "" || strings.TrimSpace(req.AccessClient) == "" {
		return nil, errors.New("corgi/admin: invalid subproject grant")
	}
	return workspaceCall[SubprojectGrant](ctx, c, "POST", req, nil, workspace, "projects", child, "subproject-access")
}

func (c *Client) UpdateSubprojectGrant(ctx context.Context, workspace, child, grant string, req UpdateSubprojectGrantRequest) (*SubprojectGrant, error) {
	if req.Revision < 1 || strings.TrimSpace(req.Reason) == "" {
		return nil, errors.New("corgi/admin: invalid subproject grant")
	}
	return workspaceCall[SubprojectGrant](ctx, c, "PATCH", req, nil, workspace, "projects", child, "subproject-access", grant)
}

func (c *Client) SubprojectAccessImpact(ctx context.Context, workspace, parent, accessClient string) ([]SubprojectImpact, error) {
	if strings.TrimSpace(accessClient) == "" {
		return nil, errors.New("corgi/admin: access client required")
	}
	out, err := workspaceCall[struct{ Results []SubprojectImpact }](ctx, c, "GET", nil, url.Values{"accessClient": {accessClient}}, workspace, "projects", parent, "subproject-access", "impact")
	if err != nil {
		return nil, err
	}
	return out.Results, nil
}

func (c *Client) RenameSubproject(ctx context.Context, workspace, child string, req RenameSubprojectRequest) (*corgi.SubprojectSummary, error) {
	if req.Revision < 1 || strings.TrimSpace(req.Name) == "" || len(req.Name) > 256 || !utf8.ValidString(req.Name) || strings.ContainsRune(req.Name, 0) {
		return nil, errors.New("corgi/admin: invalid subproject rename")
	}
	return workspaceCall[corgi.SubprojectSummary](ctx, c, "PATCH", req, nil, workspace, "projects", child, "subproject")
}

func (c *Client) ArchiveSubproject(ctx context.Context, workspace, child string, req ArchiveSubprojectRequest) (*corgi.SubprojectSummary, error) {
	if req.Revision < 1 || strings.TrimSpace(req.Reason) == "" {
		return nil, errors.New("corgi/admin: invalid subproject archive")
	}
	return workspaceCall[corgi.SubprojectSummary](ctx, c, "POST", req, nil, workspace, "projects", child, "subproject", "archive")
}

type SubprojectBatchItem struct {
	SubprojectBindingsRequest
	Activate *bool `json:"activate"` // nil is invalid, false explicitly disables the selected bindings.
}

type SubprojectBatchRequest struct {
	BatchID string                `json:"batchId,omitempty"`
	Items   []SubprojectBatchItem `json:"items"`
}

type SubprojectBatchResult struct {
	BatchID string               `json:"batchId"`
	Results []SubprojectBatchRow `json:"results"`
}

type SubprojectBatchRow struct {
	Index     int                     `json:"index"`
	ProjectID string                  `json:"projectId"`
	Result    *SubprojectBatchSuccess `json:"result,omitempty"`
	Error     *SubprojectBatchError   `json:"error,omitempty"`
}

type SubprojectBatchSuccess struct {
	SubprojectBindingsResult
	Activated bool `json:"activated"`
}

type SubprojectBatchError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var batchIDPattern = regexp.MustCompile("^batch_[A-Za-z0-9_-]{43}$")

func (c *Client) PreviewSubprojectBindingsBatch(ctx context.Context, workspace string, req SubprojectBatchRequest) (*SubprojectBatchResult, error) {
	return c.bindingBatch(ctx, workspace, "preview", req)
}

func (c *Client) ApplySubprojectBindingsBatch(ctx context.Context, workspace string, req SubprojectBatchRequest) (*SubprojectBatchResult, error) {
	return c.bindingBatch(ctx, workspace, "apply", req)
}

func (c *Client) bindingBatch(ctx context.Context, workspace, action string, req SubprojectBatchRequest) (*SubprojectBatchResult, error) {
	apply := action == "apply"
	if len(req.Items) < 1 || len(req.Items) > 100 || apply && !batchIDPattern.MatchString(req.BatchID) || !apply && req.BatchID != "" {
		return nil, errors.New("corgi/admin: invalid subproject batch")
	}
	seen := map[string]bool{}
	for _, item := range req.Items {
		if seen[item.ProjectID] || item.Activate == nil || item.Bindings == nil {
			return nil, errors.New("corgi/admin: invalid batch item")
		}
		if err := item.validate(action); err != nil {
			return nil, err
		}
		seen[item.ProjectID] = true
	}
	out, err := workspaceCall[SubprojectBatchResult](ctx, c, "POST", req, nil, workspace, "subproject-bindings", action)
	if err != nil {
		return nil, err
	}
	invalid := errors.New("corgi/admin: invalid batch response")
	if !batchIDPattern.MatchString(out.BatchID) || apply && out.BatchID != req.BatchID || len(out.Results) != len(req.Items) {
		return nil, invalid
	}
	for i, row := range out.Results {
		item := req.Items[i]
		if row.Index != i || row.ProjectID != item.ProjectID || (row.Result == nil) == (row.Error == nil) {
			return nil, invalid
		}
		if row.Error != nil {
			if row.Error.Code == "" {
				return nil, invalid
			}
			continue
		}
		revision := item.Revision
		if apply {
			revision++
		}
		if row.Result.ProjectID != item.ProjectID || row.Result.Revision != revision || !apply && row.Result.PreviewHash == "" {
			return nil, invalid
		}
	}
	return out, nil
}
