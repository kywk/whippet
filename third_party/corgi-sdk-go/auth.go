package corgi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const defaultOAuthRefreshSkew = 30 * time.Second

// TokenProvider supplies a Bearer access token for outgoing HTTP requests.
type TokenProvider interface {
	Token(ctx context.Context) (string, error)
}

type staticTokenProvider string

func (s staticTokenProvider) Token(context.Context) (string, error) {
	if strings.TrimSpace(string(s)) == "" {
		return "", fmt.Errorf("corgi: static token is empty")
	}
	return string(s), nil
}

// StaticTokenProvider returns a TokenProvider that always returns the given static token.
func StaticTokenProvider(token string) TokenProvider {
	return staticTokenProvider(token)
}

// OAuthConfig configures OAuth 2.0 client_credentials token acquisition and caching.
type OAuthConfig struct {
	TokenURL          string
	ClientID          string
	ClientSecret      string
	Scope             string
	Audience          string
	RefreshSkew       time.Duration
	HTTPClient        *http.Client
	AllowInsecureHTTP bool
}

// OAuthClientCredentialsProvider acquires and caches OAuth 2.0 access tokens using
// the client_credentials grant, refreshing automatically before expiration.
type OAuthClientCredentialsProvider struct {
	tokenURL     string
	clientID     string
	clientSecret string
	scope        string
	audience     string
	refreshSkew  time.Duration
	httpClient   *http.Client
	now          func() time.Time

	mu          sync.Mutex
	cachedToken string
	expiresAt   time.Time
}

// NewOAuthClientCredentialsProvider constructs a new OAuthClientCredentialsProvider.
func NewOAuthClientCredentialsProvider(cfg OAuthConfig) (*OAuthClientCredentialsProvider, error) {
	if _, err := ValidateURL(cfg.TokenURL, cfg.AllowInsecureHTTP); err != nil {
		return nil, fmt.Errorf("corgi: invalid oauth token URL: %w", err)
	}
	if strings.TrimSpace(cfg.ClientID) == "" {
		return nil, fmt.Errorf("corgi: oauth client_id is required")
	}
	if strings.TrimSpace(cfg.ClientSecret) == "" {
		return nil, fmt.Errorf("corgi: oauth client_secret is required")
	}
	skew := cfg.RefreshSkew
	if skew <= 0 {
		skew = defaultOAuthRefreshSkew
	}
	return &OAuthClientCredentialsProvider{
		tokenURL:     cfg.TokenURL,
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		scope:        strings.TrimSpace(cfg.Scope),
		audience:     strings.TrimSpace(cfg.Audience),
		refreshSkew:  skew,
		httpClient:   NewSecureHTTPClient(cfg.HTTPClient),
		now:          time.Now,
	}, nil
}

// Token returns a cached access token if valid beyond RefreshSkew, otherwise fetches
// a fresh token from TokenURL.
func (p *OAuthClientCredentialsProvider) Token(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	if p.cachedToken != "" && now.Add(p.refreshSkew).Before(p.expiresAt) {
		return p.cachedToken, nil
	}

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", p.clientID)
	form.Set("client_secret", p.clientSecret)
	if p.scope != "" {
		form.Set("scope", p.scope)
	}
	if p.audience != "" {
		form.Set("audience", p.audience)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("corgi: build oauth token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("corgi: oauth token request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("corgi: read oauth token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", ParseAPIError(resp, body)
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", fmt.Errorf("corgi: decode oauth token response: %w", err)
	}
	if strings.TrimSpace(tokenResp.AccessToken) == "" {
		return "", fmt.Errorf("corgi: oauth token response missing access_token")
	}

	p.cachedToken = tokenResp.AccessToken
	if tokenResp.ExpiresIn > 0 {
		p.expiresAt = p.now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	} else {
		p.expiresAt = p.now()
	}
	return p.cachedToken, nil
}
