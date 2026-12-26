package interactive

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
)

type arguments struct {
	WorkspaceID, TestID, ModuleVersionID, RunID, Query, Cursor string
	Limit                                                      int
}

type page struct {
	Items []fields `json:"items"`
	Next  string   `json:"nextCursor,omitempty"`
}

// MCP repeats the projection as text. Reserve room for the envelope and cursor.
func fits(out any) bool {
	raw := core.JSONText(out)
	return len(raw)+len(core.JSONText(raw)) <= 31<<10
}

type pagination struct {
	page
	refs    []resource
	limit   int
	after   string
	binding []byte
	service *service
}

func (s *service) paginate(r *request, a arguments, scope any) (*pagination, error) {
	token := a.Cursor
	a.Cursor = ""
	binding := []byte(core.JSONText([]any{r.user, r.subject, r.identityRevision, r.profile, r.tool, scope, a}))
	p := &pagination{page: page{Items: []fields{}}, limit: a.Limit, binding: binding, service: s}
	if token != "" {
		b, err := hex.DecodeString(token)
		if err != nil {
			return nil, err
		}
		id, err := s.cursors.Open(nil, nil, b, binding)
		if err != nil {
			return nil, err
		}
		p.after = string(id)
	}
	return p, nil
}

// The cursor marks the last emitted key. It never contains plaintext resource IDs.
func (p *pagination) add(key string, data fields, ref resource) bool {
	candidate := append(p.Items, data)
	if len(candidate) > p.limit || !fits(page{Items: candidate}) {
		p.Next = hex.EncodeToString(p.service.cursors.Seal(nil, nil, []byte(p.after), p.binding))
		return false
	}
	p.Items = candidate
	p.refs = append(p.refs, ref)
	p.after = key
	return true
}

func (s *service) read(r *request, raw []byte) (any, []resource, string) {
	a := arguments{Limit: 10}
	if json.Unmarshal(raw, &a) != nil || a.Limit < 1 || a.Limit > 25 {
		return nil, nil, "invalid_input"
	}
	if r.tool == "workspace_list" {
		scope := make([]resource, len(r.visible))
		for i, w := range r.visible {
			scope[i] = w.resource
		}
		p, err := s.paginate(r, a, scope)
		if err != nil {
			return nil, nil, "invalid_input"
		}
		// The binding includes the ordered workspace set. A four-byte
		// position keeps the XA-01 64-hex-character cursor format.
		for i, w := range r.visible {
			key := string(binary.BigEndian.AppendUint32(nil, uint32(i+1)))
			if key > p.after && !p.add(key, w.project(fields{"name": safeName(w.Name)}), w.resource) {
				break
			}
		}
		return p.page, p.refs, ""
	}
	for _, w := range r.visible {
		if !strings.EqualFold(w.ID, a.WorkspaceID) || !slices.Contains(w.tools, r.tool) {
			continue
		}
		if r.tool == "workspace_get_context" {
			return contextRead(r, w)
		}
		p, err := s.paginate(r, a, w.resource)
		if err != nil {
			return nil, nil, "invalid_input"
		}
		switch r.tool {
		case "test_search", "test_get", "catalog_search", "catalog_get":
			return p.tests(r, w, a)
		case "run_search", "run_status", "report_get":
			return p.runs(r, w, a)
		}
	}
	return nil, nil, "not_found"
}
