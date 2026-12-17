package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	corgi "github.com/whippet/corgi/sdks/go"
)

const (
	sessionCookieName = "gateway_admin_session"
	defaultUserAgent  = "corgi-go-sdk-admin/1.0"
)

// Config configures a Corgi management-plane Admin Client.
type Config struct {
	// BaseURL is the gateway base URL (e.g. "https://gateway.example.com" or "https://gateway.example.com/corgi").
	BaseURL string

	// TokenProvider supplies an optional Bearer token (e.g. bootstrap token).
	// When omitted, authenticate via LoginWithToken or LoginWithLDAP to use session cookies.
	TokenProvider corgi.TokenProvider

	// Origin is an optional Origin header sent on admin requests when required by GATEWAY_ADMIN_ORIGIN.
	Origin string

	// HTTPClient is an optional custom HTTP client. Redirects are disabled if CheckRedirect is nil.
	HTTPClient *http.Client

	// AllowInsecureHTTP allows http:// URLs for local development and testing.
	AllowInsecureHTTP bool

	// UserAgent overrides the default User-Agent header.
	UserAgent string
}

// Client interacts with Corgi's /v1/admin management routes for sessions,
// consumer registration, Workspace API keys, and production Key Requests.
type Client struct {
	baseURL       string
	tokenProvider corgi.TokenProvider
	origin        string
	httpClient    *http.Client
	userAgent     string

	mu            sync.RWMutex
	sessionCookie string
}

// NewClient constructs a new management-plane Client.
func NewClient(cfg Config) (*Client, error) {
	u, err := corgi.ValidateURL(cfg.BaseURL, cfg.AllowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("corgi/admin: invalid BaseURL: %w", err)
	}
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = defaultUserAgent
	}
	return &Client{
		baseURL:       strings.TrimRight(u.String(), "/"),
		tokenProvider: cfg.TokenProvider,
		origin:        strings.TrimSpace(cfg.Origin),
		httpClient:    corgi.NewSecureHTTPClient(cfg.HTTPClient),
		userAgent:     ua,
	}, nil
}

// SessionCookie returns the currently stored gateway_admin_session cookie value, if any.
func (c *Client) SessionCookie() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessionCookie
}

// SetSessionCookie explicitly sets (or clears when empty) the gateway_admin_session cookie value.
func (c *Client) SetSessionCookie(value string) {
	c.mu.Lock()
	c.sessionCookie = strings.TrimSpace(value)
	c.mu.Unlock()
}

// LoginWithToken authenticates via POST /v1/admin/session using a bootstrap or emergency admin token,
// storing any returned gateway_admin_session cookie for subsequent calls.
func (c *Client) LoginWithToken(ctx context.Context, adminToken string) (*Session, error) {
	return c.LoginWithTokenReason(ctx, adminToken, "")
}

// LoginWithTokenReason authenticates via POST /v1/admin/session with an optional emergency reason.
func (c *Client) LoginWithTokenReason(ctx context.Context, adminToken, reason string) (*Session, error) {
	if strings.TrimSpace(adminToken) == "" {
		return nil, fmt.Errorf("corgi/admin: adminToken is required")
	}
	payload := map[string]string{"admin_token": adminToken}
	if strings.TrimSpace(reason) != "" {
		payload["reason"] = reason
	}
	var session Session
	if err := c.doJSON(ctx, http.MethodPost, "/v1/admin/session", payload, &session, false); err != nil {
		return nil, err
	}
	return &session, nil
}

// LoginWithLDAP authenticates via POST /v1/admin/session/ldap and stores the returned
// gateway_admin_session cookie.
func (c *Client) LoginWithLDAP(ctx context.Context, username, password string) (*Session, error) {
	if strings.TrimSpace(username) == "" || password == "" {
		return nil, fmt.Errorf("corgi/admin: username and password are required")
	}
	payload := map[string]string{
		"username": username,
		"password": password,
	}
	var session Session
	if err := c.doJSON(ctx, http.MethodPost, "/v1/admin/session/ldap", payload, &session, false); err != nil {
		return nil, err
	}
	return &session, nil
}

// GetSession queries GET /v1/admin/session for the current admin session.
func (c *Client) GetSession(ctx context.Context) (*Session, error) {
	var session Session
	if err := c.doJSON(ctx, http.MethodGet, "/v1/admin/session", nil, &session, true); err != nil {
		return nil, err
	}
	return &session, nil
}

