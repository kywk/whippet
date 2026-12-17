// Package modelchannel talks to approved OpenAI-compatible model endpoints
// (Responses and Chat Completions) on behalf of a managed attempt. Provider
// keys never leave the Server. Upstream bodies are never returned to callers.
package modelchannel

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Policy is the site-wide endpoint approval. Only base URLs under an entry of
// ApprovedBaseURLs may be used. A host may resolve to a non-public address
// only when its host:port is listed in InternalHosts.
type Policy struct {
	// ApprovedBaseURLs entries are scheme://host[:port][/path-prefix]. A bare
	// "host[:port][/prefix]" means https. http is accepted only when written.
	ApprovedBaseURLs []string
	// InternalHosts lists "host:port" (port defaults from the scheme) that may
	// resolve to loopback, private or link-local addresses.
	InternalHosts []string
	// Resolver overrides DNS lookups (tests). Nil uses the system resolver.
	Resolver interface {
		LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	}
}

type endpoint struct {
	URL      *url.URL // normalized base URL, no trailing slash
	HostPort string
	Internal bool
}

func defaultPort(scheme string) string {
	if scheme == "http" {
		return "80"
	}
	return "443"
}

func parseBase(raw string, allowBare bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if allowBare && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.Contains(raw, "#") || strings.Contains(raw, "?") {
		return nil, &Error{Kind: KindEndpointNotApproved}
	}
	u.Host = strings.ToLower(u.Host)
	p := strings.TrimRight(u.EscapedPath(), "/")
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." || strings.Contains(strings.ToLower(seg), "%2e") || strings.Contains(seg, "%2f") || strings.Contains(seg, "\\") {
			return nil, &Error{Kind: KindEndpointNotApproved}
		}
	}
	u.Path, u.RawPath = p, ""
	return u, nil
}

func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = defaultPort(u.Scheme)
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func pathUnder(prefix, path string) bool {
	return prefix == "" || path == prefix || strings.HasPrefix(path, prefix+"/")
}

// Approve checks base against the policy (scheme, host, port, path prefix).
func (p Policy) Approve(base string) (endpoint, error) {
	u, err := parseBase(base, false)
	if err != nil {
		return endpoint{}, err
	}
	hp := hostPort(u)
	for _, entry := range p.ApprovedBaseURLs {
		a, err := parseBase(entry, true)
		if err != nil {
			continue
		}
		if a.Scheme == u.Scheme && hostPort(a) == hp && pathUnder(a.Path, u.Path) {
			e := endpoint{URL: u, HostPort: hp}
			for _, h := range p.InternalHosts {
				if x, err := parseBase(h, true); err == nil && hostPort(x) == hp && (x.Path == "") {
					e.Internal = true
				}
			}
			return e, nil
		}
	}
	return endpoint{}, &Error{Kind: KindEndpointNotApproved}
}

func publicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && !a.IsLoopback() && !a.IsPrivate() && !a.IsLinkLocalUnicast() && !a.IsLinkLocalMulticast() &&
		!a.IsMulticast() && !a.IsUnspecified() && !(a.Is4() && a.As4()[0] == 100 && a.As4()[1]&0xc0 == 64) // CGNAT
}

// resolveCheck resolves the host and rejects non-public addresses unless the
// endpoint is explicitly internal. The dial hook re-checks the real peer.
func (p Policy) resolveCheck(ctx context.Context, e endpoint) error {
	host := e.URL.Hostname()
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		var res interface {
			LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
		} = net.DefaultResolver
		if p.Resolver != nil {
			res = p.Resolver
		}
		found, err := res.LookupNetIP(ctx, "ip", host)
		if err != nil || len(found) == 0 {
			return &Error{Kind: KindUnavailable}
		}
		addrs = found
	}
	if !e.Internal {
		for _, a := range addrs {
			if !publicAddr(a) {
				return &Error{Kind: KindEndpointNotApproved}
			}
		}
	}
	return nil
}

// httpClient never follows redirects and re-validates the connected peer.
func (p Policy) httpClient(e endpoint, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if e.Internal {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return &Error{Kind: KindEndpointNotApproved}
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !publicAddr(ip) {
				return &Error{Kind: KindEndpointNotApproved}
			}
			return nil
		},
	}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	return &http.Client{
		Transport: tr, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
