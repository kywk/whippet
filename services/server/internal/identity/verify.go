package identity

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/whippet/whippet/services/server/internal/core"
)

type Principal struct {
	Profile Profile
	Subject string
	Propose bool
	Execute bool
}

type Verifier struct {
	profiles []Profile
	client   http.Client
	mu       sync.Mutex
	keys     map[string]keySet
}
type keySet struct {
	set     jose.JSONWebKeySet
	fetched time.Time
}

func NewVerifier(profiles []Profile, transport http.RoundTripper) *Verifier {
	return &Verifier{profiles: profiles, keys: map[string]keySet{}, client: http.Client{
		Transport: transport, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (v *Verifier) key(ctx context.Context, endpoint, kid string) *rsa.PublicKey {
	v.mu.Lock()
	defer v.mu.Unlock()
	cache := v.keys[endpoint]
	keys := cache.set.Key(kid)
	// Bound unknown-kid refreshes even when the trusted issuer is unavailable.
	if time.Since(cache.fetched) > 5*time.Minute || (len(keys) == 0 && time.Since(cache.fetched) > 10*time.Second) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil
		}
		v.keys[endpoint] = keySet{fetched: time.Now()}
		res, err := v.client.Do(req)
		if err != nil {
			return nil
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return nil
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		var set jose.JSONWebKeySet
		if err != nil || core.StrictJSONNoDuplicates(raw) != nil || json.Unmarshal(raw, &set) != nil {
			return nil
		}
		v.keys[endpoint] = keySet{set, time.Now()}
		keys = set.Key(kid)
	}
	if len(keys) != 1 {
		return nil
	}
	k := keys[0]
	pub, ok := k.Key.(*rsa.PublicKey)
	if !ok || pub.N.BitLen() < 2048 || (k.Use != "" && k.Use != "sig") || (k.Algorithm != "" && k.Algorithm != "RS256") {
		return nil
	}
	return pub
}

type claims struct {
	jwt.Claims
	Tenant    string  `json:"tid"`
	Object    string  `json:"oid"`
	Client    string  `json:"azp"`
	ClientID  string  `json:"client_id"`
	Scope     string  `json:"scope"`
	Delegated *string `json:"scp"`
	Type      string  `json:"idtyp"`
}

// Verify returns a principal only after validating the configured binding.
// Untrusted claims can select a profile but never a key URL.
func (v *Verifier) Verify(ctx context.Context, raw string) (Principal, int) {
	deny := Principal{}
	if len(raw) > 16384 || strings.Count(raw, ".") != 2 {
		return deny, 401
	}
	signed, err := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return deny, 401
	}
	h := signed.Signatures[0].Protected
	payload := signed.UnsafePayloadWithoutVerification()
	var c claims
	if h.KeyID == "" || core.StrictJSONNoDuplicates(payload) != nil || json.Unmarshal(payload, &c) != nil || len(c.Audience) != 1 {
		return deny, 401
	}
	for _, p := range v.profiles {
		if c.Issuer != p.Issuer || c.Audience[0] != p.Audience {
			continue
		}
		subject, client, scope := c.Subject, c.ClientID, c.Scope
		typ, _ := h.ExtraHeaders[jose.HeaderType].(string)
		if p.Kind == "entra" {
			if c.Delegated == nil || c.Tenant != p.Tenant || (typ != "JWT" && typ != "at+jwt") {
				continue
			}
			subject, client, scope = c.Object, c.Client, *c.Delegated
		} else if c.Type != "user" || typ != "at+jwt" || (c.Tenant != "" && c.Tenant != p.Tenant) {
			continue
		}
		if client != p.ClientID || strings.TrimSpace(subject) == "" || (c.Type != "" && c.Type != "user") || c.Expiry == nil || c.IssuedAt == nil {
			continue
		}
		key := v.key(ctx, p.JWKSURL, h.KeyID)
		if key == nil {
			return deny, 401
		}
		if _, err := signed.Verify(key); err != nil {
			return deny, 401
		}
		now := time.Now()
		if !now.Before(c.Expiry.Time()) || c.ValidateWithLeeway(jwt.Expected{Time: now}, 0) != nil {
			return deny, 401
		}
		principal := Principal{p, subject, slices.Contains(strings.Fields(scope), "whippet.propose"), slices.Contains(strings.Fields(scope), "whippet.execute")}
		if !slices.Contains(strings.Fields(scope), "whippet.read") {
			return principal, 403
		}
		return principal, 200
	}
	return deny, 401
}
