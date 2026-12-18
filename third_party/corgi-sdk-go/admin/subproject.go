package admin

import (
	"context"
	"errors"
	"strings"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

type Subproject struct {
	corgi.SubprojectSummary
	WorkspaceID  string     `json:"workspaceId"`
	AccessClient string     `json:"accessClient"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt"`
}

type SubprojectClientPolicy struct {
	AccessClient     string `json:"accessClient"`
	Name             string `json:"name"`
	CreateSubproject bool   `json:"createSubproject"`
	RateLimit        int    `json:"rateLimit"`
	Revision         int64  `json:"revision"`
}

type SubprojectRejection struct {
	At   time.Time `json:"at"`
	Code string    `json:"code"`
}

type SubprojectOverview struct {
	LatestRejection *SubprojectRejection     `json:"latestRejection,omitempty"`
	Revision        int64                    `json:"revision"`
	Limit           int                      `json:"limit"`
	ActiveCount     int                      `json:"activeCount"`
	PendingCount    int                      `json:"pendingCount"`
	Clients         []SubprojectClientPolicy `json:"clients"`
	Subprojects     []Subproject             `json:"subprojects"`
}

type UpdateSubprojectPolicyRequest struct {
	Revision         int64  `json:"revision"`
	Limit            *int   `json:"limit,omitempty"`
	AccessClient     string `json:"accessClient,omitempty"`
	CreateSubproject *bool  `json:"createSubproject,omitempty"`
}

type UpdateAccessClientSubprojectPolicyRequest struct {
	Revision  int64 `json:"revision"`
	RateLimit int   `json:"rateLimit"`
}

type SubprojectPolicyResult struct {
	Revision int64  `json:"revision"`
	AuditID  string `json:"auditId"`
}

func (c *Client) ListSubprojects(ctx context.Context, workspace, project string) (*SubprojectOverview, error) {
	return workspaceCall[SubprojectOverview](ctx, c, "GET", nil, nil, workspace, "projects", project, "subprojects")
}

func (c *Client) UpdateSubprojectPolicy(ctx context.Context, workspace, project string, req UpdateSubprojectPolicyRequest) (*SubprojectPolicyResult, error) {
	if req.Revision < 1 || req.Limit != nil && *req.Limit < 1 || req.Limit == nil && req.CreateSubproject == nil ||
		(req.AccessClient == "") != (req.CreateSubproject == nil) || strings.TrimSpace(req.AccessClient) != req.AccessClient {
		return nil, errors.New("corgi/admin: invalid subproject policy")
	}
	return workspaceCall[SubprojectPolicyResult](ctx, c, "PATCH", req, nil, workspace, "projects", project, "subproject-policy")
}

func (c *Client) UpdateAccessClientSubprojectPolicy(ctx context.Context, workspace, id string, req UpdateAccessClientSubprojectPolicyRequest) (*SubprojectPolicyResult, error) {
	if req.Revision < 1 || req.RateLimit < 1 {
		return nil, errors.New("corgi/admin: invalid subproject rate policy")
	}
	return workspaceCall[SubprojectPolicyResult](ctx, c, "PATCH", req, nil, workspace, "access-clients", id, "subproject-policy")
}

type SubprojectBinding struct {
	Name                string `json:"name"`
	PublicationID       string `json:"publicationId"`
	PublicationRevision int64  `json:"publicationRevision"`
	Enabled             bool   `json:"enabled"`
}

type SubprojectBindingsRequest struct {
	AccessClient string              `json:"accessClient,omitempty"` // Empty selects the creator.
	ProjectID    string              `json:"projectId"`
	Revision     int64               `json:"revision"`
	Bindings     []SubprojectBinding `json:"bindings"`
	PreviewHash  string              `json:"previewHash,omitempty"`
}

type SubprojectBindingStatus struct {
	SubprojectBinding
	RequirementID       string             `json:"requirementId"`
	RequirementRevision int64              `json:"requirementRevision"`
	BindingID           string             `json:"bindingId"`
	BindingRevision     int64              `json:"bindingRevision"`
	Skills              []string           `json:"skills"`
	Missing             []string           `json:"missing"`
	Proposed            *SubprojectBinding `json:"proposed,omitempty"`
}

type SubprojectPublication struct {
	PublicationID       string `json:"publicationId"`
	PublicationRevision int64  `json:"publicationRevision"`
	Alias               string `json:"alias"`
	AgentID             string `json:"agentId"`
	ProviderID          string `json:"providerId,omitempty"`
	ModelID             string `json:"modelId,omitempty"`
}

type SubprojectBindingsResult struct {
	Publications []SubprojectPublication   `json:"publications"`
	ProjectID    string                    `json:"projectId"`
	Revision     int64                     `json:"revision"`
	Bindings     []SubprojectBindingStatus `json:"bindings"`
	PreviewHash  string                    `json:"previewHash"`
	AuditID      string                    `json:"auditId,omitempty"`
}

func (c *Client) PreviewSubprojectBindings(ctx context.Context, workspace string, req SubprojectBindingsRequest) (*SubprojectBindingsResult, error) {
	if req.Bindings == nil {
		req.Bindings = []SubprojectBinding{}
	}
	return c.subprojectBindings(ctx, workspace, "preview", req)
}

func (c *Client) ApplySubprojectBindings(ctx context.Context, workspace string, req SubprojectBindingsRequest) (*SubprojectBindingsResult, error) {
	return c.subprojectBindings(ctx, workspace, "apply", req)
}

func (c *Client) subprojectBindings(ctx context.Context, workspace, action string, req SubprojectBindingsRequest) (*SubprojectBindingsResult, error) {
	if err := req.validate(action); err != nil {
		return nil, err
	}
	return workspaceCall[SubprojectBindingsResult](ctx, c, "POST", req, nil, workspace, "subproject-bindings", action)
}

func (req SubprojectBindingsRequest) validate(action string) error {
	if strings.TrimSpace(req.AccessClient) != req.AccessClient || req.Revision < 1 || req.ProjectID == "" || len(req.Bindings) > 100 ||
		action == "preview" && req.PreviewHash != "" ||
		action == "apply" && (req.PreviewHash == "" || len(req.Bindings) == 0) {
		return errors.New("corgi/admin: invalid subproject bindings request")
	}
	for _, b := range req.Bindings {
		if b.Name == "" || b.PublicationID == "" || b.PublicationRevision < 1 {
			return errors.New("corgi/admin: invalid subproject binding")
		}
	}
	return nil
}