// Logout terminates the current admin session via DELETE /v1/admin/session and clears the stored cookie.
func (c *Client) Logout(ctx context.Context) error {
	err := c.doJSON(ctx, http.MethodDelete, "/v1/admin/session", nil, nil, true)
	c.SetSessionCookie("")
	return err
}

// ListConsumers lists consumer bindings under a Project (GET /v1/admin/workspaces/{w}/projects/{p}/consumers).
func (c *Client) ListConsumers(ctx context.Context, workspaceID, projectID string) ([]Consumer, error) {
	p, err := projectPath(workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Consumers []Consumer `json:"consumers"`
	}
	if err := c.doJSON(ctx, http.MethodGet, p+"/consumers", nil, &resp, true); err != nil {
		return nil, err
	}
	if resp.Consumers == nil {
		resp.Consumers = []Consumer{}
	}
	return resp.Consumers, nil
}

// GetConsumer fetches a single consumer binding (GET /v1/admin/workspaces/{w}/projects/{p}/consumers/{id}).
func (c *Client) GetConsumer(ctx context.Context, workspaceID, projectID, consumerID string) (*Consumer, error) {
	p, err := projectPath(workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(consumerID) == "" {
		return nil, fmt.Errorf("corgi/admin: consumerID is required")
	}
	var out Consumer
	if err := c.doJSON(ctx, http.MethodGet, p+"/consumers/"+url.PathEscape(consumerID), nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// PutConsumer creates an OAuth consumer binding or replaces an existing consumer's authorization
// (PUT /v1/admin/workspaces/{w}/projects/{p}/consumers/{id}).
func (c *Client) PutConsumer(ctx context.Context, workspaceID, projectID, consumerID string, req PutConsumerRequest) (*Consumer, error) {
	p, err := projectPath(workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(consumerID) == "" {
		return nil, fmt.Errorf("corgi/admin: consumerID is required")
	}
	if strings.TrimSpace(req.Issuer) == "" || strings.TrimSpace(req.ClientID) == "" {
		return nil, fmt.Errorf("corgi/admin: OAuth issuer and client ID required")
	}
	if req.Actions == nil {
		req.Actions = []string{}
	}
	if req.Targets == nil {
		req.Targets = []string{}
	}
	var out Consumer
	if err := c.doJSON(ctx, http.MethodPut, p+"/consumers/"+url.PathEscape(consumerID), req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

func projectPath(workspaceID, projectID string) (string, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return "", fmt.Errorf("corgi/admin: workspaceID is required")
	}
	if strings.TrimSpace(projectID) == "" {
		return "", fmt.Errorf("corgi/admin: projectID is required")
	}
	return "/v1/admin/workspaces/" + url.PathEscape(workspaceID) + "/projects/" + url.PathEscape(projectID), nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, dst any, attachAuth bool) error {
	var bodyReader io.Reader
	var hasBody bool
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("corgi/admin: encode request body: %w", err)
		}
		bodyReader = bytes.NewReader(encoded)
		hasBody = true
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("corgi/admin: build HTTP request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", corgi.MediaTypeJSON)
	if keyed, ok := reqBody.(interface{ idempotencyKey() string }); ok {
		req.Header.Set("Idempotency-Key", keyed.idempotencyKey())
	}
	if hasBody {
		req.Header.Set("Content-Type", corgi.MediaTypeJSON)
	}
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}

	if attachAuth {
		cookie := c.SessionCookie()
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie})
		} else if c.tokenProvider != nil {
			tok, err := c.tokenProvider.Token(ctx)
			if err != nil {
				return err
			}
			if strings.TrimSpace(tok) != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	c.captureSessionCookie(resp)

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("corgi/admin: read response body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return corgi.ParseAPIError(resp, rawBody)
	}
	if dst != nil && len(rawBody) > 0 {
		if err := json.Unmarshal(rawBody, dst); err != nil {
			return fmt.Errorf("corgi/admin: decode response: %w", err)
		}
	}
	return nil
}

func (c *Client) captureSessionCookie(resp *http.Response) {
	for _, cookie := range resp.Cookies() {
		if cookie.Name != sessionCookieName {
			continue
		}
		if cookie.MaxAge < 0 || cookie.Value == "" {
			c.SetSessionCookie("")
		} else {
			c.SetSessionCookie(cookie.Value)
		}
	}
}
