package corgi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type SubprojectPermissions struct {
	Access           bool `json:"access"`
	CreateSubproject bool `json:"createSubproject"`
	Rename           bool `json:"rename"`
	Archive          bool `json:"archive"`
}

type SubprojectSummary struct {
	ID                string                `json:"id"`
	ParentProjectID   string                `json:"parentProjectId"`
	ExternalProjectID string                `json:"externalProjectId"`
	Name              string                `json:"name"`
	Status            string                `json:"status"`
	Revision          int64                 `json:"revision"`
	Configured        int                   `json:"configured"`
	Available         int                   `json:"available"`
	Total             int                   `json:"total"`
	Permissions       SubprojectPermissions `json:"permissions"`
}

type SubprojectDetail struct {
	SubprojectSummary
	Agents []AgentStatus `json:"agents"`
}

type SubprojectPage struct {
	Subprojects []SubprojectSummary `json:"subprojects"`
	NextCursor  *string             `json:"nextCursor"`
}

type CreateSubprojectRequest struct {
	ExternalProjectID string `json:"externalProjectId"`
	Name              string `json:"name"`
	IdempotencyKey    string `json:"-"` // Empty generates one UUID for all attempts.
}

type ListSubprojectsQuery struct {
	ExternalProjectID, Status, Cursor string
	Limit                             int // Zero uses the server default (50).
}

var externalIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
var invalidKeyByte = regexp.MustCompile(`[[:cntrl:]]`)

// SubprojectClient uses the parent's credential without opening any children.
type SubprojectClient struct {
	c      *Connection
	parent string
}

// Subprojects shares this project's connection and lifetime.
func (p *Project) Subprojects() SubprojectClient {
	p.c.mu.Lock()
	defer p.c.mu.Unlock()
	p = p.root()
	ref := p.id
	if ref == "" {
		ref = p.declaration.ref
	}
	return SubprojectClient{p.c, ref}
}

// NewSubprojectClient selects one discover parent without starting a handshake
// or heartbeat. Cancel ctx to release the client.
func NewSubprojectClient(ctx context.Context, opts Options) (*SubprojectClient, error) {
	c, ds, err := prepare(ctx, opts, false)
	if err != nil {
		return nil, err
	}
	if len(ds) != 1 || ds[0].source != "discover" {
		c.Close()
		return nil, configError("invalid_request", "one discover parent required")
	}
	context.AfterFunc(c.ctx, c.Close)
	return &SubprojectClient{c, ds[0].ref}, nil
}

func (s SubprojectClient) request(ctx context.Context, method, suffix, external string, input any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.c.ctx.Err(); err != nil {
		return err
	}
	endpoint := s.c.client.baseURL + "/v1/projects/" + url.PathEscape(s.parent) + "/subprojects" + suffix
	retry := method == http.MethodGet || suffix == "/status-query"
	headers := http.Header{"Accept": {MediaTypeJSON}}
	var body []byte
	if create, ok := input.(*CreateSubprojectRequest); ok {
		retry = true
		headers.Set("Idempotency-Key", create.IdempotencyKey)
	}
	if input != nil {
		headers.Set("Content-Type", MediaTypeJSON)
		body, _ = json.Marshal(input)
	}
	data, _, err := s.c.client.doBuffered(ctx, method, endpoint, body, headers, retry, callOptions{connection: s.c})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		problem := controlError(ctx, err, "SubprojectError")
		problem.ExternalProjectID = external
		return errors.Join(problem, err)
	}
	if json.Unmarshal(data, out) != nil {
		return badSubproject(external)
	}
	return nil
}

func badSubproject(external string) error {
	return &SDKError{Category: "SubprojectError", Code: "invalid_response", Message: "invalid subproject response", ExternalProjectID: external}
}

func isProjectID(id string) bool { return strings.HasPrefix(id, "prj_") && validRef(id) }

