package interactive

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"

	"github.com/whippet/whippet/services/server/internal/core"
)

var displayName = regexp.MustCompile(`^[\p{L}\p{N} _().-]{1,100}$`)
var sensitive = regexp.MustCompile(`(?i)password|secret|token|bearer|密碼|金鑰|[0-9]{7}|[a-z0-9_-]{24}`)

func safeName(name string) string {
	if !displayName.MatchString(name) || sensitive.MatchString(name) {
		return "[redacted]"
	}
	return name
}

type item struct {
	ID   string `json:"workspaceId"`
	Name string `json:"name"`
}
type page struct {
	Items []item `json:"items"`
	Next  string `json:"nextCursor,omitempty"`
}

func (s *service) list(r *request, raw []byte) (any, []resource, string) {
	args := struct {
		Limit  int
		Cursor string
	}{Limit: 10}
	if json.Unmarshal(raw, &args) != nil {
		return nil, nil, "invalid_input"
	}
	resources := make([]resource, len(r.visible))
	for i, w := range r.visible {
		resources[i] = w.resource
	}
	binding := core.JSONText([]any{r.user, r.profile, r.identityRevision, resources})
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(binding))
	key := mac.Sum(nil)
	cursor := func(id string) string {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(id))
		return hex.EncodeToString(m.Sum(nil))
	}
	start := 0
	if args.Cursor != "" {
		for start < len(resources) && cursor(resources[start].ID) != args.Cursor {
			start++
		}
		if start == len(resources) {
			return nil, nil, "invalid_input"
		}
	}
	end := min(start+args.Limit, len(resources))
	var result page
	for _, w := range r.visible[start:end] {
		result.Items = append(result.Items, item{w.ID, safeName(w.Name)})
	}
	if end < len(resources) {
		result.Next = cursor(resources[end].ID)
	}
	return result, resources[start:end], ""
}
