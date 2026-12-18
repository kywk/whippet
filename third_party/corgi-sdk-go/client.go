package corgi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client is a standalone A2A client. Use Connect for Corgi projects.
type Client struct {
	baseURL           string
	tokenProvider     TokenProvider
	httpClient        *http.Client
	allowInsecureHTTP bool
	retryPolicy       RetryPolicy
	pollInterval      time.Duration
	maxPollInterval   time.Duration
	userAgent         string
}

// NewClient creates a standalone A2A client with secure defaults.
func NewClient(cfg Config) (*Client, error) {
	var normalizedBase string
	if strings.TrimSpace(cfg.BaseURL) != "" {
		u, err := ValidateURL(cfg.BaseURL, cfg.AllowInsecureHTTP)
		if err != nil {
			return nil, fmt.Errorf("corgi: invalid BaseURL: %w", err)
		}
		normalizedBase = strings.TrimRight(u.String(), "/")
	}

	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}
	maxPollInterval := cfg.MaxPollInterval
	if maxPollInterval <= 0 {
		maxPollInterval = defaultMaxPollInterval
	}
	if maxPollInterval < pollInterval {
		maxPollInterval = pollInterval
	}

	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = defaultUserAgent
	}

	return &Client{
		baseURL:           normalizedBase,
		tokenProvider:     cfg.TokenProvider,
		httpClient:        NewSecureHTTPClient(cfg.HTTPClient),
		allowInsecureHTTP: cfg.AllowInsecureHTTP,
		retryPolicy:       normalizeRetryPolicy(cfg.RetryPolicy),
		pollInterval:      pollInterval,
		maxPollInterval:   maxPollInterval,
		userAgent:         ua,
	}, nil
}

// ListAgents lists discoverable targets under the resolved project ID.
func (p *Project) ListAgents(ctx context.Context, cursor string, opts ...CallOption) (*AgentListPage, error) {
	if err := p.guardDiscovery(); err != nil {
		return nil, err
	}
	endpoint := p.base() + "/agents"
	co := applyCallOptions(opts)
	co.project = p
	if cursor != "" {
		endpoint += "?cursor=" + url.QueryEscape(cursor)
	}

	headers := make(http.Header)
	headers.Set("Accept", MediaTypeJSON)

	respBody, _, err := p.c.client.doBuffered(ctx, http.MethodGet, endpoint, nil, headers, true, co)
	if err != nil {
		return nil, err
	}

	var page AgentListPage
	if err := json.Unmarshal(respBody, &page); err != nil {
		return nil, fmt.Errorf("corgi: decode ListAgents response: %w", err)
	}
	if page.Items == nil {
		page.Items = []AgentCatalogItem{}
	}
	return &page, nil
}

// FromCardURL creates an AgentClient bound directly to an A2A Agent Card URL.
func (c *Client) FromCardURL(cardURL string) (*AgentClient, error) {
	u, err := ValidateURL(cardURL, c.allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("corgi: invalid card URL: %w", err)
	}
	if err := checkExternalAgent(u); err != nil {
		return nil, err
	}
	return &AgentClient{
		client:  c,
		cardURL: u.String(),
	}, nil
}

// FromHTTPBaseURL creates an AgentClient bound directly to an A2A HTTP+JSON base URL.
func (c *Client) FromHTTPBaseURL(httpBaseURL string) (*AgentClient, error) {
	u, err := ValidateURL(httpBaseURL, c.allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("corgi: invalid HTTP base URL: %w", err)
	}
	if err := checkExternalAgent(u); err != nil {
		return nil, err
	}
	return &AgentClient{
		client:      c,
		httpBaseURL: strings.TrimRight(u.String(), "/"),
	}, nil
}

