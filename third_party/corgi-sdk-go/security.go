package corgi

import (
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// ValidateURL validates that rawURL is a valid absolute URL without userinfo,
// and enforces HTTPS unless allowInsecureHTTP is true.
func ValidateURL(rawURL string, allowInsecureHTTP bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("corgi: URL must not be empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("corgi: invalid URL %q: %w", rawURL, err)
	}
	if !u.IsAbs() || u.Host == "" {
		return nil, fmt.Errorf("corgi: URL %q must be absolute with host", rawURL)
	}
	if u.User != nil {
		return nil, fmt.Errorf("corgi: URL %q must not contain userinfo", rawURL)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		// allowed
	case "http":
		if !allowInsecureHTTP {
			return nil, fmt.Errorf("corgi: insecure HTTP URL %q is disallowed (set AllowInsecureHTTP for local testing)", rawURL)
		}
	default:
		return nil, fmt.Errorf("corgi: unsupported URL scheme %q", u.Scheme)
	}
	u.Scheme = scheme
	return u, nil
}

// ValidateSameOrigin verifies that target and origin share the exact same scheme and host,
// neither contains userinfo, and target satisfies the HTTPS policy.
func ValidateSameOrigin(targetRaw, originRaw string, allowInsecureHTTP bool) (*url.URL, error) {
	originURL, err := ValidateURL(originRaw, allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("corgi: invalid origin URL: %w", err)
	}
	targetURL, err := ValidateURL(targetRaw, allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("corgi: invalid target URL: %w", err)
	}
	if originURL.Scheme != targetURL.Scheme || !strings.EqualFold(originURL.Host, targetURL.Host) {
		return nil, fmt.Errorf("corgi: URL %q is not same-origin with %q", targetRaw, originRaw)
	}
	return targetURL, nil
}

// NewSecureHTTPClient clones base (or creates a default http.Client) and disables
// automatic HTTP redirects so credentials and requests are never forwarded across origins.
func NewSecureHTTPClient(base *http.Client) *http.Client {
	if base == nil {
		return &http.Client{
			CheckRedirect: disallowRedirect,
		}
	}
	clone := *base
	if clone.CheckRedirect == nil {
		clone.CheckRedirect = disallowRedirect
	}
	return &clone
}

func disallowRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// Direct A2A clients must not turn a Gateway publication URL into a send route.
var gatewayAgentPath = regexp.MustCompile(`/v1/projects/[^/]+/agents/[^/]+(/|$)`)

func checkExternalAgent(u *url.URL) error {
	if gatewayAgentPath.MatchString(path.Clean(u.Path)) {
		return configError("invalid_request", "use Connect and select a Corgi requirement")
	}
	return nil
}
