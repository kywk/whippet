package corgi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Object map[string]any
type Agent struct {
	Alias   string `json:"alias"`
	CardURL string `json:"cardUrl"`
}
type AgentPage struct {
	Items      []Agent `json:"items"`
	NextCursor string  `json:"nextCursor"`
}
type AgentResult struct {
	Data        *AgentPage
	ETag        string
	NotModified bool
}
type ProblemDetail struct {
	Type, Title, Detail, Instance string
	Status                        int
	Body                          Object
}

func (p *ProblemDetail) Error() string {
	return fmt.Sprintf("HTTP %d %s %s", p.Status, p.Title, p.Detail)
}

type Client struct {
	base, token string
	HTTPClient  *http.Client
	Timeout     time.Duration
}

func NewClient(base, token string) *Client {
	return &Client{base: strings.TrimRight(base, "/") + "/v1", token: token, Timeout: 30 * time.Second}
}

func segment(s string) string {
	if strings.TrimSpace(s) == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\") {
		// Reject the entire path in request before constructing a URL.
		return "\x00"
	}
	return url.PathEscape(s)
}

func project(p string) string { return "/projects/" + segment(p) }

func children(p string) string { return project(p) + "/subprojects" }

func (c *Client) open(ctx context.Context, method, path string, body any, headers map[string]string) (*http.Response, error) {
	if strings.ContainsRune(path, 0) {
		return nil, errors.New("invalid path segment")
	}
	base, err := url.Parse(c.base)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, errors.New("invalid gateway URL")
	}
	var b bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&b).Encode(body); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, &b)
	if err != nil {
		return nil, err
	}
	if headers["Cookie"] == "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		media := "application/json"
		if headers["A2A-Version"] != "" {
			media = "application/a2a+json"
		}
		req.Header.Set("Content-Type", media)
	}
	var client http.Client
	if c.HTTPClient != nil {
		client = *c.HTTPClient
	}
	client.Timeout = c.Timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if res.StatusCode == 304 && headers["If-None-Match"] != "" {
		return res, nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		defer res.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		p := &ProblemDetail{Type: "about:blank"}
		_ = json.Unmarshal(raw, p)
		_ = json.Unmarshal(raw, &p.Body)
		p.Status = res.StatusCode
		return nil, p
	}
	return res, nil
}

func (c *Client) request(ctx context.Context, method, path string, body any, headers map[string]string, out any) (*http.Response, error) {
	res, err := c.open(ctx, method, path, body, headers)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 304 && out != nil {
		err = json.NewDecoder(res.Body).Decode(out)
	}
	return res, err
}

func (c *Client) ListAgents(ctx context.Context, p, etag string, cursor ...string) (AgentResult, error) {
	path := project(p) + "/agents"
	if len(cursor) > 0 && cursor[0] != "" {
		path += "?cursor=" + url.QueryEscape(cursor[0])
	}
	h := map[string]string{}
	if etag != "" {
		h["If-None-Match"] = etag
	}
	var page *AgentPage
	res, err := c.request(ctx, "GET", path, nil, h, &page)
	if err != nil {
		return AgentResult{}, err
	}
	return AgentResult{page, res.Header.Get("ETag"), res.StatusCode == 304}, nil
}

func (c *Client) GetAgent(ctx context.Context, p, alias string) (a Agent, err error) {
	_, err = c.request(ctx, "GET", project(p)+"/agents/"+segment(alias), nil, nil, &a)
	return
}

func (c *Client) FetchJWKS(ctx context.Context) (keys JWKS, err error) {
	_, err = c.request(ctx, "GET", "/.well-known/jwks.json", nil, nil, &keys)
	return
}

func (c *Client) call(ctx context.Context, method, path string, body Object, h map[string]string) (data Object, err error) {
	var input any
	if body != nil {
		input = body
	}
	_, err = c.request(ctx, method, path, input, h, &data)
	return
}

func (c *Client) ListSubprojects(ctx context.Context, p string, filters url.Values) (Object, error) {
	path := children(p)
	if len(filters) > 0 {
		path += "?" + filters.Encode()
	}
	return c.call(ctx, "GET", path, nil, nil)
}

func (c *Client) CreateSubproject(ctx context.Context, p, externalProjectID, name, key string) (Object, error) {
	if strings.TrimSpace(key) == "" {
		return nil, errors.New("missing Idempotency-Key")
	}
	return c.call(ctx, "POST", children(p), Object{"externalProjectId": externalProjectID, "name": name}, map[string]string{"Idempotency-Key": key})
}

func (c *Client) GetSubproject(ctx context.Context, p, id string) (Object, error) {
	return c.call(ctx, "GET", children(p)+"/"+segment(id), nil, nil)
}

func (c *Client) UpdateSubproject(ctx context.Context, p, id, name string, revision int64) (Object, error) {
	return c.call(ctx, "PATCH", children(p)+"/"+segment(id), Object{"name": name, "revision": revision}, nil)
}

func (c *Client) ArchiveSubproject(ctx context.Context, p, id, reason string, revision int64) (Object, error) {
	return c.call(ctx, "POST", children(p)+"/"+segment(id)+"/archive", Object{"reason": reason, "revision": revision}, nil)
}

// RevokeAllClientKeys uses a named admin session, never a consumer token.
func RevokeAllClientKeys(ctx context.Context, base, session, workspace, client, reason string) error {
	cookie := http.Cookie{Name: "gateway_admin_session", Value: session}
	if session == "" || cookie.Valid() != nil || strings.ContainsAny(session, " ,") {
		return errors.New("invalid session")
	}
	_, err := NewClient(base, "").request(ctx, "POST", "/admin/workspaces/"+segment(workspace)+"/access-clients/"+segment(client)+"/revoke-all", Object{"reason": reason}, map[string]string{"Cookie": cookie.String()}, nil)
	return err
}

func (c *Client) a2aPath(a Agent, path string) (string, error) {
	prefix := c.base + "/projects/"
	suffix := "/agents/" + segment(a.Alias) + "/.well-known/agent-card.json"
	id, err := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(a.CardURL, prefix), suffix))
	if err != nil || a.CardURL != prefix+segment(id)+suffix {
		return "", errors.New("untrusted card URL")
	}
	return project(id) + "/agents/" + segment(a.Alias) + "/http/v1/" + path, nil
}

func a2aHeaders() map[string]string {
	return map[string]string{"A2A-Version": "1.0", "A2A-Extensions": ReceiptURI}
}

func (c *Client) a2a(ctx context.Context, a Agent, method, path string, body Object) (Object, error) {
	path, err := c.a2aPath(a, path)
	if err != nil {
		return nil, err
	}
	return c.call(ctx, method, path, body, a2aHeaders())
}

func (c *Client) SendMessage(ctx context.Context, a Agent, body Object) (Object, error) {
	return c.a2a(ctx, a, "POST", "message:send", body)
}

func (c *Client) GetTask(ctx context.Context, a Agent, id string) (Object, error) {
	return c.a2a(ctx, a, "GET", "tasks/"+segment(id), nil)
}

func (c *Client) CancelTask(ctx context.Context, a Agent, id string) (Object, error) {
	return c.a2a(ctx, a, "POST", "tasks/"+segment(id)+":cancel", Object{})
}