func (s SubprojectClient) matches(item SubprojectSummary, external string) bool {
	return isProjectID(item.ID) && isProjectID(item.ParentProjectID) && item.ID != item.ParentProjectID &&
		(!isProjectID(s.parent) || s.parent == item.ParentProjectID) && externalIDPattern.MatchString(item.ExternalProjectID) &&
		(external == "" || item.ExternalProjectID == external) && item.Revision > 0 && item.Status != "" && !item.Permissions.CreateSubproject
}

func (s SubprojectClient) CreateSubproject(ctx context.Context, req CreateSubprojectRequest) (*SubprojectSummary, error) {
	if !externalIDPattern.MatchString(req.ExternalProjectID) || !validChildName(req.Name) {
		return nil, configError("invalid_request", "invalid external project ID or name")
	}
	if req.IdempotencyKey == "" {
		key, err := generateUUIDv4()
		if err != nil {
			return nil, err
		}
		req.IdempotencyKey = key
	} else if strings.TrimSpace(req.IdempotencyKey) != req.IdempotencyKey || invalidKeyByte.MatchString(req.IdempotencyKey) {
		return nil, configError("invalid_request", "invalid idempotency key")
	}
	var item SubprojectSummary
	if err := s.request(ctx, "POST", "", req.ExternalProjectID, &req, &item); err != nil {
		return nil, err
	}
	if !s.matches(item, req.ExternalProjectID) {
		return nil, badSubproject(req.ExternalProjectID)
	}
	return &item, nil
}

func (s SubprojectClient) ListSubprojects(ctx context.Context, q ListSubprojectsQuery) (*SubprojectPage, error) {
	if q.Limit < 0 || q.Limit > 100 || q.ExternalProjectID != "" && !externalIDPattern.MatchString(q.ExternalProjectID) {
		return nil, configError("invalid_request", "invalid limit or external project ID")
	}
	params := url.Values{}
	if q.ExternalProjectID != "" {
		params.Set("externalProjectId", q.ExternalProjectID)
	}
	if q.Status != "" {
		params.Set("status", q.Status)
	}
	if q.Cursor != "" {
		params.Set("cursor", q.Cursor)
	}
	if q.Limit != 0 {
		params.Set("limit", strconv.Itoa(q.Limit))
	}
	suffix := ""
	if len(params) > 0 {
		suffix = "?" + params.Encode()
	}
	read := s.beginRead()
	var page SubprojectPage
	if err := s.request(ctx, "GET", suffix, q.ExternalProjectID, nil, &page); err != nil {
		return nil, err
	}
	if page.Subprojects == nil {
		return nil, badSubproject(q.ExternalProjectID)
	}
	for _, item := range page.Subprojects {
		if !s.matches(item, q.ExternalProjectID) {
			return nil, badSubproject(q.ExternalProjectID)
		}
	}
	if len(page.Subprojects) == 0 && q.ExternalProjectID != "" && q.Status == "" && q.Cursor == "" {
		s.denyExternal(read, q.ExternalProjectID)
	}
	for _, item := range page.Subprojects {
		if err := s.observe(read, item, nil); err != nil {
			return nil, err
		}
	}
	return &page, nil
}

// Subproject looks up an exact external ID. An empty visible list returns
// project_inaccessible without distinguishing an absent project from a hidden one.
func (s SubprojectClient) Subproject(ctx context.Context, external string) (*SubprojectSummary, error) {
	if external == "" {
		return nil, configError("invalid_request", "external project ID required")
	}
	page, err := s.ListSubprojects(ctx, ListSubprojectsQuery{ExternalProjectID: external})
	if err != nil {
		return nil, err
	}
	if len(page.Subprojects) == 0 {
		return nil, &SDKError{Category: "AuthorizationError", Code: "project_inaccessible", Message: "project inaccessible", ExternalProjectID: external}
	}
	if len(page.Subprojects) != 1 || page.NextCursor != nil {
		return nil, badSubproject(external)
	}
	return &page.Subprojects[0], nil
}

