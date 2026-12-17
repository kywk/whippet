package corgi

import (
	"net/http"
	"time"
)

const (
	defaultMaxRetries        = 3
	defaultInitialBackoff    = 200 * time.Millisecond
	defaultMaxBackoff        = 5 * time.Second
	defaultBackoffMultiplier = 2.0
	defaultPollInterval      = 500 * time.Millisecond
	defaultMaxPollInterval   = 5 * time.Second
	defaultUserAgent         = "corgi-go-sdk/1.0"
)

// Config configures a Corgi execution-plane Client.
type Config struct {
	// BaseURL is the gateway base URL (e.g. "https://gateway.example.com" or "https://gateway.example.com/corgi").
	// Optional if only using FromCardURL or FromHTTPBaseURL.
	BaseURL string

	// TokenProvider supplies Bearer tokens for requests unless overridden by a CallOption.
	TokenProvider TokenProvider

	// HTTPClient is an optional custom HTTP client. Automatic redirects are disabled
	// if CheckRedirect is nil.
	HTTPClient *http.Client

	// AllowInsecureHTTP allows http:// URLs for local development and testing.
	// Defaults to false (HTTPS required).
	AllowInsecureHTTP bool

	// RetryPolicy customizes retry behavior for safe GET calls and SendMessage with fixed messageId.
	RetryPolicy *RetryPolicy

	// PollInterval is the initial delay between GetTask polls in SendAndWait.
	PollInterval time.Duration

	// MaxPollInterval caps the polling backoff in SendAndWait.
	MaxPollInterval time.Duration

	// UserAgent overrides the default User-Agent header.
	UserAgent string
}

// RetryPolicy controls automatic retries for retryable requests.
type RetryPolicy struct {
	// MaxRetries is the maximum number of retry attempts (capped at 3) after the initial try.
	// A negative value disables retries; zero uses the default (3) unless DisableRetries is true.
	MaxRetries int

	// DisableRetries explicitly disables all automatic retries.
	DisableRetries bool

	// InitialBackoff is the base delay before the first retry.
	InitialBackoff time.Duration

	// MaxBackoff caps the exponential backoff delay.
	MaxBackoff time.Duration

	// Multiplier scales backoff on each attempt (defaults to 2.0).
	Multiplier float64
}

func normalizeRetryPolicy(p *RetryPolicy) RetryPolicy {
	if p == nil {
		return RetryPolicy{
			MaxRetries:     defaultMaxRetries,
			InitialBackoff: defaultInitialBackoff,
			MaxBackoff:     defaultMaxBackoff,
			Multiplier:     defaultBackoffMultiplier,
		}
	}
	out := *p
	if out.DisableRetries || out.MaxRetries < 0 {
		out.MaxRetries = 0
		return out
	}
	if out.MaxRetries == 0 || out.MaxRetries > defaultMaxRetries {
		out.MaxRetries = defaultMaxRetries
	}
	if out.InitialBackoff <= 0 {
		out.InitialBackoff = defaultInitialBackoff
	}
	if out.MaxBackoff <= 0 {
		out.MaxBackoff = defaultMaxBackoff
	}
	if out.Multiplier < 1.0 {
		out.Multiplier = defaultBackoffMultiplier
	}
	return out
}

// CallOption customizes a single SDK request.
type CallOption func(*callOptions)

type callOptions struct {
	native          *nativeMessage
	project         *Project
	connection      *Connection
	alias           string
	existing        bool
	tokenProvider   TokenProvider
	headers         http.Header
	pollInterval    time.Duration
	maxPollInterval time.Duration
}

func applyCallOptions(opts []CallOption) callOptions {
	var co callOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&co)
		}
	}
	return co
}

// WithToken overrides the Bearer token for a single request (e.g. OAuth authorization_code
// delegated user access token).
func WithToken(token string) CallOption {
	return func(co *callOptions) {
		co.tokenProvider = StaticTokenProvider(token)
	}
}

// WithTokenProvider overrides the TokenProvider for a single request.
func WithTokenProvider(p TokenProvider) CallOption {
	return func(co *callOptions) {
		co.tokenProvider = p
	}
}

// WithHeader adds a custom HTTP header to a single request.
func WithHeader(key, value string) CallOption {
	return func(co *callOptions) {
		if co.headers == nil {
			co.headers = make(http.Header)
		}
		co.headers.Set(key, value)
	}
}

// WithPollInterval overrides the initial polling interval for SendAndWait.
func WithPollInterval(d time.Duration) CallOption {
	return func(co *callOptions) {
		co.pollInterval = d
	}
}

// WithMaxPollInterval overrides the maximum polling interval for SendAndWait.
func WithMaxPollInterval(d time.Duration) CallOption {
	return func(co *callOptions) {
		co.maxPollInterval = d
	}
}
