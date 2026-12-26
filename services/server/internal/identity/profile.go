// Package identity validates delegated access independently of Agent Tokens.
package identity

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/core"
)

type Profile struct {
	ID       string   `json:"id"`
	Issuer   string   `json:"issuer"`
	Tenant   string   `json:"tenant"`
	Audience string   `json:"audience"`
	ClientID string   `json:"clientId"`
	JWKSURL  string   `json:"jwksUrl"`
	Kind     string   `json:"kind"`
	Tools    []string `json:"tools"`
}

func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func LoadProfiles(path string) ([]Profile, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var profiles []Profile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !utf8.Valid(raw) || core.StrictJSONNoDuplicates(raw) != nil || d.Decode(&profiles) != nil || profiles == nil {
		return nil, core.ErrInvalid
	}
	ids := map[string]bool{}
	bindings := map[[3]string]bool{}
	for _, p := range profiles {
		key := [3]string{p.Issuer, p.Audience, p.ClientID}
		if ids[p.ID] || bindings[key] || !httpsURL(p.Issuer) || !httpsURL(p.JWKSURL) ||
			(p.Kind != "entra" && p.Kind != "oidc") || len(p.Tools) != 1 || p.Tools[0] != "workspace_list" {
			return nil, core.ErrInvalid
		}
		for _, s := range []string{p.ID, p.Tenant, p.Audience, p.ClientID} {
			if s == "" || strings.TrimSpace(s) != s {
				return nil, core.ErrInvalid
			}
		}
		ids[p.ID] = true
		bindings[key] = true
	}
	return profiles, nil
}