func (s SubprojectClient) GetSubproject(ctx context.Context, id string) (*SubprojectDetail, error) {
	if !isProjectID(id) {
		return nil, configError("invalid_request", "internal subproject ID required")
	}
	read := s.beginRead()
	var detail SubprojectDetail
	if err := s.request(ctx, "GET", "/"+id, "", nil, &detail); err != nil {
		s.rejectChild(read, id, err, true)
		return nil, err
	}
	if detail.ID != id || !s.matches(detail.SubprojectSummary, "") || detail.Agents == nil {
		return nil, badSubproject("")
	}
	for _, a := range detail.Agents {
		if a.Error != nil {
			a.Error.ExternalProjectID, a.Error.AgentName = detail.ExternalProjectID, a.Name
		}
	}
	if err := s.observe(read, detail.SubprojectSummary, detail.Agents); err != nil {
		return nil, err
	}
	return &detail, nil
}

func validChildName(name string) bool {
	return utf8.ValidString(name) && strings.TrimSpace(name) != "" && len(name) <= 256 && !strings.ContainsRune(name, 0)
}

type SubprojectStatusResult struct {
	Index      int                `json:"index"`
	Subproject *SubprojectSummary `json:"subproject,omitempty"`
	Error      *SDKError          `json:"error,omitempty"`
}

// SubprojectStatuses preserves input positions, including repeated and hidden IDs.
func (s SubprojectClient) SubprojectStatuses(ctx context.Context, ids []string) ([]SubprojectStatusResult, error) {
	if len(ids) < 1 || len(ids) > 100 {
		return nil, configError("invalid_request", "expected 1–100 external project IDs")
	}
	for _, id := range ids {
		if !externalIDPattern.MatchString(id) {
			return nil, configError("invalid_request", "invalid external project ID")
		}
	}
	read := s.beginRead()
	var out struct{ Results []SubprojectStatusResult }
	if err := s.request(ctx, "POST", "/status-query", "", map[string][]string{"externalProjectIds": ids}, &out); err != nil {
		return nil, err
	}
	if len(out.Results) != len(ids) {
		return nil, badSubproject("")
	}
	for i, r := range out.Results {
		if r.Index != i || (r.Error == nil) == (r.Subproject == nil) {
			return nil, badSubproject(ids[i])
		}
		if r.Error != nil {
			if r.Error.Code != "project_inaccessible" {
				return nil, badSubproject(ids[i])
			}
			r.Error.ExternalProjectID = ids[i]
			r.Error.classify("AuthorizationError")
		} else if !s.matches(*r.Subproject, ids[i]) {
			return nil, badSubproject(ids[i])
		}
	}
	for i, r := range out.Results {
		if r.Error != nil {
			s.denyExternal(read, ids[i])
		} else {
			if err := s.observe(read, *r.Subproject, nil); err != nil {
				return nil, err
			}
		}
	}
	return out.Results, nil
}

func (s SubprojectClient) Rename(ctx context.Context, id, name string, revision int64) (*SubprojectSummary, error) {
	if !validChildName(name) {
		return nil, configError("invalid_request", "invalid subproject name")
	}
	return s.changeChild(ctx, id, revision, "PATCH", "", map[string]any{"name": name, "revision": revision})
}

func (s SubprojectClient) Archive(ctx context.Context, id, reason string, revision int64) (*SubprojectSummary, error) {
	if strings.TrimSpace(reason) == "" || !utf8.ValidString(reason) {
		return nil, configError("invalid_request", "invalid archive reason")
	}
	return s.changeChild(ctx, id, revision, "POST", "/archive", map[string]any{"reason": reason, "revision": revision})
}

func (s SubprojectClient) changeChild(ctx context.Context, id string, revision int64, method, suffix string, body any) (*SubprojectSummary, error) {
	if !isProjectID(id) || revision < 1 {
		return nil, configError("invalid_request", "invalid subproject ID or revision")
	}
	read := s.beginRead()
	var item SubprojectSummary
	if err := s.request(ctx, method, "/"+id+suffix, "", body, &item); err != nil {
		s.rejectChild(read, id, err, false)
		return nil, err
	}
	if item.ID != id || !s.matches(item, "") || suffix == "/archive" && item.Status != "ARCHIVED" {
		return nil, badSubproject("")
	}
	// A later read can supersede the snapshot without undoing the write.
	_ = s.observe(read, item, nil)
	return &item, nil
}