func (c *Client) resolveToken(ctx context.Context, co callOptions) (string, error) {
	provider := co.tokenProvider
	if provider == nil {
		provider = c.tokenProvider
	}
	if provider == nil {
		return "", fmt.Errorf("corgi: no TokenProvider configured")
	}
	tok, err := provider.Token(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(tok) == "" {
		return "", fmt.Errorf("corgi: token provider returned empty token")
	}
	return tok, nil
}

func (c *Client) buildRequest(ctx context.Context, method, rawURL string, body []byte, headers http.Header, co callOptions) (*http.Request, error) {
	if err := co.guard(); err != nil {
		return nil, err
	}
	token, err := c.resolveToken(ctx, co)
	if err != nil {
		return nil, err
	}

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("corgi: build HTTP request: %w", err)
	}

	req.Header.Set("User-Agent", c.userAgent)
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	for k, vals := range co.headers {
		req.Header.Del(k)
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	// Always set a single Authorization header so credentials cannot be duplicated.
	req.Header.Set("Authorization", "Bearer "+token)
	return req, nil
}

// Tie scoped HTTP work to Close without interrupting business calls on reload.
func (co callOptions) lifetime(ctx context.Context) (context.Context, func()) {
	owner := co.connection
	if co.project != nil {
		owner = co.project.c
	}
	if owner == nil {
		return ctx, func() {}
	}
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(owner.ctx, cancel)
	return child, func() { stop(); cancel() }
}

func (c *Client) doBuffered(ctx context.Context, method, rawURL string, body []byte, headers http.Header, retryable bool, co callOptions) ([]byte, http.Header, error) {
	ctx, release := co.lifetime(ctx)
	defer release()
	maxAttempts := 1
	if retryable {
		maxAttempts += c.retryPolicy.MaxRetries
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, err := c.buildRequest(ctx, method, rawURL, body, headers, co)
		if err != nil {
			return nil, nil, err
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			if !retryable || attempt == maxAttempts-1 || !isTransientNetError(ctx, err) {
				return nil, nil, err
			}
			if err := sleepWithContext(ctx, c.backoffDelay(attempt, 0)); err != nil {
				return nil, nil, err
			}
			continue
		}

		respBody, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if !retryable || attempt == maxAttempts-1 || !isTransientNetError(ctx, readErr) {
				return nil, nil, fmt.Errorf("corgi: read response body: %w", readErr)
			}
			if err := sleepWithContext(ctx, c.backoffDelay(attempt, 0)); err != nil {
				return nil, nil, err
			}
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return respBody, resp.Header, nil
		}

		apiErr := ParseAPIError(resp, respBody)
		if rejection := co.rejection(apiErr); rejection != nil {
			return nil, nil, rejection
		}
		lastErr = apiErr
		if co.native != nil {
			problem := controlError(ctx, apiErr, "ExecutionError")
			apiErr.Retryable = problem.Retryable
			apiErr.RetryAfter = max(apiErr.RetryAfter, seconds(problem.RetryAfter))
		}
		if !retryable || !apiErr.Retryable || attempt == maxAttempts-1 {
			return nil, nil, apiErr
		}
		delay := c.backoffDelay(attempt, apiErr.RetryAfter)
		if err := sleepWithContext(ctx, delay); err != nil {
			return nil, nil, err
		}
	}
	return nil, nil, lastErr
}

func (c *Client) doStream(ctx context.Context, method, rawURL string, body []byte, headers http.Header, co callOptions) (*EventStream, error) {
	ctx, release := co.lifetime(ctx)
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	req, err := c.buildRequest(ctx, method, rawURL, body, headers, co)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		apiErr := ParseAPIError(resp, respBody)
		if rejection := co.rejection(apiErr); rejection != nil {
			return nil, rejection
		}
		return nil, apiErr
	}
	stream := newEventStream(resp.Body)
	stream.release = release
	handedOff = true
	return stream, nil
}

func (c *Client) backoffDelay(attempt int, retryAfter time.Duration) time.Duration {

	mult := math.Pow(c.retryPolicy.Multiplier, float64(attempt))
	d := time.Duration(float64(c.retryPolicy.InitialBackoff) * mult)
	if d > c.retryPolicy.MaxBackoff {
		d = c.retryPolicy.MaxBackoff
	}
	return max(retryAfter, d)
}

func isTransientNetError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return false
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func generateUUIDv4() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", fmt.Errorf("corgi: generate UUID v4: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // Version 4
	b[8] = (b[8] & 0x3f) | 0x80 // Variant RFC 4122
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
